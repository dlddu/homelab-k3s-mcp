package pocketaide_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/pocketaide"
)

const twoGestures = `{"events":[
  {"at":1800000000000,"kind":"pointer_down","surface":"list","bubble_height":"gt_2vp","scrolling":false,"streaming":false},
  {"at":1800000000002,"kind":"pointer_down","surface":"bubble","bubble_height":"gt_2vp"},
  {"at":1800000000120,"kind":"pointer_up","surface":"bubble","travel":"le_8dp","duration":"le_200ms"},
  {"at":1800000009000,"kind":"link_handler","surface":"link","target":"9f2c41ab","ok":true},
  {"at":1800000009010,"kind":"system_open","surface":"link","target":"9f2c41ab","ok":false,"reason":"activity_not_found"}
],"count":5,"retention_seconds":7200}`

// The read goes to PocketAide's caller route with the projected token and
// carries nothing else — the subject is the registration, not a parameter, so
// there is no user, session or log name to send.
func TestChatDiagnosticsGetsWithTheServiceAccountToken(t *testing.T) {
	fake := &fakePocketAide{status: http.StatusOK, reply: twoGestures}
	client, _ := newClient(t, fake)

	res, err := client.ChatDiagnostics(context.Background())
	if err != nil {
		t.Fatalf("chat diagnostics: %v", err)
	}
	if res.Count != 5 || res.RetentionSeconds != 7200 || len(res.Events) != 5 {
		t.Fatalf("result = %+v", *res)
	}

	calls := fake.all()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	got := calls[0]
	if got.path != "/api/external/chat-diagnostics" || got.auth != "Bearer sa-token-1" {
		t.Fatalf("request = %+v", got)
	}
	if len(got.body) != 0 {
		t.Fatalf("body = %v, want none", got.body)
	}
}

// The chain that tells the reported fault apart survives the hop: the layer
// each pointer_down landed on, the bubble's height against the viewport, and
// the travel that says whether a tap was cancelled.
func TestChatDiagnosticsKeepsTheGestureChainReadable(t *testing.T) {
	fake := &fakePocketAide{status: http.StatusOK, reply: twoGestures}
	client, _ := newClient(t, fake)

	res, err := client.ChatDiagnostics(context.Background())
	if err != nil {
		t.Fatalf("chat diagnostics: %v", err)
	}
	surfaces := make([]string, 0, len(res.Events))
	for _, e := range res.Events {
		surfaces = append(surfaces, e.Surface)
	}
	// list and bubble saw the pointer; text never did — which is the whole
	// point of keeping the order and the surfaces.
	if strings.Join(surfaces, ",") != "list,bubble,bubble,link,link" {
		t.Fatalf("surfaces = %v", surfaces)
	}
	if res.Events[0].BubbleHeight != "gt_2vp" || res.Events[0].Scrolling == nil || *res.Events[0].Scrolling {
		t.Fatalf("first event = %+v, want a tall bubble at rest", res.Events[0])
	}
	if res.Events[2].Travel != "le_8dp" || res.Events[2].Kind != "pointer_up" {
		t.Fatalf("third event = %+v, want a clean up with little travel", res.Events[2])
	}
	last := res.Events[4]
	if last.Kind != "system_open" || last.Ok == nil || *last.Ok || last.Reason != "activity_not_found" || last.Target != "9f2c41ab" {
		t.Fatalf("last event = %+v, want a failed system open with its digest", last)
	}
}

// Where the press landed against the bubble, and PocketAide's report of its
// own buffer, make the hop too. A saturated window that said nothing is how
// the first trial became unreadable, so dropped and capacity are relayed as
// PocketAide gave them.
func TestChatDiagnosticsKeepsTheZoneAndTheBufferReport(t *testing.T) {
	fake := &fakePocketAide{status: http.StatusOK, reply: `{"events":[
      {"at":1,"kind":"pointer_down","surface":"list","zone":"below_8dp","bubble_height":"gt_2vp"},
      {"at":2,"kind":"pointer_down","surface":"list_end_button","zone":"chip"},
      {"at":3,"kind":"pointer_down","surface":"my_bubble","zone":"text"},
      {"at":4,"kind":"pointer_down","surface":"link","zone":"text","target":"9f2c41ab"}
    ],"count":4,"dropped":37,"capacity":1000,"retention_seconds":7200}`}
	client, _ := newClient(t, fake)

	res, err := client.ChatDiagnostics(context.Background())
	if err != nil {
		t.Fatalf("chat diagnostics: %v", err)
	}
	if res.Dropped != 37 || res.Capacity != 1000 {
		t.Fatalf("buffer report = dropped %d / capacity %d, want 37 / 1000", res.Dropped, res.Capacity)
	}
	for i, want := range []struct{ surface, zone string }{
		{"list", "below_8dp"},
		{"list_end_button", "chip"},
		{"my_bubble", "text"},
		{"link", "text"},
	} {
		if res.Events[i].Surface != want.surface || res.Events[i].Zone != want.zone {
			t.Fatalf("event %d = %s/%s, want %s/%s", i, res.Events[i].Surface, res.Events[i].Zone, want.surface, want.zone)
		}
	}
}

