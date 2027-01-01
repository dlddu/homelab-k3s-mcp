package server_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/approvalgate"
	"github.com/dlddu/homelab-k3s-mcp/internal/mcp"
	"github.com/dlddu/homelab-k3s-mcp/internal/roles"
	"github.com/dlddu/homelab-k3s-mcp/internal/server"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

// prd-roles AC7: a role change is proposed frozen, asked of the owner without
// waiting, and a narrowing of a permission is applied at once.

type changeStore struct {
	fakeRoles
	added   []roles.Change
	applied []string
}

func (s *changeStore) LatestVersion(context.Context, string) (int64, error) { return 2, nil }
func (s *changeStore) AddChange(_ context.Context, c roles.Change) (int64, error) {
	s.added = append(s.added, c)
	return int64(len(s.added)), nil
}
func (s *changeStore) ApplyChange(_ context.Context, c roles.Change, from string) error {
	s.applied = append(s.applied, from)
	return nil
}

type askingGate struct {
	recordingGate
	asked  []string
	status string
}

func (g *askingGate) Ask(ctx context.Context, call approvalgate.Call, timeout time.Duration) (approvalgate.Ticket, error) {
	text, _ := call.Describe(ctx)
	g.asked = append(g.asked, text)
	if timeout < 24*time.Hour {
		return approvalgate.Ticket{}, errors.New("a proposal must not expire within a day")
	}
	return approvalgate.Ticket{ID: "req-1", Status: g.status}, nil
}
func (g *askingGate) Check(context.Context, string) (string, error) { return g.status, nil }

func changeApp(store *changeStore, gate approvalgate.Gate, notices *fakePocketAide) http.Handler {
	store.bindings = map[string]roles.Binding{"s-9": {Session: "s-9", Role: "ops", Version: 2, WorkType: "incident"}}
	store.permission = &roles.Permission{Role: "ops", Revision: 4, Tools: []string{"role_change_request", "session_list", "session_write"},
		Grades: map[string]int{"incident": 1}}
	store.trace = &[]string{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(),
		&fakeSessionPlatform{}, mcp.WithRoles(store), mcp.WithGate(gate, nil), mcp.WithPocketAide(notices))
	return as(tenancy.APIKey("k", "1"), "s-9", app)
}

func TestVersionProposalIsAskedAndLeftPending(t *testing.T) {
	store, gate, notices := &changeStore{}, &askingGate{status: approvalgate.StatusPending}, &fakePocketAide{}
	app := changeApp(store, gate, notices)
	body := callTool(t, app, 1, "role_change_request", map[string]any{
		"role": "ops", "kind": "version", "content": "둘째 지침\n셋째 줄", "rationale": "교훈 반영",
	})
	sc := at(t, body, "result", "structuredContent")
	if at(t, sc, "status") != "pending" || at(t, sc, "approvalId") != "req-1" || at(t, sc, "base") != float64(2) {
		t.Fatalf("result = %v", sc)
	}
	if len(gate.asked) != 1 || !strings.Contains(gate.asked[0], "  둘째 지침\n+ 셋째 줄") || !strings.Contains(gate.asked[0], "이유: 교훈 반영") {
		t.Errorf("asked %q", gate.asked)
	}
	c := store.added[0]
	if c.ProposedBy != "session s-9" || c.Content != "둘째 지침\n셋째 줄" || c.ApprovalID != "req-1" || c.Status != roles.ChangePending {
		t.Errorf("recorded %+v", c)
	}
}

func TestAutoApprovedProposalIsRefused(t *testing.T) {
	store := &changeStore{}
	app := changeApp(store, &askingGate{status: approvalgate.StatusApproved}, &fakePocketAide{})
	body := callTool(t, app, 1, "role_change_request", map[string]any{"role": "ops", "kind": "version", "content": "x", "rationale": "r"})
	if got := at(t, body, "result", "structuredContent", "status"); got != "refused" {
		t.Fatalf("status = %v", got)
	}
	if store.added[0].Status != roles.ChangeRefused {
		t.Errorf("recorded %+v", store.added[0])
	}
}

func TestPermissionProposals(t *testing.T) {
	t.Run("narrowing applies at once", func(t *testing.T) {
		store, gate, notices := &changeStore{}, &askingGate{status: approvalgate.StatusPending}, &fakePocketAide{}
		body := callTool(t, changeApp(store, gate, notices), 1, "role_change_request", map[string]any{
			"role": "ops", "kind": "permission", "tools": []string{"session_list"}, "grades": map[string]int{"incident": 0}, "rationale": "안 쓰는 도구",
		})
		if got := at(t, body, "result", "structuredContent", "status"); got != "applied" {
			t.Fatalf("status = %v", got)
		}
		if len(gate.asked) != 0 || len(store.applied) != 1 || store.applied[0] != roles.ChangeApplying {
			t.Errorf("asked %d, applied %v", len(gate.asked), store.applied)
		}
		if len(notices.calls) != 1 || !strings.Contains(notices.calls[0].title, "ops") {
			t.Errorf("owner not told: %+v", notices.calls)
		}
	})
	t.Run("widening is asked", func(t *testing.T) {
		store, gate := &changeStore{}, &askingGate{status: approvalgate.StatusPending}
		body := callTool(t, changeApp(store, gate, &fakePocketAide{}), 1, "role_change_request", map[string]any{
			"role": "ops", "kind": "permission", "tools": []string{"session_list", "session_delete"}, "rationale": "정리",
		})
		if got := at(t, body, "result", "structuredContent", "status"); got != "pending" {
			t.Fatalf("status = %v", got)
		}
		for _, want := range []string{"권한 판 4 → 5", "+ 도구 session_delete", "- 도구 session_write", "~ incident 등급 1 → 0"} {
			if !strings.Contains(gate.asked[0], want) {
				t.Errorf("asked text lacks %q: %s", want, gate.asked[0])
			}
		}
	})
}

func TestProposalRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		gate approvalgate.Gate
		args map[string]any
		want string
	}{
		"no rationale":  {&askingGate{}, map[string]any{"role": "ops", "kind": "version", "content": "x", "rationale": " "}, "이유"},
		"unknown kind":  {&askingGate{}, map[string]any{"role": "ops", "kind": "route", "rationale": "r"}, "version 이나 permission"},
		"grade 2":       {&askingGate{}, map[string]any{"role": "ops", "kind": "permission", "grades": map[string]int{"incident": 2}, "rationale": "r"}, "0이나 1"},
		"no one to ask": {&recordingGate{}, map[string]any{"role": "ops", "kind": "version", "content": "x", "rationale": "r"}, "not configured"},
	} {
		store := &changeStore{}
		text := resultText(t, callTool(t, changeApp(store, tc.gate, &fakePocketAide{}), 1, "role_change_request", tc.args))
		if !strings.Contains(text, tc.want) || len(store.added) != 0 {
			t.Errorf("%s: %q, recorded %d", name, text, len(store.added))
		}
	}
}
