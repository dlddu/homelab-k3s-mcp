package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/approvalgate"
	"github.com/dlddu/homelab-k3s-mcp/internal/roles"
)

// RoleChangeStore is what role_change_request needs of the role store beyond
// RoleStore (prd-roles AC7).
type RoleChangeStore interface {
	LatestVersion(ctx context.Context, role string) (int64, error)
	AddChange(ctx context.Context, c roles.Change) (int64, error)
	ApplyChange(ctx context.Context, c roles.Change, from string) error
}

// changeApprovalTimeout is how long a proposal waits for the owner. The design
// batches approvals twice a day, so a day is too tight.
const changeApprovalTimeout = 7 * 24 * time.Hour

type changeArgs struct {
	Role      string         `json:"role"`
	Kind      string         `json:"kind"`
	Content   string         `json:"content"`
	Tools     []string       `json:"tools"`
	Grades    map[string]int `json:"grades"`
	Rationale string         `json:"rationale"`
}

func (h *Handler) roleChangeRequest(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	var args changeArgs
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return nil, errf(-32602, "arguments: %v", err)
	}
	store, ok := h.roles.(RoleChangeStore)
	if h.roles == nil || !ok {
		return toolError(ctx, rolesUnavailable{}), nil
	}
	caller, err := roles.CallerOf(ctx, sessionIDFrom(ctx))
	if err != nil {
		return toolError(ctx, err), nil
	}
	change, err := roles.CheckChange(roles.Change{
		Role: args.Role, Kind: args.Kind, Content: args.Content, Tools: args.Tools, Grades: args.Grades, Reason: args.Rationale,
	})
	if err != nil {
		return toolError(ctx, err), nil
	}
	change.ProposedBy = "owner"
	if !caller.Owner {
		change.ProposedBy = "session " + caller.Session
	}

	var summary string
	switch change.Kind {
	case roles.ChangeVersion:
		if change.Base, err = store.LatestVersion(ctx, change.Role); err != nil {
			return toolError(ctx, err), nil
		}
		current := ""
		if change.Base > 0 {
			_, v, err := h.roles.Version(ctx, change.Role, 0)
			if err != nil {
				return toolError(ctx, err), nil
			}
			current = v.Content
		}
		summary = fmt.Sprintf("새 버전 %d (현재 내용과의 차이)\n%s", change.Base+1, lineDiff(current, change.Content))
	case roles.ChangePermission:
		current, _, err := h.roles.CurrentPermission(ctx, change.Role)
		if err != nil {
			return toolError(ctx, err), nil
		}
		change.Base = current.Revision
		if roles.Narrows(current, change.Permission()) {
			return h.applyNarrowing(ctx, store, change)
		}
		summary = permissionDiff(current, change.Permission())
	}

	asker, ok := h.gate.(approvalgate.Asker)
	if !ok {
		return toolError(ctx, approvalgate.ErrNotConfigured), nil
	}
	text := fmt.Sprintf("역할 변경 제안 — %s (%s)\n제안: %s\n이유: %s\n\n%s", change.Role, change.Kind, change.ProposedBy, change.Reason, summary)
	ticket, err := asker.Ask(ctx, approvalgate.Call{
		Tool: "role_change_request", SessionID: caller.Session, Reason: change.Reason,
		Describe: func(context.Context) (string, error) { return text, nil },
	}, changeApprovalTimeout)
	if err != nil {
		return toolError(ctx, fmt.Errorf("the approval could not be asked, so nothing was proposed: %w", err)), nil
	}
	change.ApprovalID = ticket.ID
	change.Status = roles.ChangePending
	switch ticket.Status {
	case approvalgate.StatusApproved:
		change.Status, change.StatusNote = roles.ChangeRefused, "자동 응답으로 승인돼 인정하지 않았습니다 — 사람이 승인해야 반영됩니다"
	case approvalgate.StatusRejected:
		change.Status, change.StatusNote = roles.ChangeRejected, "자동 응답으로 거절됐습니다"
	}
	if change.ID, err = store.AddChange(ctx, change); err != nil {
		return toolError(ctx, fmt.Errorf("approval %s was asked but the proposal could not be recorded, so approving it changes nothing: %w", ticket.ID, err)), nil
	}
	return successResult(changeFields(change)), nil
}

