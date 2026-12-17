package server_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/pocketaide"
)

const pendingDebugSession = `{
  "id":"9f2c41ab7d0e5513",
  "requester":"Claude Code — 채팅 긴 말풍선 탭 결함 추적",
  "status":"pending",
  "aspects":["app_build","display"],
  "created_at":"2026-12-17T05:00:00Z",
  "expires_at":"2026-12-17T05:15:00Z",
  "observations":[]
}`

const activeDebugSession = `{
  "id":"9f2c41ab7d0e5513",
  "requester":"Claude Code — 채팅 긴 말풍선 탭 결함 추적",
  "status":"active",
  "aspects":["app_build","display"],
  "created_at":"2026-12-17T05:00:00Z",
  "expires_at":"2026-12-17T05:15:00Z",
  "polled_at":"2026-12-17T05:00:21Z",
  "activated_at":"2026-12-17T05:00:21Z",
  "observations":[
    {"at":1800000000000,"aspect":"app_build","item":"app_version","value":"1.0"},
    {"at":1800000000000,"aspect":"app_build","item":"app_build","value":"4210"},
    {"at":1800000000000,"aspect":"display","item":"font_scale","value":"1.30"}
  ],
  "dropped":0
}`

// debugUpstream stands in for PocketAide and records what reached it, so a
// test can say both what the agent got back and what was actually sent.
func debugUpstream(t *testing.T, status int, body string) (http.Handler, *[]sentRequest) {
	t.Helper()
	var seen []sentRequest
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		seen = append(seen, sentRequest{method: r.Method, path: r.URL.Path, auth: r.Header.Get("Authorization"), body: parsed})
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(upstream.Close)
	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte("sa-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	return pocketAideApp(pocketaide.New(upstream.URL, tokenPath, upstream.Client())), &seen
}

type sentRequest struct {
	method, path, auth string
	body               map[string]any
}

// What the create tool is allowed to be asked for. The aspects are an enum
// rather than free text because an agent must not be able to name a field: the
// app may only write items PocketAide itself knows.
func TestToolsListAdvertisesPocketAideDebugSessionCreate(t *testing.T) {
	tool := findTool(t, toolsList(t, pocketAideApp(nil)), "pocket_aide_debug_session_create")

	props := at(t, tool, "inputSchema", "properties").(map[string]any)
	for _, key := range []string{"requester", "aspects", "ttl_seconds"} {
		if _, present := props[key]; !present {
			t.Fatalf("properties = %v, want %q", props, key)
		}
	}
	if len(props) != 3 {
		t.Fatalf("properties = %v, want exactly the three", props)
	}
	if at(t, tool, "inputSchema", "additionalProperties") != false {
		t.Fatal("additionalProperties must be false — there is no field to invent here")
	}
	required, _ := at(t, tool, "inputSchema", "required").([]any)
	if len(required) != 1 || required[0] != "requester" {
		t.Fatalf("required = %v, want only requester", required)
	}
	aspects, _ := props["aspects"].(map[string]any)
	items, _ := aspects["items"].(map[string]any)
	enum, _ := items["enum"].([]any)
	if len(enum) != 6 {
		t.Fatalf("aspects enum = %v, want the six aspects", enum)
	}
	if at(t, tool, "annotations", "readOnlyHint") != false ||
		at(t, tool, "annotations", "destructiveHint") != false {
		t.Fatalf("annotations = %v, want a non-destructive write", at(t, tool, "annotations"))
	}
	// The one thing an agent will get wrong if the description does not say
	// it: creating a session does not turn debugging mode on.
	description, _ := tool["description"].(string)
	if !strings.Contains(description, "does NOT reach the phone") ||
		!strings.Contains(description, "NOT that debugging mode is on") {
		t.Fatalf("description does not say what creating one does not do: %q", description)
	}
}

func TestToolsListAdvertisesPocketAideDebugSessionGet(t *testing.T) {
	tool := findTool(t, toolsList(t, pocketAideApp(nil)), "pocket_aide_debug_session_get")

	props := at(t, tool, "inputSchema", "properties").(map[string]any)
	if len(props) != 1 {
		t.Fatalf("properties = %v, want only the id", props)
	}
	if at(t, tool, "annotations", "readOnlyHint") != true ||
		at(t, tool, "annotations", "idempotentHint") != true {
		t.Fatalf("annotations = %v, want a read-only idempotent tool", at(t, tool, "annotations"))
	}
	description, _ := tool["description"].(string)
	// The four facts an agent has to read together, and the fact that someone
	// else's id is not theirs to probe.
	for _, phrase := range []string{"not found rather than forbidden", "polled_at", "activated_at", "dropped"} {
		if !strings.Contains(description, phrase) {
			t.Fatalf("description does not mention %q: %q", phrase, description)
		}
	}
}

// Opening one: the POST reaches PocketAide's caller route with the projected
// token, carries what was asked for and nothing else, and comes back pending.
func TestPocketAideDebugSessionCreateOpensAPendingSession(t *testing.T) {
	app, seen := debugUpstream(t, http.StatusCreated, pendingDebugSession)

	body := callTool(t, app, 450, "pocket_aide_debug_session_create", map[string]any{
		"requester":   "Claude Code — 채팅 긴 말풍선 탭 결함 추적",
		"aspects":     []any{"app_build", "display"},
		"ttl_seconds": 900,
	})
	if at(t, body, "result", "isError") != false ||
		at(t, body, "result", "structuredContent", "id") != "9f2c41ab7d0e5513" ||
		at(t, body, "result", "structuredContent", "status") != "pending" {
		t.Fatalf("result = %v", at(t, body, "result"))
	}
	// Pending, with the timestamps present and empty — the agent must be able
	// to see that the app has not run yet, not infer it from a missing key.
	if at(t, body, "result", "structuredContent", "polled_at") != nil ||
		at(t, body, "result", "structuredContent", "activated_at") != nil {
		t.Fatalf("a pending session claims the app ran: %v", at(t, body, "result", "structuredContent"))
	}

	if len(*seen) != 1 {
		t.Fatalf("upstream calls = %d", len(*seen))
	}
	got := (*seen)[0]
	if got.method != http.MethodPost || got.path != "/api/external/debug-sessions" || got.auth != "Bearer sa-token" {
		t.Fatalf("request = %+v", got)
	}
	if got.body["requester"] != "Claude Code — 채팅 긴 말풍선 탭 결함 추적" || got.body["ttl_seconds"] != float64(900) {
		t.Fatalf("body = %v", got.body)
	}
}

// Reading one back: the observations arrive with PocketAide's own aspect
// classification, and the two timestamps that say the app really ran.
func TestPocketAideDebugSessionGetReturnsWhatTheAppWrote(t *testing.T) {
	app, seen := debugUpstream(t, http.StatusOK, activeDebugSession)

	body := callTool(t, app, 451, "pocket_aide_debug_session_get", map[string]any{"id": "9f2c41ab7d0e5513"})
	if at(t, body, "result", "isError") != false ||
		at(t, body, "result", "structuredContent", "status") != "active" ||
		at(t, body, "result", "structuredContent", "activated_at") != "2026-12-17T05:00:21Z" {
		t.Fatalf("result = %v", at(t, body, "result"))
	}
	observations, _ := at(t, body, "result", "structuredContent", "observations").([]any)
	if len(observations) != 3 {
		t.Fatalf("observations = %v, want 3", observations)
	}
	byItem := map[string]string{}
	for _, o := range observations {
		m, _ := o.(map[string]any)
		item, _ := m["item"].(string)
		aspect, _ := m["aspect"].(string)
		byItem[item] = aspect
	}
	if byItem["app_version"] != "app_build" || byItem["font_scale"] != "display" {
		t.Fatalf("aspects = %v, want PocketAide's own classification relayed", byItem)
	}

	if len(*seen) != 1 || (*seen)[0].method != http.MethodGet ||
		(*seen)[0].path != "/api/external/debug-sessions/9f2c41ab7d0e5513" {
		t.Fatalf("request = %+v", *seen)
	}
}

// Each refusal arrives as its own sentence. The one that matters most is 404:
// an agent reading "no such session" as "the app collected nothing" would wait
// out a ttl for an answer that was never coming.
func TestPocketAideDebugSessionRefusalsAreDistinguished(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   string
	}{
		{"not found", http.StatusNotFound, "no such debug session"},
		{"expired", http.StatusGone, "expired"},
		{"unauthorised", http.StatusUnauthorized, "401"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := debugUpstream(t, tc.status, `{"error":"nope"}`)
			body := callTool(t, app, 452, "pocket_aide_debug_session_get", map[string]any{"id": "9f2c41ab7d0e5513"})
			if at(t, body, "result", "isError") != true {
				t.Fatalf("result = %v, want an error", at(t, body, "result"))
			}
			text, _ := at(t, body, "result", "content", 0, "text").(string)
			if !strings.Contains(text, tc.want) {
				t.Fatalf("message = %q, want it to mention %q", text, tc.want)
			}
		})
	}
}

