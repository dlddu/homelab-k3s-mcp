package pocketaide_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/pocketaide"
)

const openedSession = `{
  "id":"9f2c41ab7d0e5513",
  "requester":"Claude Code",
  "status":"pending",
  "aspects":["app_build","display"],
  "created_at":"2026-12-17T05:00:00Z",
  "expires_at":"2026-12-17T05:15:00Z",
  "observations":[]
}`

const answeredSession = `{
  "id":"9f2c41ab7d0e5513",
  "requester":"Claude Code",
  "status":"active",
  "aspects":["app_build","display"],
  "created_at":"2026-12-17T05:00:00Z",
  "expires_at":"2026-12-17T05:15:00Z",
  "polled_at":"2026-12-17T05:00:21Z",
  "activated_at":"2026-12-17T05:00:21Z",
  "observations":[
    {"at":1800000000000,"aspect":"app_build","item":"app_version","value":"1.0"},
    {"at":1800000000000,"aspect":"display","item":"font_scale","value":"1.30"}
  ],
  "dropped":1
}`

// Opening one goes to PocketAide's caller route with the projected token and
// says only what was asked for. It reaches no phone: the answer is a pending
// session, which is the whole point — the app has to find it itself.
func TestOpenDebugSessionPostsWithTheServiceAccountToken(t *testing.T) {
	fake := &fakePocketAide{status: http.StatusCreated, reply: openedSession}
	client, _ := newClient(t, fake)

	res, err := client.OpenDebugSession(context.Background(), pocketaide.DebugSessionRequest{
		Requester:  "  Claude Code  ",
		Aspects:    []string{"app_build", "display"},
		TTLSeconds: 900,
	})
	if err != nil {
		t.Fatalf("open debug session: %v", err)
	}
	if res.ID != "9f2c41ab7d0e5513" || res.Status != "pending" {
		t.Fatalf("result = %+v", *res)
	}
	if len(res.Observations) != 0 {
		t.Fatalf("a session nobody has answered yet carries observations: %+v", res.Observations)
	}

	calls := fake.all()
	if len(calls) != 1 {
		t.Fatalf("calls = %d", len(calls))
	}
	got := calls[0]
	if got.path != "/api/external/debug-sessions" || got.auth != "Bearer sa-token-1" {
		t.Fatalf("request = %+v", got)
	}
	if got.body["requester"] != "Claude Code" {
		t.Fatalf("requester = %v, want trimmed", got.body["requester"])
	}
	if got.body["ttl_seconds"] != float64(900) {
		t.Fatalf("ttl_seconds = %v", got.body["ttl_seconds"])
	}
	// No user, device or field name is sent, because there is none to send.
	for _, key := range []string{"user", "user_id", "device", "items", "path"} {
		if _, present := got.body[key]; present {
			t.Fatalf("body carries %q: %v", key, got.body)
		}
	}
}

// Reading one back is where the agent learns whether the app ever ran. The
// four facts that tell those cases apart have to survive the hop together.
func TestDebugSessionKeepsWhatTellsAQuietPhoneFromABusyOne(t *testing.T) {
	fake := &fakePocketAide{status: http.StatusOK, reply: answeredSession}
	client, _ := newClient(t, fake)

	res, err := client.DebugSession(context.Background(), "9f2c41ab7d0e5513")
	if err != nil {
		t.Fatalf("debug session: %v", err)
	}
	if res.Status != "active" {
		t.Fatalf("status = %q", res.Status)
	}
	if res.PolledAt == nil || res.ActivatedAt == nil {
		t.Fatalf("polled_at/activated_at lost: %+v", *res)
	}
	if len(res.Observations) != 2 || res.Observations[1].Item != "font_scale" {
		t.Fatalf("observations = %+v", res.Observations)
	}
	// The aspect is PocketAide's classification, relayed, not recomputed here.
	if res.Observations[1].Aspect != "display" {
		t.Fatalf("aspect = %q", res.Observations[1].Aspect)
	}
	// A refusal count beside a short list is a version disagreement, and is
	// worth seeing rather than being rounded off to zero.
	if res.Dropped != 1 {
		t.Fatalf("dropped = %d", res.Dropped)
	}

	calls := fake.all()
	if len(calls) != 1 || calls[0].path != "/api/external/debug-sessions/9f2c41ab7d0e5513" {
		t.Fatalf("request = %+v", calls)
	}
}