// applyNarrowing applies at once a permission change that opens nothing new,
// and tells the owner.
func (h *Handler) applyNarrowing(ctx context.Context, store RoleChangeStore, change roles.Change) (any, *rpcErr) {
	change.Status, change.StatusNote = roles.ChangeApplying, "권한을 줄이는 변경이라 승인 없이 반영합니다"
	id, err := store.AddChange(ctx, change)
	if err != nil {
		return toolError(ctx, err), nil
	}
	change.ID = id
	if err := store.ApplyChange(ctx, change, roles.ChangeApplying); err != nil {
		return toolError(ctx, err), nil
	}
	change.Status = roles.ChangeApplied
	if h.pocketAide != nil {
		title := fmt.Sprintf("역할 권한을 줄였습니다 — %s", change.Role)
		body := fmt.Sprintf("변경 제안 #%d (%s)\n이유: %s\n도구: %s", id, change.ProposedBy, change.Reason, strings.Join(change.Tools, ", "))
		_, _ = h.pocketAide.Notify(ctx, title, body, "homelab-k3s-mcp role_change_request")
	}
	return successResult(changeFields(change)), nil
}

func changeFields(c roles.Change) map[string]any {
	out := map[string]any{"id": c.ID, "role": c.Role, "kind": c.Kind, "base": c.Base, "status": c.Status}
	if c.ApprovalID != "" {
		out["approvalId"] = c.ApprovalID
	}
	if c.StatusNote != "" {
		out["note"] = c.StatusNote
	}
	return out
}

func permissionDiff(current, next roles.Permission) string {
	var b strings.Builder
	fmt.Fprintf(&b, "권한 판 %d → %d\n", current.Revision, current.Revision+1)
	for _, t := range next.Tools {
		if !slices.Contains(current.Tools, t) {
			fmt.Fprintf(&b, "+ 도구 %s\n", t)
		}
	}
	for _, t := range current.Tools {
		if !slices.Contains(next.Tools, t) {
			fmt.Fprintf(&b, "- 도구 %s\n", t)
		}
	}
	workTypes := []string{}
	for w := range next.Grades {
		workTypes = append(workTypes, w)
	}
	for w := range current.Grades {
		if !slices.Contains(workTypes, w) {
			workTypes = append(workTypes, w)
		}
	}
	slices.Sort(workTypes)
	for _, w := range workTypes {
		if from, to := current.Grade(w), next.Grade(w); from != to {
			fmt.Fprintf(&b, "~ %s 등급 %d → %d\n", w, from, to)
		}
	}
	return b.String()
}

// lineDiff marks each line of b against a: "+ " added, "- " removed, "  "
// kept. Roles are at most roles.MaxContent characters, so the quadratic
// table stays small.
func lineDiff(a, b string) string {
	x, y := splitLines(a), splitLines(b)
	lcs := make([][]int, len(x)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(y)+1)
	}
	for i := len(x) - 1; i >= 0; i-- {
		for j := len(y) - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out strings.Builder
	i, j := 0, 0
	for i < len(x) || j < len(y) {
		switch {
		case i < len(x) && j < len(y) && x[i] == y[j]:
			out.WriteString("  " + x[i] + "\n")
			i, j = i+1, j+1
		case j < len(y) && (i == len(x) || lcs[i][j+1] >= lcs[i+1][j]):
			out.WriteString("+ " + y[j] + "\n")
			j++
		default:
			out.WriteString("- " + x[i] + "\n")
			i++
		}
	}
	return out.String()
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}
