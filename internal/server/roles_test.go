package server_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/agentoffice"
	"github.com/dlddu/homelab-k3s-mcp/internal/mcp"
	"github.com/dlddu/homelab-k3s-mcp/internal/server"
	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

// fakeOffice answers what a test sets and records what it was asked.
type fakeOffice struct {
	access func(session string, tools []agentoffice.Tool) (agentoffice.Access, error)
	answer map[string]any
	err    error
	// started, when set, holds Start until it is closed.
	started chan struct{}

	asked   [][]agentoffice.Tool
	reads   []agentoffice.ReadRequest
	starts  []agentoffice.StartRequest
	changes []agentoffice.ChangeRequest
	tasks   []agentoffice.TaskRequest
	queries []agentoffice.TaskQuery
}

func (f *fakeOffice) GiveTask(_ context.Context, req agentoffice.TaskRequest) (map[string]any, error) {
	f.tasks = append(f.tasks, req)
	return f.answer, f.err
}

func (f *fakeOffice) Tasks(_ context.Context, req agentoffice.TaskQuery) (map[string]any, error) {
	f.queries = append(f.queries, req)
	return f.answer, f.err
}

func (f *fakeOffice) Access(_ context.Context, session string, tools []agentoffice.Tool) (agentoffice.Access, error) {
	f.asked = append(f.asked, tools)
	if f.access == nil {
		return agentoffice.Access{}, nil
	}
	return f.access(session, tools)
}

func (f *fakeOffice) Read(_ context.Context, req agentoffice.ReadRequest) (map[string]any, error) {
	f.reads = append(f.reads, req)
	return f.answer, f.err
}

func (f *fakeOffice) Start(_ context.Context, req agentoffice.StartRequest) (map[string]any, error) {
	if f.started != nil {
		<-f.started
	}
	f.starts = append(f.starts, req)
	return f.answer, f.err
}

func (f *fakeOffice) Change(_ context.Context, req agentoffice.ChangeRequest) (map[string]any, error) {
	f.changes = append(f.changes, req)
	return f.answer, f.err
}

// rolesApp is a server whose session platform knows s-role as a role session,
// s-plain as one without a role, s-foreign as another tenant's, and cannot say
// anything of s-unknown.
func rolesApp(t *testing.T, office *fakeOffice, opts ...mcp.Option) (http.Handler, *fakeSessionPlatform) {
	t.Helper()
	notFound := foreignSessionError(t)
	platform := &fakeSessionPlatform{}
	platform.getResponse = func(id string) (*sessionplatform.Session, error) {
		switch id {
		case "s-foreign":
			return nil, notFound
		case "s-unknown":
			return nil, errors.New("control plane is down")
		}
		return &sessionplatform.Session{ID: id, State: "active", Role: id == "s-role"}, nil
	}
	return server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), platform,
		append([]mcp.Option{mcp.WithAgentOffice(office)}, opts...)...), platform
}

// foreignSessionError is what the live client returns for a session the
// control plane answers 404 for.
func foreignSessionError(t *testing.T) error {
	t.Helper()
	control := httptest.NewServer(http.NotFoundHandler())
	defer control.Close()
	t.Setenv("SESSION_PLATFORM_ENDPOINT", control.URL)
	client, err := sessionplatform.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.GetSession(context.Background(), "s-foreign")
	if err == nil {
		t.Fatal("no error for an unknown session")
	}
	return err
}

func as(identity tenancy.Identity, session string, app http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if session != "" {
			r.Header.Set(mcp.SessionIDHeader, session)
		}
		app.ServeHTTP(w, r.WithContext(tenancy.WithIdentity(r.Context(), identity)))
	})
}

func inSession(session string, app http.Handler) http.Handler {
	return as(tenancy.APIKey("k", "1"), session, app)
}

func resultText(t *testing.T, body map[string]any) string {
	t.Helper()
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	return text
}

