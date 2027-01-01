package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/dlddu/homelab-k3s-mcp/internal/roles"
)

// Tools is every tool this server offers, marked read-only where its
// annotations say so. The admin page's permission form lists these.
func Tools() []roles.Tool {
	out := make([]roles.Tool, 0, len(advertisedTools))
	for _, t := range advertisedTools {
		out = append(out, roles.Tool{Name: t.name, ReadOnly: t.readOnly})
	}
	return out
}

var readOnlyTools = func() map[string]bool {
	out := map[string]bool{}
	for _, t := range advertisedTools {
		out[t.name] = t.readOnly
	}
	return out
}()

// roleScope is what a role session may call on this request (prd-roles AC6).
// It is worked out once per request from the newest permission of the
// session's role, never from a copy taken when the session started.
type roleScope struct {
	binding  roles.Binding
	revision int64
	grade    int
	allowed  map[string]bool
	// err is set when the binding or permission could not be read. The
	// session is then refused everything but roles.ReadTool.
	err error
}

type roleScopeKey struct{}

func roleScopeFrom(ctx context.Context) *roleScope {
	sc, _ := ctx.Value(roleScopeKey{}).(*roleScope)
	return sc
}

func (sc *roleScope) allows(tool string) bool {
	if sc == nil || tool == roles.ReadTool {
		return true
	}
	return sc.err == nil && sc.allowed[tool]
}

func (sc *roleScope) tools() []string {
	out := []string{roles.ReadTool}
	for t := range sc.allowed {
		if t != roles.ReadTool {
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return out
}

// withRoleScope limits a role session's request to its role's permission. The
// owner, a session started without a role and any caller that is not a
// session are left as they are.
func (h *Handler) withRoleScope(ctx context.Context) context.Context {
	if h.roles == nil {
		return ctx
	}
	caller, err := roles.CallerOf(ctx, sessionIDFrom(ctx))
	if err != nil || caller.Owner {
		return ctx
	}
	b, err := h.bindingOf(ctx, caller.Session)
	if errors.Is(err, roles.ErrNoBinding) {
		return ctx
	}
	if err != nil {
		return context.WithValue(ctx, roleScopeKey{}, &roleScope{err: err})
	}
	sc := &roleScope{binding: b, allowed: map[string]bool{}}
	p, ok, err := h.roles.CurrentPermission(ctx, b.Role)
	if err != nil {
		sc.err = err
		return context.WithValue(ctx, roleScopeKey{}, sc)
	}
	if ok {
		sc.revision, sc.grade = p.Revision, p.Grade(b.WorkType)
		for _, t := range p.Tools {
			if sc.grade == roles.GradeRead && !readOnlyTools[t] {
				continue
			}
			sc.allowed[t] = true
		}
	}
	return context.WithValue(ctx, roleScopeKey{}, sc)
}

// bindingOf remembers the bindings it finds: a session never changes roles.
// It does not remember their absence, which role_session_start ends.
func (h *Handler) bindingOf(ctx context.Context, session string) (roles.Binding, error) {
	if h.roleBindings == nil {
		return h.roles.BindingOf(ctx, session)
	}
	if b, ok := h.roleBindings.Load(session); ok {
		return b.(roles.Binding), nil
	}
	b, err := h.roles.BindingOf(ctx, session)
	if err != nil {
		return roles.Binding{}, err
	}
	h.roleBindings.Store(session, b)
	return b, nil
}

// roleRefusal is why a role session may not call tool, or "".
func roleRefusal(ctx context.Context, tool string) string {
	sc := roleScopeFrom(ctx)
	if sc.allows(tool) {
		return ""
	}
	if sc.err != nil {
		return fmt.Sprintf("refused: this role session's permission could not be read, so it may call only %s: %v", roles.ReadTool, sc.err)
	}
	if sc.revision == 0 {
		return fmt.Sprintf("refused: role %q has no permission written yet, so its sessions may call only %s; the owner grants tools on the admin page",
			sc.binding.Role, roles.ReadTool)
	}
	return fmt.Sprintf("refused: role %q (work type %q, grade %d, permission revision %d) may not call %s; role_get lists what it may call",
		sc.binding.Role, sc.binding.WorkType, sc.grade, sc.revision, tool)
}

func (sc *roleScope) fields() map[string]any {
	return map[string]any{"revision": sc.revision, "grade": sc.grade, "tools": sc.tools()}
}
