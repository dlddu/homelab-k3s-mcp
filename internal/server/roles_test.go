package server_test

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/mcp"
	"github.com/dlddu/homelab-k3s-mcp/internal/roles"
	"github.com/dlddu/homelab-k3s-mcp/internal/server"
	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

// fakeRoles holds one role, "ops" at version 2, doing the work type "incident".
// trace is shared with the session platform fake, so a test sees the order.
type fakeRoles struct {
	bindings map[string]roles.Binding
	bindErr  error
	trace    *[]string
	// permission is ops's newest permission; nil means none was written.
	permission *roles.Permission
	permErr    error
	// bindingReads counts BindingOf calls.
	bindingReads int
}

func (f *fakeRoles) CurrentPermission(_ context.Context, role string) (roles.Permission, bool, error) {
	if f.permErr != nil || f.permission == nil || role != f.permission.Role {
		return roles.Permission{}, false, f.permErr
	}
	return *f.permission, true, nil
}

func (f *fakeRoles) Roles(context.Context) ([]roles.Role, error) {
	return []roles.Role{{Name: "ops", Title: "운영", Version: 2}}, nil
}
func (f *fakeRoles) WorkTypes(context.Context) ([]roles.WorkType, error) {
	return []roles.WorkType{{Name: "incident", Role: "ops", Description: "장애 조사"}}, nil
}
func (f *fakeRoles) Version(_ context.Context, role string, version int64) (roles.Role, roles.Version, error) {
	r := roles.Role{Name: "ops", Title: "운영", Version: 2}
	if version == 0 {
		version = r.Version
	}
	if role != "ops" || version > 2 {
		return roles.Role{}, roles.Version{}, errors.New("no such version")
	}
	content := []string{"", "첫 지침", "둘째 지침"}[version]
	return r, roles.Version{Role: role, Version: version, Content: content, CreatedAt: time.Unix(0, 0)}, nil
}
func (f *fakeRoles) Route(_ context.Context, workType string) (roles.Role, error) {
	if workType != "incident" {
		return roles.Role{}, errors.New("no work type")
	}
	return roles.Role{Name: "ops", Title: "운영", Version: 2}, nil
}
func (f *fakeRoles) Bind(_ context.Context, b roles.Binding) error {
	*f.trace = append(*f.trace, "bind "+b.Session+" "+b.Role+" "+b.WorkType+" by "+b.StartedBy)
	return f.bindErr
}
func (f *fakeRoles) BindingOf(_ context.Context, session string) (roles.Binding, error) {
	f.bindingReads++
	b, ok := f.bindings[session]
	if !ok {
		return roles.Binding{}, roles.ErrNoBinding
	}
	return b, nil
}

func rolesApp(store *fakeRoles, opts ...mcp.Option) (http.Handler, *fakeSessionPlatform) {
	trace := []string{}
	store.trace = &trace
	platform := &fakeSessionPlatform{}
	platform.createResponse = func(req sessionplatform.CreateRequest) (*sessionplatform.Session, error) {
		trace = append(trace, "create "+req.Name+" "+req.WorkloadType)
		return &sessionplatform.Session{ID: "s-1", Name: req.Name, WorkloadType: req.WorkloadType, State: "active", Role: req.Role}, nil
	}
	platform.writeResponse = func(id, payload string) (*sessionplatform.WriteResult, error) {
		trace = append(trace, "write "+id+" "+payload)
		return &sessionplatform.WriteResult{Ticket: "t-1"}, nil
	}
	platform.deleteResponse = func(id string) error {
		trace = append(trace, "delete "+id)
		return nil
	}
	return server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), platform,
		append([]mcp.Option{mcp.WithRoles(store)}, opts...)...), platform
}

func as(identity tenancy.Identity, session string, app http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if session != "" {
			r.Header.Set(mcp.SessionIDHeader, session)
		}
		app.ServeHTTP(w, r.WithContext(tenancy.WithIdentity(r.Context(), identity)))
	})
}

func resultText(t *testing.T, body map[string]any) string {
	t.Helper()
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	return text
}

var startArgs = map[string]any{"workType": "incident", "name": "조사", "workloadType": "codex-task", "prompt": "시작"}