// A field PocketAide might grow later is dropped rather than relayed unread,
// so message text or an address cannot ride along even if something upstream
// started sending it.
func TestChatDiagnosticsDropsFieldsItDoesNotKnow(t *testing.T) {
	fake := &fakePocketAide{status: http.StatusOK, reply: `{"events":[
      {"at":1,"kind":"pointer_down","surface":"text","content":"답의 본문 전체","url":"https://github.com/dlddu/pocket-aide","clipboard":"secret"}
    ],"count":1,"retention_seconds":7200}`}
	client, _ := newClient(t, fake)

	res, err := client.ChatDiagnostics(context.Background())
	if err != nil {
		t.Fatalf("chat diagnostics: %v", err)
	}
	if len(res.Events) != 1 {
		t.Fatalf("events = %+v", res.Events)
	}
	e := res.Events[0]
	if e.Kind != "pointer_down" || e.Surface != "text" {
		t.Fatalf("event = %+v", e)
	}
	// Nothing on the struct can hold those three, so they are gone by here.
	if e.Target != "" || e.Reason != "" || e.BubbleHeight != "" {
		t.Fatalf("event = %+v, want no carried strings", e)
	}
}

// The kubelet replaces the projected token in place, so it is read per call.
func TestChatDiagnosticsReadsTheTokenOnEveryCall(t *testing.T) {
	fake := &fakePocketAide{status: http.StatusOK, reply: `{"events":[],"count":0,"retention_seconds":7200}`}
	client, path := newClient(t, fake)

	if _, err := client.ChatDiagnostics(context.Background()); err != nil {
		t.Fatalf("first call: %v", err)
	}
	if err := os.WriteFile(path, []byte("sa-token-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ChatDiagnostics(context.Background()); err != nil {
		t.Fatalf("second call: %v", err)
	}

	calls := fake.all()
	if len(calls) != 2 || calls[0].auth != "Bearer sa-token-1" || calls[1].auth != "Bearer sa-token-2" {
		t.Fatalf("authorizations = %q, %q", calls[0].auth, calls[1].auth)
	}
}

// An empty buffer is an empty list, not a missing one: "nothing recorded yet"
// has to be readable as that and not as a failure.
func TestChatDiagnosticsReportsAnEmptyBufferAsEmpty(t *testing.T) {
	fake := &fakePocketAide{status: http.StatusOK, reply: `{"count":0,"retention_seconds":7200}`}
	client, _ := newClient(t, fake)

	res, err := client.ChatDiagnostics(context.Background())
	if err != nil {
		t.Fatalf("chat diagnostics: %v", err)
	}
	if res.Events == nil || len(res.Events) != 0 || res.Count != 0 {
		t.Fatalf("result = %+v, want an empty event list", *res)
	}
}

// Each refusal is its own sentence, and none of them is reported as an empty
// buffer — an error must not read as "the screen noticed nothing".
func TestChatDiagnosticsExplainsEachRefusal(t *testing.T) {
	for _, c := range []struct {
		status int
		want   string
	}{
		{http.StatusUnauthorized, "registered as a caller"},
		{http.StatusNotFound, "chat-diagnostics caller route"},
		{http.StatusForbidden, "returned 403"},
		{http.StatusInternalServerError, "returned 500"},
	} {
		fake := &fakePocketAide{status: c.status}
		client, _ := newClient(t, fake)

		res, err := client.ChatDiagnostics(context.Background())
		if err == nil {
			t.Fatalf("status %d: got %+v, want an error", c.status, res)
		}
		if res != nil {
			t.Fatalf("status %d: result = %+v, want none", c.status, res)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Fatalf("status %d: error = %q, want it to mention %q", c.status, err, c.want)
		}
		var pErr *pocketaide.Error
		if errors.As(err, &pErr) && pErr.Unavailable() {
			t.Fatalf("status %d: refusal reported as unconfigured", c.status)
		}
	}

	// An OK with an unreadable body is an error too, not an empty buffer.
	fake := &fakePocketAide{status: http.StatusOK, reply: `not json`}
	client, _ := newClient(t, fake)
	if _, err := client.ChatDiagnostics(context.Background()); err == nil || !strings.Contains(err.Error(), "unreadable response") {
		t.Fatalf("unreadable body: err = %v, want an unreadable-response error", err)
	}
}

// With PocketAide unconfigured the tool refuses with the reason instead of
// claiming the screen noticed nothing.
func TestUnavailableChatDiagnosticsRefusesWithTheReason(t *testing.T) {
	res, err := pocketaide.NewUnavailable("").ChatDiagnostics(context.Background())
	if res != nil {
		t.Fatalf("result = %+v, want none", res)
	}
	var pErr *pocketaide.Error
	if !errors.As(err, &pErr) || !pErr.Unavailable() {
		t.Fatalf("err = %v, want an unavailable error", err)
	}
	if !strings.Contains(err.Error(), "APPROVAL_GATE_URL") {
		t.Fatalf("err = %v, want it to name APPROVAL_GATE_URL", err)
	}
}
