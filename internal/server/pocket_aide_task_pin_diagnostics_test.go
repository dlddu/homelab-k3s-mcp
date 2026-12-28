package server_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/pocketaide"
)

const pinTool = "pocket_aide_task_pin_diagnostics_get"

const lostPins = `{"events":[
  {"install":"00000000000000aa","seq":9,"at":1800000000000,"process":"cccccccc","vm":"bbbbbbbb","kind":"store_write",
   "source":"toggle_task_pin","action":"pin","target":"000000000001","session":"000000000a01",
   "before":["000000000001","000000000002"],"after":["000000000001"],"stored":["000000000001"],"evicted":[],"ok":true,
   "title":"작업 제목","token":"secret"}
],"count":1,"total":9,"next_before":41,
"findings":[{"level":"suspected_loss","kind":"overwrite_dropped_pins","at":1800000000000,"last_at":1800000000000,"count":1,
  "install":"00000000000000aa","seq":9,"session":"000000000a01","tasks":["000000000002"],"vm":"bbbbbbbb","other_vm":"aaaaaaaa","source":"toggle_task_pin"}],
"finding_counts":{"suspected_loss":1,"difference":0,"explained":0},"capacity":5000,"retention_seconds":2592000}`

func TestToolsListAdvertisesPocketAideTaskPinDiagnosticsGet(t *testing.T) {
	tool := findTool(t, toolsList(t, pocketAideApp(nil)), pinTool)

	props := at(t, tool, "inputSchema", "properties").(map[string]any)
	if len(props) != 2 || props["limit"] == nil || props["before"] == nil {
		t.Fatalf("properties = %v, want limit and before only", props)
	}
	if at(t, tool, "inputSchema", "additionalProperties") != false {
		t.Fatal("the schema has to refuse other arguments")
	}
	if at(t, tool, "annotations", "readOnlyHint") != true ||
		at(t, tool, "annotations", "destructiveHint") != false ||
		at(t, tool, "annotations", "idempotentHint") != true {
		t.Fatalf("annotations = %v, want a read-only idempotent tool", at(t, tool, "annotations"))
	}
	description, _ := tool["description"].(string)
	for _, said := range []string{"no other person's history", "restores no pin", "sha256sum | cut -c1-12"} {
		if !strings.Contains(description, said) {
			t.Fatalf("description does not say %q", said)
		}
	}
}

// The history and the findings arrive as PocketAide gave them, the page is the
// only thing sent, and a field outside the vocabulary goes no further.
func TestPocketAideTaskPinDiagnosticsGetReturnsTheHistory(t *testing.T) {
	app, seen := diagnosticsUpstream(t, http.StatusOK, lostPins)

	body := callTool(t, app, 460, pinTool, map[string]any{"limit": 1, "before": 50})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("result = %v", at(t, body, "result"))
	}
	got := at(t, body, "result", "structuredContent").(map[string]any)
	if got["next_before"] != float64(41) || got["total"] != float64(9) || got["retention_seconds"] != float64(2592000) {
		t.Fatalf("page = %v", got)
	}
	event := got["events"].([]any)[0].(map[string]any)
	if event["kind"] != "store_write" || len(event["before"].([]any)) != 2 || len(event["evicted"].([]any)) != 0 {
		t.Fatalf("event = %v", event)
	}
	if _, said := event["shown"]; said {
		t.Fatalf("event = %v, want a list nobody looked at to stay missing", event)
	}
	if event["title"] != nil || event["token"] != nil {
		t.Fatalf("event = %v, want unknown fields dropped", event)
	}
	finding := got["findings"].([]any)[0].(map[string]any)
	if finding["kind"] != "overwrite_dropped_pins" || finding["other_vm"] != "aaaaaaaa" {
		t.Fatalf("finding = %v", finding)
	}

	if len(*seen) != 1 {
		t.Fatalf("upstream calls = %d, want 1", len(*seen))
	}
	req := (*seen)[0]
	if req.Method != http.MethodGet || req.URL.Path != "/api/external/task-pin-diagnostics" || req.URL.RawQuery != "before=50&limit=1" {
		t.Fatalf("upstream got %s %s", req.Method, req.URL)
	}
	if req.Header.Get("authorization") != "Bearer sa-token" {
		t.Fatal("the read has to carry this server's service account token")
	}
}

func TestPocketAideTaskPinDiagnosticsGetRefusesAnyoneElse(t *testing.T) {
	fake := &fakePocketAide{pins: &pocketaide.TaskPinDiagnostics{Events: []pocketaide.TaskPinEvent{}, Findings: []pocketaide.TaskPinFinding{}}}
	app := pocketAideApp(fake)

	for _, args := range []map[string]any{
		{"user": "bob"}, {"user_id": 2}, {"install": "00000000000000aa"}, {"limit": 10, "session": "x"},
		{"limit": 0}, {"limit": 501}, {"limit": "10"}, {"limit": 1.5}, {"before": 0}, {"before": "x"},
	} {
		if body := callTool(t, app, 461, pinTool, args); at(t, body, "error", "code") != float64(-32602) {
			t.Fatalf("args %v: %v, want a refusal", args, body)
		}
	}
	if len(fake.pinPages) != 0 {
		t.Fatalf("a refused call reached PocketAide: %v", fake.pinPages)
	}

	body := callTool(t, app, 462, pinTool, map[string]any{})
	if events, ok := at(t, body, "result", "structuredContent", "events").([]any); !ok || len(events) != 0 {
		t.Fatalf("result = %v, want an empty list", at(t, body, "result"))
	}
	if at(t, body, "result", "structuredContent", "next_before") != nil {
		t.Fatal("the oldest page has nothing before it")
	}
	if !slices.Equal(fake.pinPages, []pocketaide.TaskPinDiagnosticsPage{{}}) {
		t.Fatalf("pages = %v", fake.pinPages)
	}
}

// No refusal may read as "no pin was lost".
func TestPocketAideTaskPinDiagnosticsGetSurfacesRefusals(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   string
	}{
		{http.StatusUnauthorized, `{}`, "registered as a caller"},
		{http.StatusNotFound, `{}`, "task-pin-diagnostics caller route"},
		{http.StatusInternalServerError, `{"error":"could not read"}`, "returned 500"},
		{http.StatusOK, `not json`, "unreadable response"},
		{http.StatusOK, `{}`, "unreadable response"},
	} {
		app, _ := diagnosticsUpstream(t, tc.status, tc.body)
		body := callTool(t, app, 463, pinTool, map[string]any{})
		text, _ := at(t, body, "result", "content").([]any)[0].(map[string]any)["text"].(string)
		if at(t, body, "result", "isError") != true || !strings.Contains(text, tc.want) {
			t.Fatalf("%d %s: %q, want %q", tc.status, tc.body, text, tc.want)
		}
	}

	body := callTool(t, pocketAideApp(pocketaide.NewUnavailable("")), 464, pinTool, map[string]any{})
	text, _ := at(t, body, "result", "content").([]any)[0].(map[string]any)["text"].(string)
	if at(t, body, "result", "isError") != true || !strings.Contains(text, "APPROVAL_GATE_URL") {
		t.Fatalf("unconfigured: %q", text)
	}
}