// A bad argument never reaches PocketAide. The id in particular is the only
// thing a caller passes, and so the only place one could try to aim the read
// somewhere else.
func TestPocketAideDebugSessionRefusesBadArgumentsLocally(t *testing.T) {
	app, seen := debugUpstream(t, http.StatusOK, activeDebugSession)

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"pocket_aide_debug_session_create", map[string]any{}},
		{"pocket_aide_debug_session_create", map[string]any{"requester": "a", "ttl_seconds": 10}},
		{"pocket_aide_debug_session_get", map[string]any{}},
		{"pocket_aide_debug_session_get", map[string]any{"id": "../approvals/1"}},
		{"pocket_aide_debug_session_get", map[string]any{"id": "9f2c41ab/../x"}},
	} {
		body := callTool(t, app, 453, tc.tool, tc.args)
		if at(t, body, "result", "isError") != true {
			t.Fatalf("%s %v was accepted: %v", tc.tool, tc.args, at(t, body, "result"))
		}
	}
	if len(*seen) != 0 {
		t.Fatalf("a refused call still reached PocketAide: %+v", *seen)
	}
}

// An unconfigured deployment refuses both halves rather than answering with a
// session that does not exist.
func TestPocketAideDebugSessionRefusedWhenUnconfigured(t *testing.T) {
	app := pocketAideApp(pocketaide.NewUnavailable(""))

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"pocket_aide_debug_session_create", map[string]any{"requester": "Claude Code"}},
		{"pocket_aide_debug_session_get", map[string]any{"id": "9f2c41ab7d0e5513"}},
	} {
		body := callTool(t, app, 454, tc.tool, tc.args)
		if at(t, body, "result", "isError") != true {
			t.Fatalf("%s = %v, want a refusal", tc.tool, at(t, body, "result"))
		}
		text, _ := at(t, body, "result", "content", 0, "text").(string)
		if !strings.Contains(text, "not configured") {
			t.Fatalf("%s message = %q", tc.tool, text)
		}
	}
}
