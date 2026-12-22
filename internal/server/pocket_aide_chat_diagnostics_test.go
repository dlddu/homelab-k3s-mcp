package server_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/pocketaide"
)

const tallBubbleTap = `{"events":[
  {"at":1800000000000,"kind":"pointer_down","surface":"list","bubble_height":"gt_2vp","scrolling":false,"streaming":false},
  {"at":1800000000002,"kind":"pointer_down","surface":"bubble","bubble_height":"gt_2vp"},
  {"at":1800000000120,"kind":"pointer_up","surface":"bubble","travel":"le_8dp","duration":"le_200ms"}
],"count":3,"retention_seconds":7200}`

func diagnosticsUpstream(t *testing.T, status int, body string) (http.Handler, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r)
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

// The tool is advertised as a read with no arguments at all — a caller cannot
// ask about anyone but the owner, nor name a session or a log, because there
// is nothing to ask with.
func TestToolsListAdvertisesPocketAideChatDiagnosticsGet(t *testing.T) {
	tool := findTool(t, toolsList(t, pocketAideApp(nil)), "pocket_aide_chat_diagnostics_get")

	props := at(t, tool, "inputSchema", "properties").(map[string]any)
	if len(props) != 0 {
		t.Fatalf("properties = %v, want none", props)
	}
	if at(t, tool, "inputSchema", "additionalProperties") != false {
		t.Fatalf("additionalProperties = %v, want false", at(t, tool, "inputSchema", "additionalProperties"))
	}
	if at(t, tool, "annotations", "readOnlyHint") != true ||
		at(t, tool, "annotations", "destructiveHint") != false ||
		at(t, tool, "annotations", "idempotentHint") != true ||
		at(t, tool, "annotations", "openWorldHint") != true {
		t.Fatalf("annotations = %v, want a read-only idempotent tool", at(t, tool, "annotations"))
	}
	description, _ := tool["description"].(string)
	if !strings.Contains(description, "no other person's or session's events") ||
		!strings.Contains(description, "not a general log reader") {
		t.Fatalf("description does not say what it cannot do: %q", description)
	}
}

// The happy path: the gesture chain arrives in order, and the GET goes to
// PocketAide's caller route carrying the projected service account token and
// nothing else.
func TestPocketAideChatDiagnosticsGetReturnsTheGestureChain(t *testing.T) {
	app, seen := diagnosticsUpstream(t, http.StatusOK, tallBubbleTap)

	body := callTool(t, app, 440, "pocket_aide_chat_diagnostics_get", map[string]any{})
	if at(t, body, "result", "isError") != false ||
		at(t, body, "result", "structuredContent", "count") != float64(3) ||
		at(t, body, "result", "structuredContent", "retention_seconds") != float64(7200) {
		t.Fatalf("result = %v", at(t, body, "result"))
	}
	events, _ := at(t, body, "result", "structuredContent", "events").([]any)
	if len(events) != 3 {
		t.Fatalf("events = %v, want 3", events)
	}
	first, _ := events[0].(map[string]any)
	if first["surface"] != "list" || first["bubble_height"] != "gt_2vp" || first["scrolling"] != false {
		t.Fatalf("first event = %v", first)
	}
	// The touch reached the bubble but never the text — the chain that tells
	// this fault apart has to survive to the caller.
	second, _ := events[1].(map[string]any)
	third, _ := events[2].(map[string]any)
	if second["surface"] != "bubble" || third["kind"] != "pointer_up" || third["travel"] != "le_8dp" {
		t.Fatalf("chain = %v, %v", second, third)
	}
	for _, e := range events {
		if m, _ := e.(map[string]any); m["surface"] == "text" {
			t.Fatalf("a text event appeared where the fixture has none: %v", m)
		}
	}

	if len(*seen) != 1 {
		t.Fatalf("upstream calls = %d, want 1", len(*seen))
	}
	req := (*seen)[0]
	if req.Method != http.MethodGet || req.URL.Path != "/api/external/chat-diagnostics" {
		t.Fatalf("upstream got %s %s, want GET /api/external/chat-diagnostics", req.Method, req.URL.Path)
	}
	if req.URL.RawQuery != "" {
		t.Fatalf("query = %q, want none — no user or session is selectable", req.URL.RawQuery)
	}
	if req.Header.Get("authorization") != "Bearer sa-token" {
		t.Fatalf("authorization = %q, want the service account token", req.Header.Get("authorization"))
	}
}

