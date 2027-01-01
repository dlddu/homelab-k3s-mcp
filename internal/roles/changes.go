package roles

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/approvalgate"
)

// Kinds of change a proposal can carry (prd-roles AC7).
const (
	ChangeVersion    = "version"
	ChangePermission = "permission"
)

// Statuses of a proposal. It moves only forward: pending to applying,
// rejected, expired or refused; applying to applied or failed.
const (
	ChangePending  = "pending"
	ChangeApplying = "applying"
	ChangeApplied  = "applied"
	ChangeRejected = "rejected"
	ChangeExpired  = "expired"
	// ChangeRefused is an approval no human gave: the owner's auto-response.
	ChangeRefused = "refused"
	ChangeFailed  = "failed"
)

// maxReason bounds a proposal's reason, which the approver reads.
const maxReason = 2000

// Change is a proposal to change a role, frozen when it is made: what is
// applied once approved is exactly this, against the base it names.
type Change struct {
	ID   int64
	Role string
	Kind string
	// Base is the version or permission revision the proposal was written
	// against. If another was saved since, applying fails instead of
	// overwriting it.
	Base int64
	// Content is a version proposal's new content.
	Content string
	// Tools and Grades are a permission proposal's new permission.
	Tools      []string
	Grades     map[string]int
	Reason     string
	ProposedBy string
	ProposedAt time.Time
	ApprovalID string
	Status     string
	StatusNote string
	SettledAt  string
}

// Note is what the version or permission a proposal becomes says of itself.
func (c Change) Note() string {
	note := []rune(fmt.Sprintf("변경 제안 #%d: %s", c.ID, c.Reason))
	if len(note) > maxNote {
		note = append(note[:maxNote-1], '…')
	}
	return string(note)
}

// Permission is a permission proposal's permission, as SavePermission takes it.
func (c Change) Permission() Permission {
	return Permission{Role: c.Role, Tools: c.Tools, Grades: c.Grades, CreatedBy: c.ProposedBy, Note: c.Note()}
}

// Version is a version proposal's version, as AddVersion takes it.
func (c Change) Version() Version {
	return Version{Role: c.Role, Content: c.Content, CreatedBy: c.ProposedBy, Note: c.Note()}
}

type changePayload struct {
	Content string         `json:"content,omitempty"`
	Tools   []string       `json:"tools,omitempty"`
	Grades  map[string]int `json:"grades,omitempty"`
}

// CheckChange checks a proposal before anyone is asked about it and returns
// it normalized.
func CheckChange(c Change) (Change, error) {
	if !slug.MatchString(c.Role) {
		return Change{}, invalid("역할 이름이 올바르지 않습니다: %q", c.Role)
	}
	reason, err := checkText("이유", c.Reason, maxReason)
	if err != nil {
		return Change{}, err
	}
	if reason == "" {
		return Change{}, invalid("변경 제안에는 이유가 있어야 합니다")
	}
	c.Reason = reason
	switch c.Kind {
	case ChangeVersion:
		content, err := checkText("내용", strings.ReplaceAll(c.Content, "\r\n", "\n"), MaxContent)
		if err != nil {
			return Change{}, err
		}
		if content == "" {
			return Change{}, invalid("새 버전의 내용이 비어 있습니다")
		}
		c.Content, c.Tools, c.Grades = content, nil, nil
	case ChangePermission:
		p, err := NormalizePermission(Permission{Tools: c.Tools, Grades: c.Grades})
		if err != nil {
			return Change{}, err
		}
		c.Content, c.Tools, c.Grades = "", p.Tools, p.Grades
	default:
		return Change{}, invalid("변경 종류는 version 이나 permission 입니다 (받은 값 %q)", c.Kind)
	}
	return c, nil
}

// AddChange records a checked proposal and returns its id.
func (s *Store) AddChange(ctx context.Context, c Change) (int64, error) {
	payload, err := json.Marshal(changePayload{Content: c.Content, Tools: c.Tools, Grades: c.Grades})
	if err != nil {
		return 0, err
	}
	if err := s.ensure(ctx); err != nil {
		return 0, err
	}
	result, err := s.sql.SQLExec(scoped(ctx), database, `INSERT INTO role_change
(role, kind, base, payload, reason, proposed_by, proposed_at, approval_id, status, status_note, settled_at)
SELECT name, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, CASE WHEN ?9 IN ('pending', 'applying') THEN '' ELSE ?7 END
FROM role WHERE name = ?1`,
		[]any{c.Role, c.Kind, c.Base, string(payload), c.Reason, c.ProposedBy, s.stamp(), c.ApprovalID, c.Status, c.StatusNote})
	if err != nil {
		return 0, err
	}
	if result.RowsAffected == 0 {
		return 0, invalid("%s 역할이 없습니다", c.Role)
	}
	return result.LastInsertRowID, nil
}

