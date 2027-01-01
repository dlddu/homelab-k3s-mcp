package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/roles"
	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
)

// RoleStore is the part of roles.Store the role_* tools use. It has nothing
// that changes a role: that is the admin page's alone.
type RoleStore interface {
	Roles(ctx context.Context) ([]roles.Role, error)
	WorkTypes(ctx context.Context) ([]roles.WorkType, error)
	Version(ctx context.Context, role string, version int64) (roles.Role, roles.Version, error)
	Route(ctx context.Context, workType string) (roles.Role, error)
	Bind(ctx context.Context, b roles.Binding) error
	BindingOf(ctx context.Context, session string) (roles.Binding, error)
	CurrentPermission(ctx context.Context, role string) (roles.Permission, bool, error)
}

// WithRoles installs the role store.
func WithRoles(store RoleStore) Option {
	return func(h *Handler) {
		if store != nil {
			h.roles = store
			h.roleBindings = &sync.Map{}
		}
	}
}

type rolesUnavailable struct{}

func (rolesUnavailable) Error() string {
	return "roles unavailable: OPENSEARCH_ENDPOINT is not set to a docstore with tenants"
}
func (rolesUnavailable) Unavailable() bool { return true }

func (h *Handler) roleGet(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok && !isNullArg(raw) {
		return nil, errf(-32602, "arguments must be an object")
	}
	role := optionalString(obj, "role")
	if obj["role"] != nil && role == nil {
		return nil, errf(-32602, "role must be a non-empty string")
	}
	var version int64
	if v := obj["version"]; v != nil {
		n, ok := intValue(v)
		if !ok || n < 1 {
			return nil, errf(-32602, "version must be a positive integer")
		}
		if role == nil {
			return nil, errf(-32602, "version needs role")
		}
		version = n
	}
	if h.roles == nil {
		return toolError(ctx, rolesUnavailable{}), nil
	}
	caller, err := roles.CallerOf(ctx, sessionIDFrom(ctx))
	if err != nil {
		return toolError(ctx, err), nil
	}
	if !caller.Owner {
		return h.ownRole(ctx, caller.Session, role, version), nil
	}
	if role == nil {
		return h.roleOverview(ctx), nil
	}
	r, v, err := h.roles.Version(ctx, *role, version)
	if err != nil {
		return toolError(ctx, err), nil
	}
	payload := versionFields(r, v)
	payload["currentVersion"] = r.Version
	return successResult(payload), nil
}

func (h *Handler) ownRole(ctx context.Context, session string, role *string, version int64) any {
	bound, err := h.bindingOf(ctx, session)
	if err != nil {
		return toolError(ctx, err)
	}
	if (role != nil && *role != bound.Role) || (version != 0 && version != bound.Version) {
		return toolText(fmt.Sprintf("this session works as role %q version %d and can read only that; call role_get without arguments",
			bound.Role, bound.Version), true)
	}
	r, v, err := h.roles.Version(ctx, bound.Role, bound.Version)
	if err != nil {
		return toolError(ctx, err)
	}
	payload := versionFields(r, v)
	payload["workType"] = bound.WorkType
	payload["session"] = bound.Session
	if sc := roleScopeFrom(ctx); sc != nil && sc.err == nil {
		payload["permission"] = sc.fields()
	}
	return successResult(payload)
}

func (h *Handler) roleOverview(ctx context.Context) any {
	all, err := h.roles.Roles(ctx)
	if err != nil {
		return toolError(ctx, err)
	}
	routes, err := h.roles.WorkTypes(ctx)
	if err != nil {
		return toolError(ctx, err)
	}
	roleItems := make([]any, 0, len(all))
	for _, r := range all {
		roleItems = append(roleItems, map[string]any{"role": r.Name, "title": r.Title, "currentVersion": r.Version})
	}
	routeItems := make([]any, 0, len(routes))
	for _, w := range routes {
		routeItems = append(routeItems, map[string]any{"workType": w.Name, "role": w.Role, "description": w.Description})
	}
	return successResult(map[string]any{"roles": roleItems, "workTypes": routeItems})
}

