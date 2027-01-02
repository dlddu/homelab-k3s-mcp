package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/dlddu/homelab-k3s-mcp/internal/agentoffice"
	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
)

// roleReadTool is open to every role session: without it a session could not
// learn what it is. agent-office refuses what it should not read.
const roleReadTool = "role_get"

// Tools is every tool this server offers, marked read-only where its
// annotations say so.
func Tools() []agentoffice.Tool {
	out := make([]agentoffice.Tool, 0, len(advertisedTools))
	for _, t := range advertisedTools {
		out = append(out, agentoffice.Tool{Name: t.name, ReadOnly: t.readOnly})
	}
	return out
}

// roleKind is what session-platform says of a calling session.
type roleKind int

const (
	plainSession roleKind = iota
	roleSession
	// foreignSession is not one of this server's tenant.
	foreignSession
	unknownSession
)

func (h *Handler) kindOf(ctx context.Context, session string) roleKind {
	s, err := h.sessionPlatform.GetSession(ctx, session)
	switch {
	case err == nil && s.Role:
		return roleSession
	case err == nil:
		return plainSession
	case sessionplatform.IsNotFound(err):
		return foreignSession
	default:
		slog.WarnContext(ctx, "session-platform could not say whether a session is a role session", "session", session, "error", err)
		return unknownSession
	}
}

// roleRefusals asks agent-office which of tools the calling session may not
// call, and why (prd-roles AC6). nil means the caller is not limited by a
// role: the owner, a caller that is not a session, and a session started
// without a role. A role session whose permission cannot be read is refused
// everything but roleReadTool; a session without a role never depends on
// agent-office answering.
func (h *Handler) roleRefusals(ctx context.Context, tools []agentoffice.Tool) map[string]string {
	if h.office == nil {
		return nil
	}
	caller, err := roleCaller(ctx)
	if err != nil || caller.Owner {
		return nil
	}
	if _, plain := h.plainSessions.Load(caller.Session); plain {
		return nil
	}
	kind := h.kindOf(ctx, caller.Session)
	if kind == plainSession {
		// A session never becomes a role session later.
		h.plainSessions.Store(caller.Session, true)
		return nil
	}
	access, err := h.office.Access(ctx, caller.Session, tools)
	switch {
	case err != nil && kind == foreignSession:
		// Role sessions are started in this server's own tenant, so this is a
		// session without a role that agent-office could not confirm as one.
		slog.WarnContext(ctx, "agent-office could not confirm that another tenant's session has no role", "session", caller.Session, "error", err)
		return nil
	case err == nil && access.Role == "" && kind == roleSession:
		err = errors.New("it was started as a role session, but agent-office knows no role for it")
	case err == nil && access.Role == "":
		h.plainSessions.Store(caller.Session, true)
		return nil
	}
	refusals := make(map[string]string, len(tools))
	for _, t := range tools {
		// What agent-office did not decide stays refused.
		refusals[t.Name] = fmt.Sprintf("refused: whether this role session may call %s could not be decided", t.Name)
		if err != nil {
			refusals[t.Name] += fmt.Sprintf(", so it may call only %s: %v", roleReadTool, err)
		}
	}
	for _, d := range access.Decisions {
		if d.Allowed {
			delete(refusals, d.Tool)
		} else if d.Reason != "" {
			refusals[d.Tool] = d.Reason
		}
	}
	delete(refusals, roleReadTool)
	return refusals
}

// roleRefusal is why the calling session may not call tool, or "".
func (h *Handler) roleRefusal(ctx context.Context, tool string) string {
	if tool == roleReadTool {
		return ""
	}
	for _, t := range advertisedTools {
		if t.name == tool {
			return h.roleRefusals(ctx, []agentoffice.Tool{{Name: t.name, ReadOnly: t.readOnly}})[tool]
		}
	}
	return ""
}