// Arguments are refused rather than ignored. This is the whole of the
// isolation at this layer: there is no user, session or path to pass, so one
// owner's buffer is the only thing reachable.
func TestPocketAideChatDiagnosticsGetTakesNoArguments(t *testing.T) {
	fake := &fakePocketAide{diagnostics: &pocketaide.ChatDiagnostics{Count: 0, RetentionSeconds: 7200}}
	app := pocketAideApp(fake)

	for _, args := range []map[string]any{
		{"user": "bob"},
		{"userId": 2},
		{"session": "other-session"},
		{"path": "/var/log/pocket-aide.log"},
		{"limit": 500},
	} {
		body := callTool(t, app, 441, "pocket_aide_chat_diagnostics_get", args)
		if message, _ := at(t, body, "error", "message").(string); !strings.Contains(message, "takes no arguments") {
			t.Fatalf("args %v: error = %v, want a refusal", args, body["error"])
		}
	}
	if fake.diagCalls != 0 {
		t.Fatalf("diagnostics calls = %d, want none — a refused call must not reach PocketAide", fake.diagCalls)
	}

	body := callTool(t, app, 442, "pocket_aide_chat_diagnostics_get", map[string]any{})
	if at(t, body, "result", "isError") != false || fake.diagCalls != 1 {
		t.Fatalf("empty arguments: result = %v, calls = %d", at(t, body, "result"), fake.diagCalls)
	}
}

// An empty buffer reads as empty, not as a failure and not as a missing field.
func TestPocketAideChatDiagnosticsGetReportsAnEmptyBuffer(t *testing.T) {
	app, _ := diagnosticsUpstream(t, http.StatusOK, `{"events":[],"count":0,"retention_seconds":7200}`)

	body := callTool(t, app, 443, "pocket_aide_chat_diagnostics_get", map[string]any{})
	events, ok := at(t, body, "result", "structuredContent", "events").([]any)
	if at(t, body, "result", "isError") != false || !ok || len(events) != 0 {
		t.Fatalf("result = %v, want an empty event list", at(t, body, "result"))
	}
	if at(t, body, "result", "structuredContent", "count") != float64(0) {
		t.Fatalf("count = %v, want 0", at(t, body, "result", "structuredContent", "count"))
	}
}

// Fields outside PocketAide's vocabulary do not reach the caller even if
// something upstream started sending them, so message text, an address or a
// clipboard cannot ride along.
func TestPocketAideChatDiagnosticsGetRelaysOnlyTheKnownFields(t *testing.T) {
	app, _ := diagnosticsUpstream(t, http.StatusOK, `{"events":[
      {"at":1,"kind":"pointer_down","surface":"text","content":"답의 본문 전체","url":"https://github.com/dlddu/pocket-aide","clipboard":"secret","token":"ghs_x"}
    ],"count":1,"retention_seconds":7200}`)

	body := callTool(t, app, 444, "pocket_aide_chat_diagnostics_get", map[string]any{})
	events, _ := at(t, body, "result", "structuredContent", "events").([]any)
	if len(events) != 1 {
		t.Fatalf("events = %v", events)
	}
	event, _ := events[0].(map[string]any)
	for _, key := range []string{"content", "url", "clipboard", "token"} {
		if _, carried := event[key]; carried {
			t.Fatalf("%q reached the caller: %v", key, event)
		}
	}
	if event["kind"] != "pointer_down" || event["surface"] != "text" || len(event) != 3 {
		t.Fatalf("event = %v, want only at, kind and surface", event)
	}
}