func listedTools(t *testing.T, h http.Handler) []string {
	t.Helper()
	body := rpc(t, h, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	items, _ := at(t, body, "result", "tools").([]any)
	var names []string
	for _, item := range items {
		names = append(names, item.(map[string]any)["name"].(string))
	}
	slices.Sort(names)
	return names
}

func refusal(t *testing.T, h http.Handler, tool string, args map[string]any) string {
	t.Helper()
	body := callTool(t, h, 7, tool, args)
	if text := resultText(t, body); strings.HasPrefix(text, "refused:") {
		return text
	}
	return ""
}

var startArgs = map[string]any{"workType": "incident", "name": "조사", "workloadType": "codex-task", "prompt": "시작", "memoryMultiplier": 4}

func TestRoleToolsPassTheCallOnAndTheAnswerBack(t *testing.T) {
	office := &fakeOffice{answer: map[string]any{"role": "ops", "version": 2}}
	app, _ := rolesApp(t, office)
	owner := as(tenancy.JWT("me"), "", app)

	sc := at(t, callTool(t, owner, 1, "role_get", map[string]any{"role": "ops", "version": 2}), "result", "structuredContent")
	if at(t, sc, "role") != "ops" || at(t, sc, "version") != float64(2) {
		t.Errorf("role_get = %v", sc)
	}
	read := office.reads[0]
	if read.Role != "ops" || read.Version != 2 || !read.Caller.Owner || read.Caller.Session != "" || len(read.Tools) < 30 {
		t.Errorf("read request = %+v", read)
	}

	callTool(t, inSession("s-role", app), 2, "role_get", nil)
	if caller := office.reads[1].Caller; caller.Owner || caller.Session != "s-role" {
		t.Errorf("caller = %+v", caller)
	}

	callTool(t, owner, 3, "role_change_request", map[string]any{
		"role": "ops", "kind": "permission", "tools": []string{"ping"}, "grades": map[string]int{"incident": 1}, "rationale": "이유",
	})
	change := office.changes[0]
	if change.Role != "ops" || change.Kind != "permission" || !slices.Equal(change.Tools, []string{"ping"}) || change.Grades["incident"] != 1 || change.Rationale != "이유" {
		t.Errorf("change request = %+v", change)
	}

	callTool(t, inSession("s-plain", app), 5, "role_task_create", map[string]any{
		"workType": "incident", "goal": "목표", "criteria": []string{"하나", "둘"}, "skipVerification": true, "memoryMultiplier": 4,
	})
	if task := office.tasks[0]; task.WorkType != "incident" || task.Goal != "목표" || len(task.Criteria) != 2 || !task.SkipVerification ||
		task.MemoryMultiplier != 4 || task.Caller.Session != "s-plain" {
		t.Errorf("task request = %+v", task)
	}
	callTool(t, owner, 6, "role_task_get", map[string]any{"id": 3})
	callTool(t, owner, 6, "role_task_get", nil)
	if len(office.queries) != 2 || office.queries[0].ID != 3 || office.queries[1].ID != 0 || !office.queries[1].Caller.Owner {
		t.Errorf("task queries = %+v", office.queries)
	}

	office.err = agentoffice.Refused("no version 9 of role \"ops\"")
	for tool, args := range map[string]map[string]any{
		"role_get": {"role": "ops", "version": 9}, "role_session_start": startArgs,
		"role_change_request": {"role": "ops", "kind": "version", "rationale": "x"},
		"role_task_create":    {"workType": "x", "goal": "g", "criteria": []string{"c"}}, "role_task_get": {"id": 9},
	} {
		body := callTool(t, owner, 4, tool, args)
		if at(t, body, "result", "isError") != true || resultText(t, body) != office.err.Error() {
			t.Errorf("%s: %v", tool, at(t, body, "result"))
		}
	}
}

func TestRoleSessionStartShowsTheSessionAsSessionListDoes(t *testing.T) {
	office := &fakeOffice{answer: map[string]any{
		"session": map[string]any{"id": "s-1", "name": "조사", "workloadType": "codex-task", "state": "active", "role": true, "secret": "x"},
		"role":    "ops", "version": 2, "workType": "incident", "prompt": map[string]any{"sent": true, "ticket": "t-1"},
	}}
	app, platform := rolesApp(t, office)
	sc := at(t, callTool(t, as(tenancy.JWT("me"), "", app), 1, "role_session_start", startArgs), "result", "structuredContent")
	session := at(t, sc, "session").(map[string]any)
	if session["id"] != "s-1" || session["role"] != true || session["secret"] != nil ||
		at(t, sc, "role") != "ops" || at(t, sc, "version") != float64(2) || at(t, sc, "prompt", "ticket") != "t-1" {
		t.Errorf("structuredContent = %v", sc)
	}
	start := office.starts[0]
	if start.WorkType != "incident" || start.Name != "조사" || start.WorkloadType != "codex-task" || start.Prompt != "시작" ||
		start.MemoryMultiplier != 4 || start.Caller.Identity != "jwt:me" {
		t.Errorf("start request = %+v", start)
	}
	if len(platform.createCalls) != 0 {
		t.Error("this server created a session itself")
	}
}

func TestSlowRoleSessionIsPendingAndReportedLater(t *testing.T) {
	office := &fakeOffice{started: make(chan struct{}), answer: map[string]any{
		"session": map[string]any{"id": "s-1"}, "role": "ops", "prompt": map[string]any{"sent": true},
	}}
	app, _ := rolesApp(t, office, mcp.WithSessionCreateWait(10*time.Millisecond))
	owner := as(tenancy.JWT("me"), "", app)
	sc := at(t, callTool(t, owner, 1, "role_session_start", startArgs), "result", "structuredContent")
	if at(t, sc, "pending") != true || at(t, sc, "workType") != "incident" || !strings.Contains(at(t, sc, "message").(string), "role_session_start again") {
		t.Fatalf("structuredContent = %v", sc)
	}
	close(office.started)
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

func TestRoleCallerIsBelievedOnlyWhereItCannotBeForged(t *testing.T) {
	for name, tc := range map[string]struct {
		identity tenancy.Identity
		session  string
		owner    bool
		want     string
		refused  string
	}{
		"signed in":                       {identity: tenancy.JWT("me"), owner: true},
		"signed in, with a session name":  {identity: tenancy.JWT("me"), session: "s-role", owner: true},
		"sidecar":                         {identity: tenancy.APIKey("k", "1"), session: "s-role", want: "s-role"},
		"API key outside a session":       {identity: tenancy.APIKey("k", "1"), refused: "names no session"},
		"workflow":                        {identity: tenancy.GitHubOIDC("o/r/w"), refused: "neither"},
		"workflow naming a session":       {identity: tenancy.GitHubOIDC("o/r/w"), session: "s-role", refused: "neither"},
		"no authentication":               {identity: tenancy.Anonymous, owner: true},
		"no authentication, in a session": {identity: tenancy.Anonymous, session: "s-role", want: "s-role"},
	} {
		office := &fakeOffice{answer: map[string]any{}}
		app, _ := rolesApp(t, office)
		body := callTool(t, as(tc.identity, tc.session, app), 1, "role_get", nil)
		if tc.refused != "" {
			if len(office.reads) != 0 || !strings.Contains(resultText(t, body), tc.refused) {
				t.Errorf("%s: %v", name, at(t, body, "result"))
			}
			continue
		}
		if len(office.reads) != 1 || office.reads[0].Caller.Owner != tc.owner || office.reads[0].Caller.Session != tc.want {
			t.Errorf("%s: %+v", name, office.reads)
		}
	}
}

func TestRoleToolsRejectBadArguments(t *testing.T) {
	office := &fakeOffice{}
	app, _ := rolesApp(t, office)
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
		{"role_change_request", map[string]any{"role": "ops", "surprise": 1}, "surprise"},
		{"role_task_create", map[string]any{"workType": "x", "criteria": "하나"}, "criteria"},
		{"role_task_get", map[string]any{"id": 0}, "positive integer"},
	} {
		body := callTool(t, app, 1, tc.tool, tc.args)
		message, _ := at(t, body, "error", "message").(string)
		if at(t, body, "error", "code") != float64(-32602) || !strings.Contains(message, tc.want) {
			t.Errorf("%s %v: %v", tc.tool, tc.args, body)
		}
	}
	if len(office.reads)+len(office.starts)+len(office.changes)+len(office.tasks)+len(office.queries) != 0 {
		t.Error("a refused call reached agent-office")
	}
}

func TestRoleToolsWithoutAgentOfficeAreUnavailable(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), &fakeSessionPlatform{})
	for tool, args := range map[string]map[string]any{
		"role_get": {}, "role_session_start": startArgs, "role_change_request": {"role": "ops", "kind": "version", "rationale": "x"},
		"role_task_create": {"workType": "x", "goal": "g", "criteria": []string{"c"}}, "role_task_get": {},
	} {
		body := callTool(t, app, 1, tool, args)
		if at(t, body, "result", "isError") != true || !strings.Contains(resultText(t, body), "roles unavailable") {
			t.Errorf("%s: %v", tool, at(t, body, "result"))
		}
	}
}