// SettleChange moves a proposal on. It fails when the proposal is not where
// from says, so two servers never both apply one.
func (s *Store) SettleChange(ctx context.Context, id int64, from, to, note string) error {
	n, err := s.exec(ctx, `UPDATE role_change SET status = ?3, status_note = ?4,
settled_at = CASE WHEN ?3 = 'applying' THEN '' ELSE ?5 END WHERE id = ?1 AND status = ?2`,
		id, from, to, note, s.stamp())
	if err != nil {
		return err
	}
	if n == 0 {
		return invalid("변경 제안 #%d 은 이미 %s 상태가 아닙니다", id, from)
	}
	return nil
}

const changeColumns = `id, role, kind, base, payload, reason, proposed_by, proposed_at, approval_id, status, status_note, settled_at`

func scanChange(row []json.RawMessage) (Change, error) {
	var c Change
	var payload string
	if err := scan(row, &c.ID, &c.Role, &c.Kind, &c.Base, &payload, &c.Reason, &c.ProposedBy, &c.ProposedAt,
		&c.ApprovalID, &c.Status, &c.StatusNote, &c.SettledAt); err != nil {
		return Change{}, err
	}
	var p changePayload
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return Change{}, fmt.Errorf("change %d payload: %w", c.ID, err)
	}
	c.Content, c.Tools, c.Grades = p.Content, p.Tools, p.Grades
	return c, nil
}

func (s *Store) changes(ctx context.Context, where string, params ...any) ([]Change, error) {
	rows, err := s.query(ctx, `SELECT `+changeColumns+` FROM role_change `+where, params...)
	if err != nil {
		return nil, err
	}
	out := make([]Change, 0, len(rows))
	for _, row := range rows {
		c, err := scanChange(row)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// PendingChanges lists the proposals still waiting for a decision, oldest
// first.
func (s *Store) PendingChanges(ctx context.Context) ([]Change, error) {
	return s.changes(ctx, `WHERE status = 'pending' ORDER BY id`)
}

// RecentChanges lists the newest proposals, newest first.
func (s *Store) RecentChanges(ctx context.Context, limit int) ([]Change, error) {
	return s.changes(ctx, `ORDER BY id DESC LIMIT ?`, limit)
}

// LatestVersion is the newest version number of role, 0 before the first. A
// version proposal is written against it.
func (s *Store) LatestVersion(ctx context.Context, role string) (int64, error) {
	rows, err := s.query(ctx, `SELECT coalesce(max(version), 0) FROM role_version WHERE role = ?`, role)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	var n int64
	err = scan(rows[0], &n)
	return n, err
}

// Approvals reads the status of an approval request (approvalgate.Asker).
type Approvals interface {
	Check(ctx context.Context, requestID string) (string, error)
}

// SettleChanges moves on every pending proposal whose approval was decided:
// an approved one is applied exactly as it was frozen, a rejected or expired
// one is closed. It returns what it could not settle; those stay pending and
// the next call tries again.
func (s *Store) SettleChanges(ctx context.Context, approvals Approvals) []error {
	pending, err := s.PendingChanges(ctx)
	if err != nil {
		return []error{err}
	}
	var errs []error
	for _, c := range pending {
		status, err := approvals.Check(ctx, c.ApprovalID)
		if err != nil {
			errs = append(errs, fmt.Errorf("change %d: %w", c.ID, err))
			continue
		}
		switch status {
		case approvalgate.StatusApproved:
			err = s.ApplyChange(ctx, c, ChangePending)
		case approvalgate.StatusRejected:
			err = s.SettleChange(ctx, c.ID, ChangePending, ChangeRejected, "승인 요청이 거절됐습니다")
		case approvalgate.StatusExpired:
			err = s.SettleChange(ctx, c.ID, ChangePending, ChangeExpired, "승인 요청이 기한 안에 결정되지 않았습니다")
		case approvalgate.StatusPending, "":
		default:
			err = fmt.Errorf("unknown approval status %q", status)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("change %d: %w", c.ID, err))
		}
	}
	return errs
}

// ApplyChange applies a proposal that is at from (pending once approved, or
// applying for a narrowing recorded that way). It claims the proposal first,
// so a proposal is applied at most once; a base that moved since the proposal
// fails it rather than overwriting the newer change.
func (s *Store) ApplyChange(ctx context.Context, c Change, from string) error {
	if from != ChangeApplying {
		if err := s.SettleChange(ctx, c.ID, from, ChangeApplying, ""); err != nil {
			return err
		}
	}
	var err error
	switch c.Kind {
	case ChangeVersion:
		err = s.AddVersion(ctx, c.Version(), c.Base)
	case ChangePermission:
		err = s.SavePermission(ctx, c.Permission(), c.Base)
	default:
		err = fmt.Errorf("unknown change kind %q", c.Kind)
	}
	if err != nil {
		if serr := s.SettleChange(ctx, c.ID, ChangeApplying, ChangeFailed, err.Error()); serr != nil {
			return serr
		}
		return nil
	}
	return s.SettleChange(ctx, c.ID, ChangeApplying, ChangeApplied, "반영했습니다")
}