func versionFields(r roles.Role, v roles.Version) map[string]any {
	return map[string]any{
		"role":      r.Name,
		"title":     r.Title,
		"version":   v.Version,
		"note":      v.Note,
		"createdAt": v.CreatedAt.UTC().Format(time.RFC3339),
		"content":   v.Content,
	}
}

func (h *Handler) roleSessionStart(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, ok := decodeObject(raw)
	if !ok {
		return nil, errf(-32602, "arguments must be an object")
	}
	for _, key := range []string{"workType", "workloadType"} {
		if optionalString(obj, key) == nil {
			return nil, errf(-32602, "%s is required", key)
		}
	}
	workType := *optionalString(obj, "workType")
	var prompt string
	if v := obj["prompt"]; v != nil {
		if prompt, ok = v.(string); !ok || strings.TrimSpace(prompt) == "" {
			return nil, errf(-32602, "prompt must be a non-empty string")
		}
	}
	req, rerr := createRequestArgs(obj)
	if rerr != nil {
		return nil, rerr
	}
	req.Role = true
	if h.roles == nil {
		return toolError(ctx, rolesUnavailable{}), nil
	}
	caller, err := roles.CallerOf(ctx, sessionIDFrom(ctx))
	if err != nil {
		return toolError(ctx, err), nil
	}
	if !caller.Owner {
		return toolError(ctx, errors.New("only the owner starts role sessions, so nothing was created")), nil
	}
	role, err := h.roles.Route(ctx, workType)
	if err != nil {
		return toolError(ctx, err), nil
	}

	known := map[string]any{"role": role.Name, "version": role.Version, "workType": workType}
	return h.provision(ctx, "role_session_start", req, known, func(ctx context.Context) (*sessionplatform.Session, map[string]any, error) {
		created, err := h.sessionPlatform.CreateSession(ctx, req)
		if err != nil {
			return nil, nil, err
		}
		// Bound before anything is written to it: no turn of a role session
		// runs without its role on record.
		if err := h.roles.Bind(ctx, roles.Binding{
			Session: created.ID, Role: role.Name, Version: role.Version, WorkType: workType, StartedBy: caller.Identity,
		}); err != nil {
			return nil, nil, h.discardUnbound(ctx, created.ID, err)
		}
		detail := map[string]any{"role": role.Name, "version": role.Version, "workType": workType}
		if prompt != "" {
			detail["prompt"] = h.firstPrompt(ctx, created.ID, prompt)
		}
		return created, detail, nil
	}), nil
}

func (h *Handler) discardUnbound(ctx context.Context, id string, cause error) error {
	if err := h.sessionPlatform.DeleteSession(ctx, id); err != nil {
		return fmt.Errorf("the session's role could not be recorded, so no prompt was sent: %w; its new session %s could not be deleted either (%v), delete it with session_delete", cause, id, err)
	}
	return fmt.Errorf("the session's role could not be recorded, so no prompt was sent and the new session was deleted: %w", cause)
}

// firstPrompt reports a failed write instead of failing the start: the session
// is there, bound, and takes the same prompt through session_write.
func (h *Handler) firstPrompt(ctx context.Context, id, prompt string) map[string]any {
	written, err := h.sessionPlatform.WriteSession(ctx, id, prompt, sessionplatform.WriteOptions{})
	if err != nil {
		return map[string]any{
			"sent":  false,
			"error": err.Error(),
			"next":  "the session is bound to its role but has no prompt yet; send it with session_write",
		}
	}
	sent := map[string]any{"sent": true}
	if written.Ticket != "" {
		sent["ticket"] = written.Ticket
	}
	if written.AcceptedSeq != nil {
		sent["accepted_seq"] = *written.AcceptedSeq
	}
	return sent
}