func TestRoleSessionIsBoundBeforeItsFirstPrompt(t *testing.T) {
	store := &fakeRoles{}
	app, platform := rolesApp(store)
	body := callTool(t, as(tenancy.JWT("me"), "", app), 1, "role_session_start", startArgs)
	want := []string{"create 조사 codex-task", "bind s-1 ops incident by jwt:me", "write s-1 시작"}
	if !slices.Equal(*store.trace, want) {
		t.Fatalf("trace = %q, want %q", *store.trace, want)
	}
	if len(platform.createCalls) != 1 || !platform.createCalls[0].Role {
		t.Errorf("the session was not created as a role session: %+v", platform.createCalls)
	}
	sc := at(t, body, "result", "structuredContent")
	if at(t, sc, "session", "id") != "s-1" || at(t, sc, "session", "role") != true || at(t, sc, "role") != "ops" || at(t, sc, "version") != float64(2) ||
		at(t, sc, "prompt", "sent") != true || at(t, sc, "prompt", "ticket") != "t-1" {
		t.Errorf("structuredContent = %v", sc)
	}
}

func TestUnrecordedRoleSessionIsDeletedWithoutAPrompt(t *testing.T) {
	store := &fakeRoles{bindErr: errors.New("docstore is down")}
	app, platform := rolesApp(store)
	body := callTool(t, as(tenancy.JWT("me"), "", app), 1, "role_session_start", startArgs)
	if at(t, body, "result", "isError") != true || !strings.Contains(resultText(t, body), "docstore is down") {
		t.Errorf("result = %v", at(t, body, "result"))
	}
	if len(platform.writeCalls) != 0 || !slices.Equal(platform.deleteCalls, []string{"s-1"}) {
		t.Errorf("writes %v, deletes %v", platform.writeCalls, platform.deleteCalls)
	}
}

func TestUndeliveredFirstPromptIsReportedAndTheSessionKept(t *testing.T) {
	app, platform := rolesApp(&fakeRoles{})
	platform.writeResponse = func(string, string) (*sessionplatform.WriteResult, error) { return nil, errors.New("queue full") }
	body := callTool(t, as(tenancy.JWT("me"), "", app), 1, "role_session_start", startArgs)
	prompt := at(t, body, "result", "structuredContent", "prompt")
	if at(t, prompt, "sent") != false || at(t, prompt, "error") != "queue full" || len(platform.deleteCalls) != 0 {
		t.Errorf("prompt = %v, deletes %v", prompt, platform.deleteCalls)
	}
}