// opens answers for a role session that may call only these tools.
func opens(tools ...string) func(string, []agentoffice.Tool) (agentoffice.Access, error) {
	return func(_ string, asked []agentoffice.Tool) (agentoffice.Access, error) {
		out := agentoffice.Access{Role: "ops"}
		for _, tool := range asked {
			d := agentoffice.Decision{Tool: tool.Name, Allowed: slices.Contains(tools, tool.Name)}
			if !d.Allowed {
				d.Reason = "refused: role \"ops\" may not call " + tool.Name
			}
			out.Decisions = append(out.Decisions, d)
		}
		return out, nil
	}
}

func TestRoleSessionIsHeldToAgentOfficesAnswer(t *testing.T) {
	office := &fakeOffice{access: opens("session_list")}
	app, _ := rolesApp(t, office)
	inside := inSession("s-role", app)
	if got := listedTools(t, inside); !slices.Equal(got, []string{"role_get", "session_list"}) {
		t.Errorf("lists %v", got)
	}
	if text := refusal(t, inside, "session_list", nil); text != "" {
		t.Errorf("session_list: %q", text)
	}
	if text := refusal(t, inside, "session_delete", map[string]any{"id": "s-1"}); !strings.Contains(text, "may not call session_delete") {
		t.Errorf("session_delete: %q", text)
	}
	if last := office.asked[len(office.asked)-1]; len(last) != 1 || last[0].Name != "session_delete" || last[0].ReadOnly {
		t.Errorf("asked about %v", last)
	}

	// The next answer counts at once.
	office.access = opens("session_list", "session_delete")
	if text := refusal(t, inside, "session_delete", map[string]any{"id": "s-1"}); text != "" {
		t.Errorf("session_delete once opened: %q", text)
	}
	// An answer that leaves the tool out opens nothing.
	office.access = func(string, []agentoffice.Tool) (agentoffice.Access, error) {
		return agentoffice.Access{Role: "ops"}, nil
	}
	if text := refusal(t, inside, "session_list", nil); text == "" {
		t.Error("an undecided tool was called")
	}
}