// The zone of the press and PocketAide's report of its own buffer reach the
// caller: a press the floating list-end button took where the copy chip is,
// and a window whose beginning the cap pushed out, are both things a reader
// has to be told rather than infer from a chain that looks complete.
func TestPocketAideChatDiagnosticsGetCarriesTheZoneAndTheBufferReport(t *testing.T) {
	app, _ := diagnosticsUpstream(t, http.StatusOK, `{"events":[
      {"at":1800000000000,"kind":"pointer_down","surface":"list","zone":"below_8dp","bubble_height":"gt_2vp"},
      {"at":1800000000002,"kind":"pointer_down","surface":"list_end_button","zone":"chip"},
      {"at":1800000000004,"kind":"pointer_down","surface":"link","zone":"text","target":"9f2c41ab"}
    ],"count":3,"dropped":37,"capacity":1000,"retention_seconds":7200}`)

	body := callTool(t, app, 450, "pocket_aide_chat_diagnostics_get", map[string]any{})
	if at(t, body, "result", "structuredContent", "dropped") != float64(37) ||
		at(t, body, "result", "structuredContent", "capacity") != float64(1000) {
		t.Fatalf("buffer report = %v, want dropped 37 of a 1000 cap", at(t, body, "result", "structuredContent"))
	}
	events, _ := at(t, body, "result", "structuredContent", "events").([]any)
	if len(events) != 3 {
		t.Fatalf("events = %v, want 3", events)
	}
	for i, want := range []struct{ surface, zone string }{
		{"list", "below_8dp"},
		{"list_end_button", "chip"},
		{"link", "text"},
	} {
		event, _ := events[i].(map[string]any)
		if event["surface"] != want.surface || event["zone"] != want.zone {
			t.Fatalf("event %d = %v, want %s/%s", i, event, want.surface, want.zone)
		}
	}

	// The vocabulary is listed where a caller reads it, so a zone bucket is not
	// mistaken for a coordinate and a saturated window is not read as complete.
	tool := findTool(t, toolsList(t, pocketAideApp(nil)), "pocket_aide_chat_diagnostics_get")
	description, _ := tool["description"].(string)
	for _, word := range []string{"below_8dp", "list_end_button", "never a coordinate", "dropped above 0"} {
		if !strings.Contains(description, word) {
			t.Fatalf("description does not mention %q: %q", word, description)
		}
	}
}

// PocketAide's refusals arrive distinguished: an unregistered caller (401), a
// PocketAide too old to have the route (404), any other API error, and a
// server without PocketAide configured each say so rather than coming back as
// an empty buffer — "unknown" must not be answered as "nothing happened".
func TestPocketAideChatDiagnosticsGetSurfacesRefusals(t *testing.T) {
	unauthorized, _ := diagnosticsUpstream(t, http.StatusUnauthorized, ``)
	body := callTool(t, unauthorized, 445, "pocket_aide_chat_diagnostics_get", map[string]any{})
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if at(t, body, "result", "isError") != true || !strings.Contains(text, "registered as a caller") {
		t.Fatalf("401: result = %v", at(t, body, "result"))
	}

	missing, _ := diagnosticsUpstream(t, http.StatusNotFound, ``)
	body = callTool(t, missing, 446, "pocket_aide_chat_diagnostics_get", map[string]any{})
	text, _ = at(t, body, "result", "content", 0, "text").(string)
	if at(t, body, "result", "isError") != true || !strings.Contains(text, "chat-diagnostics caller route") {
		t.Fatalf("404: result = %v, want the deploy-a-newer-PocketAide hint", at(t, body, "result"))
	}

	broken, _ := diagnosticsUpstream(t, http.StatusInternalServerError, ``)
	body = callTool(t, broken, 447, "pocket_aide_chat_diagnostics_get", map[string]any{})
	text, _ = at(t, body, "result", "content", 0, "text").(string)
	if at(t, body, "result", "isError") != true || !strings.Contains(text, "returned 500") {
		t.Fatalf("500: result = %v", at(t, body, "result"))
	}

	garbled, _ := diagnosticsUpstream(t, http.StatusOK, `not json`)
	body = callTool(t, garbled, 448, "pocket_aide_chat_diagnostics_get", map[string]any{})
	text, _ = at(t, body, "result", "content", 0, "text").(string)
	if at(t, body, "result", "isError") != true || !strings.Contains(text, "unreadable response") {
		t.Fatalf("garbled body: result = %v", at(t, body, "result"))
	}

	body = callTool(t, pocketAideApp(nil), 449, "pocket_aide_chat_diagnostics_get", map[string]any{})
	text, _ = at(t, body, "result", "content", 0, "text").(string)
	if at(t, body, "result", "isError") != true ||
		!strings.Contains(text, "pocket-aide unavailable") || !strings.Contains(text, "APPROVAL_GATE_URL") {
		t.Fatalf("unconfigured: result = %v", at(t, body, "result"))
	}
}