func TestPendingRoleSessionIsStillBoundAndReported(t *testing.T) {
	store := &fakeRoles{}
	app, platform := rolesApp(store, mcp.WithSessionCreateWait(10*time.Millisecond))
	create, release := platform.createResponse, make(chan struct{})
	platform.createResponse = func(req sessionplatform.CreateRequest) (*sessionplatform.Session, error) {
		<-release
		return create(req)
	}
	owner := as(tenancy.JWT("me"), "", app)
	sc := at(t, callTool(t, owner, 1, "role_session_start", startArgs), "result", "structuredContent")
	if at(t, sc, "pending") != true || at(t, sc, "role") != "ops" || !strings.Contains(at(t, sc, "message").(string), "role_session_start again") {
		t.Fatalf("structuredContent = %v", sc)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		listed := at(t, callTool(t, owner, 2, "session_list", map[string]any{}), "result", "structuredContent", "pendingCreates", 0)
		if at(t, listed, "state") == "created" {
			if at(t, listed, "id") != "s-1" || at(t, listed, "role") != "ops" || at(t, listed, "prompt", "sent") != true {
				t.Errorf("pendingCreates = %v", listed)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("never finished: %v", listed)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRoleSessionsAreStartedByTheOwnerForKnownWork(t *testing.T) {
	bound := map[string]roles.Binding{"s-9": {Session: "s-9", Role: "ops", Version: 1, WorkType: "incident"}, "s-10": {Session: "s-10", Role: "ops", Version: 1, WorkType: "incident"}}
	for name, tc := range map[string]struct {
		caller   tenancy.Identity
		session  string
		workType string
		want     string
	}{
		"role session":                {tenancy.APIKey("k", "1"), "s-9", "incident", "only the owner"},
		"role session, not permitted": {tenancy.APIKey("k", "1"), "s-10", "incident", "no permission written"},
		"bare API key":                {tenancy.APIKey("k", "1"), "", "incident", "names no session"},
		"workflow":                    {tenancy.GitHubOIDC("o/r/w"), "s-9", "incident", "neither"},
		"unknown work":                {tenancy.JWT("me"), "", "gardening", "no work type"},
	} {
		// s-9's role may call role_session_start, so the tool's own owner
		// check is what refuses it; s-10's role may call nothing.
		permitted := &roles.Permission{Role: "ops", Revision: 1, Tools: []string{"role_session_start"}, Grades: map[string]int{"incident": 1}}
		store := &fakeRoles{bindings: bound, permission: permitted}
		if tc.session == "s-10" {
			store.permission = nil
		}
		app, platform := rolesApp(store)
		args := map[string]any{"workType": tc.workType, "name": "n", "workloadType": "codex-task"}
		body := callTool(t, as(tc.caller, tc.session, app), 1, "role_session_start", args)
		if at(t, body, "result", "isError") != true || !strings.Contains(resultText(t, body), tc.want) || len(platform.createCalls) != 0 {
			t.Errorf("%s: %v, created %d", name, at(t, body, "result"), len(platform.createCalls))
		}
	}
}

func TestSessionReadsOnlyItsOwnPinnedRole(t *testing.T) {
	app, _ := rolesApp(&fakeRoles{bindings: map[string]roles.Binding{
		"s-9": {Session: "s-9", Role: "ops", Version: 1, WorkType: "incident"},
	}})
	inside := as(tenancy.APIKey("k", "1"), "s-9", app)
	sc := at(t, callTool(t, inside, 1, "role_get", nil), "result", "structuredContent")
	if at(t, sc, "content") != "첫 지침" || at(t, sc, "version") != float64(1) || at(t, sc, "workType") != "incident" {
		t.Errorf("own role = %v", sc)
	}
	for _, args := range []map[string]any{{"role": "chief"}, {"role": "ops", "version": 2}} {
		body := callTool(t, inside, 2, "role_get", args)
		if at(t, body, "result", "isError") != true || !strings.Contains(resultText(t, body), "can read only that") {
			t.Errorf("%v: %v", args, at(t, body, "result"))
		}
	}
	body := callTool(t, as(tenancy.APIKey("k", "1"), "s-unbound", app), 3, "role_get", map[string]any{})
	if at(t, body, "result", "isError") != true || !strings.Contains(resultText(t, body), "has no role") {
		t.Errorf("unbound session: %v", at(t, body, "result"))
	}
}

func TestOwnerListsRolesAndReadsAnyVersion(t *testing.T) {
	app, _ := rolesApp(&fakeRoles{})
	owner := as(tenancy.JWT("me"), "", app)
	sc := at(t, callTool(t, owner, 1, "role_get", map[string]any{}), "result", "structuredContent")
	if at(t, sc, "roles", 0, "role") != "ops" || at(t, sc, "workTypes", 0, "workType") != "incident" {
		t.Errorf("overview = %v", sc)
	}
	for version, want := range map[any]string{nil: "둘째 지침", 1: "첫 지침"} {
		sc := at(t, callTool(t, owner, 2, "role_get", map[string]any{"role": "ops", "version": version}), "result", "structuredContent")
		if at(t, sc, "content") != want || at(t, sc, "currentVersion") != float64(2) {
			t.Errorf("version %v = %v", version, sc)
		}
	}
}

func TestRoleToolsRejectBadArguments(t *testing.T) {
	app, platform := rolesApp(&fakeRoles{})
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"role_get", map[string]any{"version": 1}, "version needs role"},
		{"role_get", map[string]any{"role": "ops", "version": 0}, "positive integer"},
		{"role_get", map[string]any{"role": 3}, "non-empty string"},
		{"role_session_start", map[string]any{"name": "n", "workloadType": "shell"}, "workType is required"},
		{"role_session_start", map[string]any{"workType": "incident", "name": "n"}, "workloadType is required"},
		{"role_session_start", map[string]any{"workType": "incident", "workloadType": "shell"}, "name is required"},
		{"role_session_start", map[string]any{"workType": "incident", "name": "n", "workloadType": "shell", "prompt": " "}, "prompt must be"},
	} {
		body := callTool(t, app, 1, tc.tool, tc.args)
		message, _ := at(t, body, "error", "message").(string)
		if at(t, body, "error", "code") != float64(-32602) || !strings.Contains(message, tc.want) {
			t.Errorf("%s %v: %v", tc.tool, tc.args, body)
		}
	}
	if len(platform.createCalls) != 0 {
		t.Errorf("a refused call created %v", platform.createCalls)
	}
}

func TestRoleToolsWithoutAStoreAreUnavailable(t *testing.T) {
	platform := &fakeSessionPlatform{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), platform)
	for tool, args := range map[string]map[string]any{"role_get": {}, "role_session_start": startArgs} {
		body := callTool(t, app, 1, tool, args)
		if at(t, body, "result", "isError") != true || !strings.Contains(resultText(t, body), "roles unavailable") {
			t.Errorf("%s: %v", tool, at(t, body, "result"))
		}
	}
	if len(platform.createCalls) != 0 {
		t.Error("a session was created without a role store")
	}
}