func TestWithoutAnAnswerOnlyRoleSessionsStop(t *testing.T) {
	down := func(string, []agentoffice.Tool) (agentoffice.Access, error) {
		return agentoffice.Access{}, errors.New("agent-office did not answer")
	}
	none := func(string, []agentoffice.Tool) (agentoffice.Access, error) { return agentoffice.Access{}, nil }
	for _, tc := range []struct {
		session string
		access  func(string, []agentoffice.Tool) (agentoffice.Access, error)
		refused bool
		asks    int
	}{
		{"s-role", down, true, 2},
		{"s-role", none, true, 2},
		{"s-unknown", down, true, 2},
		{"s-unknown", none, false, 1},
		{"s-plain", down, false, 0},
		{"s-foreign", down, false, 2},
		{"s-foreign", none, false, 1},
		{"s-foreign", opens(), true, 2},
	} {
		office := &fakeOffice{access: tc.access}
		app, _ := rolesApp(t, office)
		inside := inSession(tc.session, app)
		for range 2 {
			if text := refusal(t, inside, "session_list", nil); (text != "") != tc.refused {
				t.Errorf("%s: %q", tc.session, text)
			}
		}
		if len(office.asked) != tc.asks {
			t.Errorf("%s: agent-office was asked %d times, want %d", tc.session, len(office.asked), tc.asks)
		}
		want := 30
		if got := len(listedTools(t, inside)); tc.refused && got != 1 || !tc.refused && got < want {
			t.Errorf("%s lists %d tools", tc.session, got)
		}
	}
	office := &fakeOffice{access: down}
	app, _ := rolesApp(t, office)
	if got := len(listedTools(t, as(tenancy.JWT("me"), "", app))); got < 30 || len(office.asked) != 0 {
		t.Errorf("the owner lists %d tools, agent-office asked %d times", got, len(office.asked))
	}
}