// A session nobody has answered must read as empty-and-pending, never as an
// empty list that looks like "the app looked and saw nothing".
func TestDebugSessionNeverArrivesAsASilentEmpty(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   string
	}{
		{"not found", http.StatusNotFound, "no such debug session"},
		{"expired", http.StatusGone, "expired"},
		{"unauthorised", http.StatusUnauthorized, "401"},
		{"unexpected", http.StatusInternalServerError, "500"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakePocketAide{status: tc.status, reply: `{"error":"nope"}`}
			client, _ := newClient(t, fake)

			_, err := client.DebugSession(context.Background(), "9f2c41ab7d0e5513")
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want it to mention %q", err, tc.want)
			}
		})
	}
}

// A bad argument is refused here, before a request is spent — and the same way
// whether or not PocketAide is configured.
func TestDebugSessionRefusalsAreLocalAndDistinguished(t *testing.T) {
	fake := &fakePocketAide{status: http.StatusCreated, reply: openedSession}
	client, _ := newClient(t, fake)

	for _, tc := range []struct {
		name string
		in   pocketaide.DebugSessionRequest
		want string
	}{
		{"no requester", pocketaide.DebugSessionRequest{}, "requester is required"},
		{"long requester", pocketaide.DebugSessionRequest{Requester: strings.Repeat("가", 201)}, "200 characters or fewer"},
		{"ttl too short", pocketaide.DebugSessionRequest{Requester: "a", TTLSeconds: 30}, "ttl_seconds must be between"},
		{"ttl too long", pocketaide.DebugSessionRequest{Requester: "a", TTLSeconds: 7201}, "ttl_seconds must be between"},
		{"empty aspect", pocketaide.DebugSessionRequest{Requester: "a", Aspects: []string{" "}}, "empty string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := client.OpenDebugSession(context.Background(), tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
			if !strings.Contains(err.Error(), "invalid debug session request") {
				t.Fatalf("error = %q, want it named as a debug session refusal", err)
			}
		})
	}
	if len(fake.all()) != 0 {
		t.Fatalf("a refused request still reached PocketAide: %+v", fake.all())
	}
}

// The id is the one thing a caller passes, so it is the one place a caller
// could try to aim this read somewhere else. It is checked against what
// PocketAide issues, not against the filesystem's opinion of a path.
func TestDebugSessionIDCannotBeAimedElsewhere(t *testing.T) {
	fake := &fakePocketAide{status: http.StatusOK, reply: answeredSession}
	client, _ := newClient(t, fake)

	for _, id := range []string{"", "   ", "../../api/external/approvals/1", "9f2c41ab/../x", "abcg", strings.Repeat("a", 65)} {
		if _, err := client.DebugSession(context.Background(), id); err == nil {
			t.Fatalf("id %q was accepted", id)
		}
	}
	if len(fake.all()) != 0 {
		t.Fatalf("a refused id still reached PocketAide: %+v", fake.all())
	}
}

// An unconfigured deployment refuses both halves with the same sentence rather
// than returning a session that does not exist.
func TestUnavailableRefusesBothHalves(t *testing.T) {
	u := pocketaide.NewUnavailable("")
	var apiErr *pocketaide.Error

	if _, err := u.OpenDebugSession(context.Background(), pocketaide.DebugSessionRequest{Requester: "a"}); err == nil {
		t.Fatal("open: want an error")
	} else if !errors.As(err, &apiErr) || !apiErr.Unavailable() {
		t.Fatalf("open: error = %v, want the unavailable kind", err)
	}
	if _, err := u.DebugSession(context.Background(), "9f2c41ab"); err == nil {
		t.Fatal("get: want an error")
	} else if !errors.As(err, &apiErr) || !apiErr.Unavailable() {
		t.Fatalf("get: error = %v, want the unavailable kind", err)
	}
}
