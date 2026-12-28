package sessionplatform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

type recordedRequest struct {
	method string
	path   string
}

func stub(t *testing.T, body string) (*Client, *[]recordedRequest) {
	t.Helper()

	var seen []recordedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, recordedRequest{method: r.Method, path: r.URL.Path})
		if r.Method != http.MethodGet || r.URL.Path != sessionsPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	return &Client{
		endpoint:  srv.URL,
		userAgent: "homelab-k3s-mcp/test",
		http:      srv.Client(),
	}, &seen
}

func TestListSessionsReturnsAllSessions(t *testing.T) {
	// Two sessions in different states, shaped like the control plane's
	// `Session` schema: the snapshotted one has no `pod` because its pods are
	// reclaimed, and both carry fields (model, auxiliaryPods) the PRD does not
	// expose, so the decode must ignore them rather than fail.
	c, seen := stub(t, `{"sessions":[
	  {"id":"s-1","name":"live shell","workloadType":"shell","state":"active",
	   "pod":"session-s-1","auxiliaryPods":[],"createdAt":"2026-09-01T00:00:00Z",
	   "lastAccess":"2026-09-03T11:00:00Z"},
	  {"id":"s-2","name":"parked agent","workloadType":"claude-code","state":"snapshot",
	   "model":"platform-default","createdAt":"2026-08-30T09:30:00Z",
	   "lastAccess":"2026-09-02T18:45:00Z"}
	]}`)

	sessions, err := c.ListSessions(context.Background())
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("len(sessions) = %d, want 2", len(sessions))
	}

	want := []Session{
		{
			ID: "s-1", Name: "live shell", WorkloadType: "shell", State: "active",
			Pod: "session-s-1", CreatedAt: "2026-09-01T00:00:00Z", LastAccess: "2026-09-03T11:00:00Z",
		},
		{
			ID: "s-2", Name: "parked agent", WorkloadType: "claude-code", State: "snapshot",
			Pod: "", CreatedAt: "2026-08-30T09:30:00Z", LastAccess: "2026-09-02T18:45:00Z",
		},
	}
	for i := range want {
		if !reflect.DeepEqual(sessions[i], want[i]) {
			t.Fatalf("sessions[%d] = %+v, want %+v", i, sessions[i], want[i])
		}
	}

	if len(*seen) != 1 || (*seen)[0].method != http.MethodGet || (*seen)[0].path != "/api/v1/sessions" {
		t.Fatalf("requests = %+v, want a single GET /api/v1/sessions", *seen)
	}
}

func TestListSessionsEmpty(t *testing.T) {
	c, _ := stub(t, `{"sessions":[]}`)

	sessions, err := c.ListSessions(context.Background())
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if sessions == nil {
		t.Fatalf("sessions = nil, want an empty slice")
	}
	if len(sessions) != 0 {
		t.Fatalf("len(sessions) = %d, want 0", len(sessions))
	}
}

func TestListSessionsIsPassive(t *testing.T) {
	c, seen := stub(t, `{"sessions":[
	  {"id":"s-1","name":"idle shell","workloadType":"shell","state":"idle",
	   "pod":"session-s-1","createdAt":"2026-09-01T00:00:00Z",
	   "lastAccess":"2026-09-03T11:00:00Z"},
	  {"id":"s-2","name":"parked agent","workloadType":"claude-code","state":"snapshot",
	   "createdAt":"2026-08-30T09:30:00Z","lastAccess":"2026-09-02T18:45:00Z"}
	]}`)

	var first []Session
	for i := 0; i < 3; i++ {
		got, err := c.ListSessions(context.Background())
		if err != nil {
			t.Fatalf("ListSessions #%d: %v", i+1, err)
		}
		if first == nil {
			first = got
			continue
		}
		for j := range got {
			if got[j].State != first[j].State || got[j].LastAccess != first[j].LastAccess {
				t.Fatalf("call #%d changed session %d: %+v, want %+v", i+1, j, got[j], first[j])
			}
		}
	}

	if len(*seen) != 3 {
		t.Fatalf("len(requests) = %d, want 3", len(*seen))
	}
	for _, req := range *seen {
		if req.method != http.MethodGet || req.path != "/api/v1/sessions" {
			t.Fatalf("request = %+v, want GET /api/v1/sessions only", req)
		}
	}
}

func TestListSessionsSurfacesControlPlaneError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}))
	defer srv.Close()

	c := &Client{endpoint: srv.URL, userAgent: "homelab-k3s-mcp/test", http: srv.Client()}
	_, err := c.ListSessions(context.Background())
	if err == nil {
		t.Fatalf("ListSessions succeeded, want an api error")
	}
	var e *Error
	if !errors.As(err, &e) || e.kind != kindAPI {
		t.Fatalf("error = %v, want a kindAPI *Error", err)
	}
	if !strings.Contains(err.Error(), "session platform api error") {
		t.Fatalf("error = %q", err.Error())
	}
}

func TestUnavailableFailsEveryCall(t *testing.T) {
	svc := NewUnavailable("")

	sessions, err := svc.ListSessions(context.Background())
	if sessions != nil {
		t.Fatalf("sessions = %+v, want nil", sessions)
	}
	var e *Error
	if !errors.As(err, &e) || e.kind != kindUnavailable {
		t.Fatalf("error = %v, want a kindUnavailable *Error", err)
	}
	if err.Error() != "session platform unavailable: session platform endpoint is not configured" {
		t.Fatalf("error = %q", err.Error())
	}

	if _, err := NewUnavailable("wired to nothing").ListSessions(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "wired to nothing") {
		t.Fatalf("error = %v, want the configured reason", err)
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("SESSION_PLATFORM_ENDPOINT", "")
	c, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv with the variable unset: %v", err)
	}
	if c != nil {
		t.Fatalf("client = %+v, want nil when the endpoint is unset", c)
	}

	t.Setenv("SESSION_PLATFORM_ENDPOINT", "http://control-plane.session-platform.svc.cluster.local/")
	c, err = FromEnv()
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if c == nil || c.endpoint != "http://control-plane.session-platform.svc.cluster.local" {
		t.Fatalf("endpoint = %+v, want the trailing slash trimmed", c)
	}

	t.Setenv("SESSION_PLATFORM_ENDPOINT", "control-plane.session-platform.svc.cluster.local")
	if _, err = FromEnv(); err == nil {
		t.Fatalf("FromEnv accepted a non-absolute endpoint")
	}
}

// readStub models the control plane's read endpoint closely enough to exercise
// the cursor contract: it holds an append-only output buffer, serves the span
// after the requested offset, and issues the resulting cursor. Every request it
// sees is recorded, which is how the AC3 cases prove a rejected cursor never
// reaches the wire.
type readStub struct {
	output   []byte
	sessions map[string]Session
	path     string
	seen     []recordedRequest
}

func newReadStub(t *testing.T, output string) (*Client, *readStub) {
	t.Helper()

	st := &readStub{
		output: []byte(output),
		path:   "active",
		sessions: map[string]Session{
			"s-1": {
				ID: "s-1", Name: "live shell", WorkloadType: "shell", State: "active",
				Pod: "session-s-1", CreatedAt: "2026-09-01T00:00:00Z",
				LastAccess: "2026-09-03T11:00:00Z",
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st.seen = append(st.seen, recordedRequest{method: r.Method, path: r.URL.Path})

		id, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, sessionsPath+"/"), "/read")
		if r.Method != http.MethodPost || !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no such route"}`))
			return
		}
		sess, known := st.sessions[id]
		if !known {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"session not found"}`))
			return
		}

		var req struct {
			Offset int64 `json:"offset"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Offset < 0 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid offset"}`))
			return
		}
		if req.Offset > int64(len(st.output)) {
			req.Offset = int64(len(st.output))
		}

		// Reading activates the target, so the stub reports it active
		// afterwards, exactly as the control plane does.
		sess.State = "active"
		w.Header().Set("Content-Type", "application/json")
		body, _ := json.Marshal(ReadResult{
			Session:    sess,
			Path:       st.path,
			Payload:    string(st.output[req.Offset:]),
			NextOffset: int64(len(st.output)),
		})
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)

	return &Client{
		endpoint:  srv.URL,
		userAgent: "homelab-k3s-mcp/test",
		http:      srv.Client(),
	}, st
}

func TestReadFullThenIncremental(t *testing.T) {
	c, st := newReadStub(t, "hello\n")

	full, err := c.ReadSession(context.Background(), "s-1", ReadRequest{})
	if err != nil {
		t.Fatalf("ReadSession(0): %v", err)
	}
	if full.Payload != "hello\n" {
		t.Fatalf("payload = %q, want the whole output", full.Payload)
	}
	if full.NextOffset != 6 {
		t.Fatalf("nextOffset = %d, want 6", full.NextOffset)
	}

	empty, err := c.ReadSession(context.Background(), "s-1", ReadRequest{Offset: full.NextOffset})
	if err != nil {
		t.Fatalf("ReadSession(nextOffset): %v", err)
	}
	if empty.Payload != "" {
		t.Fatalf("payload = %q, want empty", empty.Payload)
	}
	if empty.NextOffset != full.NextOffset {
		t.Fatalf("nextOffset = %d, want the cursor to stand still at %d", empty.NextOffset, full.NextOffset)
	}

	st.output = append(st.output, []byte("world\n")...)
	incr, err := c.ReadSession(context.Background(), "s-1", ReadRequest{Offset: full.NextOffset})
	if err != nil {
		t.Fatalf("ReadSession after new output: %v", err)
	}
	if incr.Payload != "world\n" {
		t.Fatalf("payload = %q, want only the increment", incr.Payload)
	}
	if incr.NextOffset != 12 {
		t.Fatalf("nextOffset = %d, want 12", incr.NextOffset)
	}
}

func TestReadIsNonDestructive(t *testing.T) {
	c, _ := newReadStub(t, "line one\nline two\n")

	first, err := c.ReadSession(context.Background(), "s-1", ReadRequest{})
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	for i := 0; i < 3; i++ {
		again, err := c.ReadSession(context.Background(), "s-1", ReadRequest{})
		if err != nil {
			t.Fatalf("ReadSession #%d: %v", i+2, err)
		}
		if again.Payload != first.Payload || again.NextOffset != first.NextOffset {
			t.Fatalf("re-read #%d = (%q, %d), want (%q, %d)",
				i+2, again.Payload, again.NextOffset, first.Payload, first.NextOffset)
		}
	}
}

// TestReadRejectsNegativeOffset is AC3's cursor half. The assertion that
// matters is not the error type alone but that the stub saw *no request*: a
// rejected cursor cannot have touched the session's state or lastAccess,
// because nothing was ever sent.
func TestReadRejectsNegativeOffset(t *testing.T) {
	c, st := newReadStub(t, "hello\n")

	_, err := c.ReadSession(context.Background(), "s-1", ReadRequest{Offset: -1})
	if err == nil {
		t.Fatalf("ReadSession(-1) succeeded, want an invalid argument error")
	}
	var e *Error
	if !errors.As(err, &e) || e.kind != kindInvalidArgument {
		t.Fatalf("error = %v, want a kindInvalidArgument *Error", err)
	}
	if !strings.Contains(err.Error(), "session platform invalid argument") {
		t.Fatalf("error = %q", err.Error())
	}
	if len(st.seen) != 0 {
		t.Fatalf("requests = %+v, want none: a rejected cursor must not reach the control plane", st.seen)
	}

	if _, err := c.ReadSession(context.Background(), "", ReadRequest{}); err == nil {
		t.Fatalf("ReadSession with an empty id succeeded")
	}
	if len(st.seen) != 0 {
		t.Fatalf("requests = %+v, want none", st.seen)
	}
}

func TestReadNotFound(t *testing.T) {
	c, st := newReadStub(t, "hello\n")

	_, err := c.ReadSession(context.Background(), "s-missing", ReadRequest{})
	if err == nil {
		t.Fatalf("ReadSession on an unknown id succeeded, want a not found error")
	}
	var e *Error
	if !errors.As(err, &e) || e.kind != kindNotFound {
		t.Fatalf("error = %v, want a kindNotFound *Error", err)
	}
	if !strings.Contains(err.Error(), "session platform not found") ||
		!strings.Contains(err.Error(), "session not found") {
		t.Fatalf("error = %q, want the control plane's reason carried through", err.Error())
	}

	_, invalidErr := c.ReadSession(context.Background(), "s-1", ReadRequest{Offset: -1})
	if invalidErr.Error() == err.Error() {
		t.Fatalf("a bad cursor and a missing session produced the same error %q", err.Error())
	}
	if len(st.seen) != 1 {
		t.Fatalf("requests = %+v, want exactly the one lookup", st.seen)
	}
}

func TestReadDisclosesStateBranch(t *testing.T) {
	for _, tc := range []struct {
		name  string
		path  string
		start string
	}{
		{name: "active", path: "active", start: "active"},
		{name: "idle", path: "idle->active->read", start: "idle"},
		{name: "snapshot", path: "snapshot->restore->read", start: "snapshot"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, st := newReadStub(t, "output\n")
			st.path = tc.path
			sess := st.sessions["s-1"]
			sess.State = tc.start
			st.sessions["s-1"] = sess

			got, err := c.ReadSession(context.Background(), "s-1", ReadRequest{})
			if err != nil {
				t.Fatalf("ReadSession: %v", err)
			}
			if got.Path != tc.path {
				t.Fatalf("path = %q, want %q", got.Path, tc.path)
			}
			if got.Session.State != "active" {
				t.Fatalf("post-read state = %q, want active", got.Session.State)
			}
			if got.Session.ID != "s-1" {
				t.Fatalf("session = %+v, want the target session", got.Session)
			}
		})
	}
}

func TestReadSurfacesControlPlaneError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}))
	defer srv.Close()

	c := &Client{endpoint: srv.URL, userAgent: "homelab-k3s-mcp/test", http: srv.Client()}
	_, err := c.ReadSession(context.Background(), "s-1", ReadRequest{})
	var e *Error
	if !errors.As(err, &e) || e.kind != kindAPI {
		t.Fatalf("error = %v, want a kindAPI *Error", err)
	}
}

func TestReadUsesThePerSessionEndpoint(t *testing.T) {
	c, st := newReadStub(t, "hello\n")

	if _, err := c.ReadSession(context.Background(), "s-1", ReadRequest{}); err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	if len(st.seen) != 1 {
		t.Fatalf("requests = %+v, want one", st.seen)
	}
	if st.seen[0].method != http.MethodPost || st.seen[0].path != "/api/v1/sessions/s-1/read" {
		t.Fatalf("request = %+v, want POST /api/v1/sessions/s-1/read", st.seen[0])
	}
}

func TestUnavailableRefusesRead(t *testing.T) {
	result, err := NewUnavailable("").ReadSession(context.Background(), "s-1", ReadRequest{})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	var e *Error
	if !errors.As(err, &e) || e.kind != kindUnavailable {
		t.Fatalf("error = %v, want a kindUnavailable *Error", err)
	}
	if err.Error() != "session platform unavailable: session platform endpoint is not configured" {
		t.Fatalf("error = %q", err.Error())
	}
}

// writeStub serves the control plane's write endpoint *and* its read endpoint
// from one server, because session_write/AC1's stated verification is a round
// trip: write a payload, then read the output back. A shell workload is the
// smallest thing that closes that loop, so a write here appends to the same
// append-only buffer the read endpoint serves. refuseWrite forces a refusal on
// the write endpoint only, which is how the AC4 cases show that a refused write
// leaves existing output readable.
type writeStub struct {
	output   []byte
	sessions map[string]Session
	path     string
	seen     []recordedRequest
	payloads []string

	refuseWriteStatus int
	refuseWriteBody   string
}

func newWriteStub(t *testing.T, output string) (*Client, *writeStub) {
	t.Helper()

	st := &writeStub{
		output: []byte(output),
		path:   "active",
		sessions: map[string]Session{
			"s-1": {
				ID: "s-1", Name: "live shell", WorkloadType: "shell", State: "active",
				Pod: "pod-7f3c", CreatedAt: "2026-09-01T00:00:00Z",
				LastAccess: "2026-09-03T11:00:00Z",
			},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st.seen = append(st.seen, recordedRequest{method: r.Method, path: r.URL.Path})

		trimmed := strings.TrimPrefix(r.URL.Path, sessionsPath+"/")
		id, isWrite := strings.CutSuffix(trimmed, "/write")
		if !isWrite {
			id, _ = strings.CutSuffix(trimmed, "/read")
		}
		sess, known := st.sessions[id]
		if r.Method != http.MethodPost || !known {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"session not found"}`))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if !isWrite {
			var req struct {
				Offset int64 `json:"offset"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Offset > int64(len(st.output)) {
				req.Offset = int64(len(st.output))
			}
			sess.State = "active"
			body, _ := json.Marshal(ReadResult{
				Session:    sess,
				Path:       "active",
				Payload:    string(st.output[req.Offset:]),
				NextOffset: int64(len(st.output)),
			})
			_, _ = w.Write(body)
			return
		}

		if st.refuseWriteStatus != 0 {
			w.WriteHeader(st.refuseWriteStatus)
			_, _ = w.Write([]byte(st.refuseWriteBody))
			return
		}

		var req struct {
			Payload string `json:"payload"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		st.payloads = append(st.payloads, req.Payload)
		st.output = append(st.output, req.Payload...)

		sess.State = "active"
		body, _ := json.Marshal(WriteResult{Session: sess, Path: st.path})
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)

	return &Client{
		endpoint:  srv.URL,
		userAgent: "homelab-k3s-mcp/test",
		http:      srv.Client(),
	}, st
}

// TestWriteThenReadRecoversOutput is AC1 at the tool layer. Two things are
// asserted that a looser test would miss: the payload arrives byte-for-byte
// (a multi-byte prompt must not be re-encoded or trimmed), and the output it
// produces is recovered by a *subsequent read* rather than by the write's own
// response — which is what "the call does not wait for execution" means in a
// contract with no completion signal.
func TestWriteThenReadRecoversOutput(t *testing.T) {
	c, st := newWriteStub(t, "banner\n")

	before, err := c.ReadSession(context.Background(), "s-1", ReadRequest{})
	if err != nil {
		t.Fatalf("ReadSession before write: %v", err)
	}
	if before.Payload != "banner\n" {
		t.Fatalf("payload before write = %q", before.Payload)
	}

	// Deliberately multi-byte: byte length (10) and rune count (8) differ, so a
	// stub or client that measured the wrong one would show up here.
	const payload = "echo 안녕\n"
	written, err := c.WriteSession(context.Background(), "s-1", payload, WriteOptions{})
	if err != nil {
		t.Fatalf("WriteSession: %v", err)
	}
	if written.Path != "active" || written.Session.ID != "s-1" {
		t.Fatalf("write result = %+v", written)
	}
	if len(st.payloads) != 1 || st.payloads[0] != payload {
		t.Fatalf("payloads = %q, want exactly %q delivered verbatim", st.payloads, payload)
	}

	after, err := c.ReadSession(context.Background(), "s-1", ReadRequest{Offset: before.NextOffset})
	if err != nil {
		t.Fatalf("ReadSession after write: %v", err)
	}
	if after.Payload != payload {
		t.Fatalf("payload after write = %q, want exactly the increment %q", after.Payload, payload)
	}
	if after.NextOffset != before.NextOffset+int64(len(payload)) {
		t.Fatalf("nextOffset = %d, want the cursor advanced by the %d payload bytes",
			after.NextOffset, len(payload))
	}
}

func TestWriteDisclosesStateBranch(t *testing.T) {
	for _, tc := range []struct {
		name  string
		path  string
		start string
	}{
		{name: "active", path: "active", start: "active"},
		{name: "idle", path: "idle->active->write", start: "idle"},
		{name: "snapshot", path: "snapshot->restore->write", start: "snapshot"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, st := newWriteStub(t, "banner\n")
			st.path = tc.path
			sess := st.sessions["s-1"]
			sess.State = tc.start
			st.sessions["s-1"] = sess

			got, err := c.WriteSession(context.Background(), "s-1", "ls\n", WriteOptions{})
			if err != nil {
				t.Fatalf("WriteSession: %v", err)
			}
			if got.Path != tc.path {
				t.Fatalf("path = %q, want %q", got.Path, tc.path)
			}
			if got.Session.State != "active" {
				t.Fatalf("post-write state = %q, want active", got.Session.State)
			}
			if got.Session.ID != "s-1" {
				t.Fatalf("session = %+v, want the target session", got.Session)
			}
		})
	}
}

type writeRefusal struct {
	name    string
	status  int
	reason  string
	kind    errKind
	retries bool
}

func writeRefusals() []writeRefusal {
	return []writeRefusal{
		{name: "missing session", status: http.StatusNotFound, reason: "session not found", kind: kindNotFound},
		{name: "payload over the limit", status: http.StatusRequestEntityTooLarge, reason: "workload prompt exceeds size limit", kind: kindTooLarge},
		{name: "prompt queue full", status: http.StatusTooManyRequests, reason: "workload prompt queue is full", kind: kindBusy, retries: true},
		{name: "output quota exhausted", status: http.StatusInsufficientStorage, reason: "workload output quota is full", kind: kindQuotaExhausted},
	}
}

func TestWriteMapsControlPlaneRefusals(t *testing.T) {
	for _, tc := range writeRefusals() {
		t.Run(tc.name, func(t *testing.T) {
			c, st := newWriteStub(t, "banner\n")
			st.refuseWriteStatus = tc.status
			st.refuseWriteBody = `{"error":"` + tc.reason + `"}`

			_, err := c.WriteSession(context.Background(), "s-1", "ls\n", WriteOptions{})
			if err == nil {
				t.Fatalf("WriteSession succeeded, want a %d refusal", tc.status)
			}
			var e *Error
			if !errors.As(err, &e) || e.kind != tc.kind {
				t.Fatalf("error = %v, want kind %d", err, tc.kind)
			}
			if !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("error = %q, want the control plane's reason carried through", err.Error())
			}
			if tc.retries {
				if !strings.Contains(err.Error(), "retry after") ||
					strings.Contains(err.Error(), "retrying will not help") {
					t.Fatalf("error = %q, want a full queue to read as retryable", err.Error())
				}
			} else if tc.kind != kindNotFound && !strings.Contains(err.Error(), "retrying will not help") {
				t.Fatalf("error = %q, want a permanent refusal to say so", err.Error())
			}

			back, readErr := c.ReadSession(context.Background(), "s-1", ReadRequest{})
			if readErr != nil {
				t.Fatalf("ReadSession after a refused write: %v", readErr)
			}
			if back.Payload != "banner\n" {
				t.Fatalf("payload after a refused write = %q, want the existing output intact", back.Payload)
			}
		})
	}
}

// TestWriteRefusalsAreDistinctWithoutTheControlPlanesProse is AC4's second half,
// and the reason the two permanent refusals get separate kinds instead of one
// shared "not retryable". Every status here is served with the *same* error
// body, so any difference between the four messages is something this package
// added. Vary the bodies instead and the assertion becomes vacuous: the four
// would differ because the control plane worded them differently, and folding
// 413 and 507 onto one kind would still pass.
func TestWriteRefusalsAreDistinctWithoutTheControlPlanesProse(t *testing.T) {
	const sameReason = "refused"

	messages := map[string]string{}
	for _, tc := range writeRefusals() {
		c, st := newWriteStub(t, "banner\n")
		st.refuseWriteStatus = tc.status
		st.refuseWriteBody = `{"error":"` + sameReason + `"}`

		_, err := c.WriteSession(context.Background(), "s-1", "ls\n", WriteOptions{})
		if err == nil {
			t.Fatalf("%s: WriteSession succeeded, want a %d refusal", tc.name, tc.status)
		}
		for prior, priorMsg := range messages {
			if priorMsg == err.Error() {
				t.Fatalf("%s and %s are indistinguishable once the control plane's wording is held constant: %q",
					prior, tc.name, err.Error())
			}
		}
		messages[tc.name] = err.Error()
	}
	if len(messages) != 4 {
		t.Fatalf("collected %d refusals, want 4", len(messages))
	}
}

// TestWriteRejectsEmptyIDBeforeTheWire mirrors the read side's guarantee, and it
// matters more here: a write's mere arrival activates its target and can restore
// a snapshot, so a malformed call must not reach the control plane at all. The
// assertion is that the stub saw no request, not merely that an error came back.
func TestWriteRejectsEmptyIDBeforeTheWire(t *testing.T) {
	c, st := newWriteStub(t, "banner\n")

	_, err := c.WriteSession(context.Background(), "", "ls\n", WriteOptions{})
	if err == nil {
		t.Fatalf("WriteSession with an empty id succeeded, want an invalid argument error")
	}
	var e *Error
	if !errors.As(err, &e) || e.kind != kindInvalidArgument {
		t.Fatalf("error = %v, want a kindInvalidArgument *Error", err)
	}
	if len(st.seen) != 0 {
		t.Fatalf("requests = %+v, want none: a rejected write must not touch the session", st.seen)
	}
	if len(st.payloads) != 0 {
		t.Fatalf("payloads = %q, want none", st.payloads)
	}
}

func TestWriteUsesThePerSessionEndpoint(t *testing.T) {
	c, st := newWriteStub(t, "banner\n")

	if _, err := c.WriteSession(context.Background(), "s-1", "ls\n", WriteOptions{}); err != nil {
		t.Fatalf("WriteSession: %v", err)
	}
	if len(st.seen) != 1 {
		t.Fatalf("requests = %+v, want one", st.seen)
	}
	if st.seen[0].method != http.MethodPost || st.seen[0].path != "/api/v1/sessions/s-1/write" {
		t.Fatalf("request = %+v, want POST /api/v1/sessions/s-1/write", st.seen[0])
	}
}

// session-platform AC-E2: the turn's one choice rides in the write body beside
// the payload; a write that does not ask for it sends exactly the old body, so
// false and omitted are the same request.
func TestWriteSendsToolApprovals(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		_, _ = w.Write([]byte(`{"session":{"id":"s-1","state":"active"},"path":"active"}`))
	}))
	defer srv.Close()
	c := &Client{endpoint: srv.URL, userAgent: "homelab-k3s-mcp/test", http: srv.Client()}

	if _, err := c.WriteSession(context.Background(), "s-1", "edit it", WriteOptions{ToolApprovals: true}); err != nil {
		t.Fatalf("WriteSession asking for the owner's decision: %v", err)
	}
	if _, err := c.WriteSession(context.Background(), "s-1", "plain", WriteOptions{}); err != nil {
		t.Fatalf("WriteSession without it: %v", err)
	}
	if _, err := c.WriteSession(context.Background(), "s-1", "explicit false", WriteOptions{ToolApprovals: false}); err != nil {
		t.Fatalf("WriteSession with an explicit false: %v", err)
	}
	want := []string{
		`{"payload":"edit it","toolApprovals":true}`,
		`{"payload":"plain"}`,
		`{"payload":"explicit false"}`,
	}
	if !reflect.DeepEqual(bodies, want) {
		t.Fatalf("bodies = %q, want %q", bodies, want)
	}
}

func TestWriteSurfacesControlPlaneError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}))
	defer srv.Close()

	c := &Client{endpoint: srv.URL, userAgent: "homelab-k3s-mcp/test", http: srv.Client()}
	_, err := c.WriteSession(context.Background(), "s-1", "ls\n", WriteOptions{})
	var e *Error
	if !errors.As(err, &e) || e.kind != kindAPI {
		t.Fatalf("error = %v, want a kindAPI *Error", err)
	}
}

func TestUnavailableRefusesWrite(t *testing.T) {
	result, err := NewUnavailable("").WriteSession(context.Background(), "s-1", "ls\n", WriteOptions{})
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	var e *Error
	if !errors.As(err, &e) || e.kind != kindUnavailable {
		t.Fatalf("error = %v, want a kindUnavailable *Error", err)
	}
	if err.Error() != "session platform unavailable: session platform endpoint is not configured" {
		t.Fatalf("error = %q", err.Error())
	}
}

type lifecycleRequest struct {
	method string
	path   string
	body   string
}

func lifecycleStub(t *testing.T, status int, body string, delay time.Duration) (*Client, *[]lifecycleRequest) {
	t.Helper()

	var seen []lifecycleRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		seen = append(seen, lifecycleRequest{method: r.Method, path: r.URL.Path, body: string(raw)})
		time.Sleep(delay)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	return &Client{
		endpoint:  srv.URL,
		userAgent: "homelab-k3s-mcp/test",
		http:      srv.Client(),
		create:    srv.Client(),
		archive:   srv.Client(),
		restore:   srv.Client(),
		github:    srv.Client(),
	}, &seen
}

const createdShell = `{"id":"s-9","name":"scratch","workloadType":"shell","state":"active",
  "pod":"session-s-9","auxiliaryPods":[],"createdAt":"2026-10-16T00:00:00Z",
  "lastAccess":"2026-10-16T00:00:00Z"}`

func TestCreateSessionReturnsTheActiveSession(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusCreated, createdShell, 0)

	got, err := c.CreateSession(context.Background(), CreateRequest{Name: "scratch", WorkloadType: "shell"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	want := Session{
		ID: "s-9", Name: "scratch", WorkloadType: "shell", State: "active",
		Pod: "session-s-9", CreatedAt: "2026-10-16T00:00:00Z", LastAccess: "2026-10-16T00:00:00Z",
	}
	if !reflect.DeepEqual(*got, want) {
		t.Fatalf("session = %+v, want %+v", *got, want)
	}

	if len(*seen) != 1 {
		t.Fatalf("requests = %+v, want exactly one", *seen)
	}
	req := (*seen)[0]
	if req.method != http.MethodPost || req.path != sessionsPath {
		t.Fatalf("request = %s %s, want POST %s", req.method, req.path, sessionsPath)
	}
	if req.body != `{"name":"scratch","workloadType":"shell"}` {
		t.Fatalf("body = %s", req.body)
	}
}

// The control plane's defaults (shell, platform-default) apply only to fields
// that are absent, so an empty string must not be sent as a value.
func TestCreateSessionOmitsUnsetFields(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusCreated, createdShell, 0)

	if _, err := c.CreateSession(context.Background(), CreateRequest{Name: "scratch"}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if body := (*seen)[0].body; body != `{"name":"scratch"}` {
		t.Fatalf("body = %s, want only the name", body)
	}

	if _, err := c.CreateSession(context.Background(), CreateRequest{
		Name: "agent", WorkloadType: "claude-code", Model: "sonnet",
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if body := (*seen)[len(*seen)-1].body; body != `{"name":"agent","workloadType":"claude-code","model":"sonnet"}` {
		t.Fatalf("body = %s", body)
	}
}

// session-platform AC-L1: a plugin selection is sent as the JSON array the
// control plane validates; an omitted one is not sent at all.
func TestCreateSessionSendsPlugins(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusCreated, createdShell, 0)

	if _, err := c.CreateSession(context.Background(), CreateRequest{
		Name: "agent", WorkloadType: "claude-code", Plugins: []string{"session-platform", "development"},
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	want := `{"name":"agent","workloadType":"claude-code","plugins":["session-platform","development"]}`
	if body := (*seen)[len(*seen)-1].body; body != want {
		t.Fatalf("body = %s, want %s", body, want)
	}
}

// session-platform `memoryMultiplier`: sent as a JSON number when set;
// omitted when unset, matching the control plane's own omitted-means-default
// contract.
func TestCreateSessionSendsMemoryMultiplier(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusCreated, createdShell, 0)

	// Each tier travels as the integer it is — no string, no float, no
	// rounding — including the two above 8, whose JSON is two digits wide.
	for _, tier := range []int{1, 2, 4, 8, 16, 32} {
		if _, err := c.CreateSession(context.Background(), CreateRequest{
			Name: "agent", WorkloadType: "claude-code", MemoryMultiplier: tier,
		}); err != nil {
			t.Fatalf("tier %d CreateSession: %v", tier, err)
		}
		want := fmt.Sprintf(`{"name":"agent","workloadType":"claude-code","memoryMultiplier":%d}`, tier)
		if body := (*seen)[len(*seen)-1].body; body != want {
			t.Fatalf("tier %d body = %s, want %s", tier, body, want)
		}
	}

	if _, err := c.CreateSession(context.Background(), CreateRequest{
		Name: "agent2", WorkloadType: "claude-code",
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if body := (*seen)[len(*seen)-1].body; body != `{"name":"agent2","workloadType":"claude-code"}` {
		t.Fatalf("body = %s, want memoryMultiplier omitted", body)
	}
}

func TestCreateSessionRejectsBadRequestsBeforeTheWire(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  CreateRequest
	}{
		{name: "empty name", req: CreateRequest{}},
		{name: "blank name", req: CreateRequest{Name: " \t\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, seen := lifecycleStub(t, http.StatusCreated, createdShell, 0)

			got, err := c.CreateSession(context.Background(), tc.req)
			if got != nil {
				t.Fatalf("session = %+v, want nil", got)
			}
			var e *Error
			if !errors.As(err, &e) || e.kind != kindInvalidArgument {
				t.Fatalf("error = %v, want a kindInvalidArgument *Error", err)
			}
			if len(*seen) != 0 {
				t.Fatalf("requests = %+v, want none", *seen)
			}
		})
	}
}

func TestCreateSessionMapsControlPlaneRefusals(t *testing.T) {
	for _, tc := range []struct {
		status int
		kind   errKind
	}{
		{status: http.StatusBadRequest, kind: kindInvalidArgument},
		{status: http.StatusRequestEntityTooLarge, kind: kindTooLarge},
		{status: http.StatusInternalServerError, kind: kindAPI},
	} {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			c, _ := lifecycleStub(t, tc.status, `{"error":"invalid input"}`, 0)

			_, err := c.CreateSession(context.Background(), CreateRequest{Name: "scratch", Model: "sonnet"})
			var e *Error
			if !errors.As(err, &e) || e.kind != tc.kind {
				t.Fatalf("error = %v, want kind %d", err, tc.kind)
			}
			if !strings.Contains(err.Error(), "invalid input") {
				t.Fatalf("error = %q, want the control plane's reason carried through", err.Error())
			}
		})
	}
}

func TestCreateSessionOutlastsTheOrdinaryRequestTimeout(t *testing.T) {
	c, _ := lifecycleStub(t, http.StatusCreated, createdShell, 200*time.Millisecond)
	c.http = &http.Client{Timeout: 50 * time.Millisecond}

	if _, err := c.CreateSession(context.Background(), CreateRequest{Name: "scratch"}); err != nil {
		t.Fatalf("CreateSession: %v, want it to wait on its own budget", err)
	}
}

func TestFromEnvCreateBudgetExceedsTheControlPlanesReadyWait(t *testing.T) {
	t.Setenv("SESSION_PLATFORM_ENDPOINT", "http://control-plane.session-platform.svc.cluster.local")
	c, err := FromEnv()
	if err != nil || c == nil {
		t.Fatalf("FromEnv() = (%v, %v)", c, err)
	}
	const controlPlaneReadyWait = 2 * time.Minute
	if c.create.Timeout <= controlPlaneReadyWait {
		t.Fatalf("create timeout = %s, want more than %s", c.create.Timeout, controlPlaneReadyWait)
	}
	if c.http.Timeout != httpClientTimeout {
		t.Fatalf("request timeout = %s, want %s unchanged", c.http.Timeout, httpClientTimeout)
	}
}

func TestDeleteSessionIssuesOneDelete(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusNoContent, "", 0)

	if err := c.DeleteSession(context.Background(), "s-9"); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	want := []lifecycleRequest{{method: http.MethodDelete, path: sessionsPath + "/s-9"}}
	if len(*seen) != 1 || (*seen)[0] != want[0] {
		t.Fatalf("requests = %+v, want %+v", *seen, want)
	}
}

func TestDeleteSessionRefusalsAreDistinct(t *testing.T) {
	seen := map[errKind]string{}
	for _, tc := range []struct {
		status    int
		kind      errKind
		retryable bool
	}{
		{status: http.StatusNotFound, kind: kindNotFound},
		{status: http.StatusConflict, kind: kindConflict, retryable: true},
		{status: http.StatusInternalServerError, kind: kindAPI},
	} {
		c, _ := lifecycleStub(t, tc.status, `{"error":"refused"}`, 0)

		err := c.DeleteSession(context.Background(), "s-1")
		var e *Error
		if !errors.As(err, &e) || e.kind != tc.kind {
			t.Fatalf("status %d: error = %v, want kind %d", tc.status, err, tc.kind)
		}
		if tc.retryable != strings.Contains(err.Error(), "retry after") {
			t.Fatalf("status %d: error = %q, retryable = %v", tc.status, err.Error(), tc.retryable)
		}
		for kind, text := range seen {
			if text == err.Error() {
				t.Fatalf("kinds %d and %d read the same: %q", kind, tc.kind, text)
			}
		}
		seen[tc.kind] = err.Error()
	}
}

func TestDeleteSessionRejectsEmptyIDBeforeTheWire(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusNoContent, "", 0)

	err := c.DeleteSession(context.Background(), "")
	var e *Error
	if !errors.As(err, &e) || e.kind != kindInvalidArgument {
		t.Fatalf("error = %v, want a kindInvalidArgument *Error", err)
	}
	if len(*seen) != 0 {
		t.Fatalf("requests = %+v, want none", *seen)
	}
}

func TestUnavailableRefusesCreateAndDelete(t *testing.T) {
	svc := NewUnavailable("")

	created, err := svc.CreateSession(context.Background(), CreateRequest{Name: "scratch"})
	var e *Error
	if created != nil || !errors.As(err, &e) || e.kind != kindUnavailable {
		t.Fatalf("CreateSession = (%+v, %v), want a kindUnavailable *Error", created, err)
	}
	if err := svc.DeleteSession(context.Background(), "s-1"); !errors.As(err, &e) || e.kind != kindUnavailable {
		t.Fatalf("DeleteSession = %v, want a kindUnavailable *Error", err)
	}
	if got, err := svc.RecoverSession(context.Background(), "s-1", RestoreOptions{}); got != nil || !errors.As(err, &e) || e.kind != kindUnavailable {
		t.Fatalf("RecoverSession = (%+v, %v), want a kindUnavailable *Error", got, err)
	}
	if got, err := svc.ArchiveSession(context.Background(), "s-1"); got != nil || !errors.As(err, &e) || e.kind != kindUnavailable {
		t.Fatalf("ArchiveSession = (%+v, %v), want a kindUnavailable *Error", got, err)
	}
	if got, err := svc.RestoreSession(context.Background(), "s-1", RestoreOptions{}); got != nil || !errors.As(err, &e) || e.kind != kindUnavailable {
		t.Fatalf("RestoreSession = (%+v, %v), want a kindUnavailable *Error", got, err)
	}
	if got, err := svc.GetSession(context.Background(), "s-1"); got != nil || !errors.As(err, &e) || e.kind != kindUnavailable {
		t.Fatalf("GetSession = (%+v, %v), want a kindUnavailable *Error", got, err)
	}
}

func TestRecoverSessionIssuesOnePostAndReturnsTheSession(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusOK, createdShell, 0)

	got, err := c.RecoverSession(context.Background(), "s-9", RestoreOptions{})
	if err != nil {
		t.Fatalf("RecoverSession: %v", err)
	}
	if got.ID != "s-9" || got.State != "active" || got.Pod != "session-s-9" {
		t.Fatalf("recovered = %+v", got)
	}
	want := lifecycleRequest{method: http.MethodPost, path: sessionsPath + "/s-9/recover"}
	if len(*seen) != 1 || (*seen)[0] != want {
		t.Fatalf("requests = %+v, want [%+v]", *seen, want)
	}
}

func TestRecoverSessionRefusalsAreDistinct(t *testing.T) {
	seen := map[errKind]string{}
	for _, tc := range []struct {
		status int
		kind   errKind
	}{
		{status: http.StatusNotFound, kind: kindNotFound},
		{status: http.StatusConflict, kind: kindAlreadyExists},
		{status: http.StatusServiceUnavailable, kind: kindUnavailable},
		{status: http.StatusForbidden, kind: kindAPI},
	} {
		c, _ := lifecycleStub(t, tc.status, `{"error":"refused"}`, 0)

		_, err := c.RecoverSession(context.Background(), "s-1", RestoreOptions{})
		var e *Error
		if !errors.As(err, &e) || e.kind != tc.kind {
			t.Fatalf("status %d: error = %v, want kind %d", tc.status, err, tc.kind)
		}
		if strings.Contains(err.Error(), "retry") {
			t.Fatalf("status %d: %q invites a retry that cannot help", tc.status, err.Error())
		}
		for kind, text := range seen {
			if text == err.Error() {
				t.Fatalf("kinds %d and %d read the same: %q", kind, tc.kind, text)
			}
		}
		seen[tc.kind] = err.Error()
	}
}

func TestRecoverSessionRejectsEmptyIDBeforeTheWire(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusOK, createdShell, 0)

	_, err := c.RecoverSession(context.Background(), "", RestoreOptions{})
	var e *Error
	if !errors.As(err, &e) || e.kind != kindInvalidArgument || len(*seen) != 0 {
		t.Fatalf("err = %v, requests = %+v; want a local invalid argument and no request", err, *seen)
	}
}

const frozenShell = `{"id":"s-9","name":"scratch","workloadType":"shell","state":"snapshot",
  "auxiliaryPods":[],"createdAt":"2026-10-16T00:00:00Z","lastAccess":"2026-10-16T00:00:00Z"}`

func TestArchiveSessionIssuesOnePostAndReturnsTheFrozenSession(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusOK, frozenShell, 0)

	got, err := c.ArchiveSession(context.Background(), "s-9")
	if err != nil {
		t.Fatalf("ArchiveSession: %v", err)
	}
	if got.ID != "s-9" || got.State != "snapshot" || got.Pod != "" {
		t.Fatalf("archived = %+v", got)
	}
	want := lifecycleRequest{method: http.MethodPost, path: sessionsPath + "/s-9/snapshot"}
	if len(*seen) != 1 || (*seen)[0] != want {
		t.Fatalf("requests = %+v, want [%+v]", *seen, want)
	}
}

func TestArchiveSessionOnAnAlreadyFrozenSessionIsIdempotent(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusOK, frozenShell, 0)

	first, err := c.ArchiveSession(context.Background(), "s-9")
	if err != nil {
		t.Fatalf("first ArchiveSession: %v", err)
	}
	second, err := c.ArchiveSession(context.Background(), "s-9")
	if err != nil {
		t.Fatalf("second ArchiveSession on an already-frozen session: %v", err)
	}
	if !reflect.DeepEqual(second, first) {
		t.Fatalf("second = %+v, first = %+v; want the frozen session unchanged", second, first)
	}

	// The control plane's snapshot endpoint is idempotent, so the repeat is one
	// more POST down the same path — never a restore, read or write that would
	// bring the session back.
	want := lifecycleRequest{method: http.MethodPost, path: sessionsPath + "/s-9/snapshot"}
	if len(*seen) != 2 || (*seen)[0] != want || (*seen)[1] != want {
		t.Fatalf("requests = %+v, want two %+v", *seen, want)
	}
}

func TestArchiveSessionRefusalsAreDistinct(t *testing.T) {
	seen := map[errKind]string{}
	for _, tc := range []struct {
		status    int
		kind      errKind
		retryable bool
	}{
		{status: http.StatusNotFound, kind: kindNotFound},
		{status: http.StatusConflict, kind: kindConflict, retryable: true},
		{status: http.StatusServiceUnavailable, kind: kindUnavailable},
		{status: http.StatusInternalServerError, kind: kindAPI},
	} {
		c, _ := lifecycleStub(t, tc.status, `{"error":"refused"}`, 0)

		_, err := c.ArchiveSession(context.Background(), "s-1")
		var e *Error
		if !errors.As(err, &e) || e.kind != tc.kind {
			t.Fatalf("status %d: error = %v, want kind %d", tc.status, err, tc.kind)
		}
		if strings.Contains(err.Error(), "retry") != tc.retryable {
			t.Fatalf("status %d: %q, want retry advice = %v", tc.status, err.Error(), tc.retryable)
		}
		for kind, text := range seen {
			if text == err.Error() {
				t.Fatalf("kinds %d and %d read the same: %q", kind, tc.kind, text)
			}
		}
		seen[tc.kind] = err.Error()
	}
}

func TestArchiveSessionRejectsEmptyIDBeforeTheWire(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusOK, frozenShell, 0)

	_, err := c.ArchiveSession(context.Background(), "")
	var e *Error
	if !errors.As(err, &e) || e.kind != kindInvalidArgument || len(*seen) != 0 {
		t.Fatalf("err = %v, requests = %+v; want a local invalid argument and no request", err, *seen)
	}
}

const restoredShell = `{"id":"s-9","name":"scratch","workloadType":"shell","state":"active","pod":"session-s-9-r1",
  "auxiliaryPods":[],"createdAt":"2026-10-16T00:00:00Z","lastAccess":"2026-11-13T00:00:00Z"}`

func TestRestoreSessionIssuesOneSwitchAndReturnsTheActiveSession(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusOK, restoredShell, 0)

	got, err := c.RestoreSession(context.Background(), "s-9", RestoreOptions{})
	if err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	if got.ID != "s-9" || got.State != "active" || got.Pod != "session-s-9-r1" {
		t.Fatalf("restored = %+v", got)
	}
	want := lifecycleRequest{method: http.MethodPost, path: sessionsPath + "/s-9/switch"}
	if len(*seen) != 1 || (*seen)[0] != want {
		t.Fatalf("requests = %+v, want [%+v]", *seen, want)
	}
}

func TestRestoreSessionRefusalsAreDistinct(t *testing.T) {
	for _, tc := range []struct {
		status int
		kind   errKind
	}{
		{status: http.StatusNotFound, kind: kindNotFound},
		{status: http.StatusConflict, kind: kindConflict},
		{status: http.StatusUnprocessableEntity, kind: kindInvalidArgument},
		{status: http.StatusServiceUnavailable, kind: kindUnavailable},
		{status: http.StatusInternalServerError, kind: kindAPI},
	} {
		c, _ := lifecycleStub(t, tc.status, `{"error":"refused"}`, 0)

		_, err := c.RestoreSession(context.Background(), "s-1", RestoreOptions{})
		var e *Error
		if !errors.As(err, &e) || e.kind != tc.kind {
			t.Fatalf("status %d: error = %v, want kind %d", tc.status, err, tc.kind)
		}
	}
}

// GetSession is the passive look session_read and session_write take before
// they act: one GET of the session's record and nothing else.
func TestGetSessionIssuesOneGet(t *testing.T) {
	c, seen := lifecycleStub(t, http.StatusOK, frozenShell, 0)

	got, err := c.GetSession(context.Background(), "s-9")
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if got.ID != "s-9" || got.State != "snapshot" {
		t.Fatalf("session = %+v", got)
	}
	want := lifecycleRequest{method: http.MethodGet, path: sessionsPath + "/s-9"}
	if len(*seen) != 1 || (*seen)[0] != want {
		t.Fatalf("requests = %+v, want [%+v]", *seen, want)
	}

	c, _ = lifecycleStub(t, http.StatusNotFound, `{"error":"session not found"}`, 0)
	_, err = c.GetSession(context.Background(), "s-gone")
	var e *Error
	if !errors.As(err, &e) || e.kind != kindNotFound {
		t.Fatalf("missing session: error = %v, want kindNotFound", err)
	}
}

// Restore and recover send memoryMultiplier only when it is given, and send 1
// too, since 1 lowers a session's tier.
func TestRestoreAndRecoverSendMemoryMultiplier(t *testing.T) {
	four, one, sixteen, thirtyTwo := 4, 1, 16, 32
	for _, tc := range []struct {
		opts RestoreOptions
		want string
	}{
		{opts: RestoreOptions{MemoryMultiplier: &four}, want: `{"memoryMultiplier":4}`},
		{opts: RestoreOptions{MemoryMultiplier: &one}, want: `{"memoryMultiplier":1}`},
		// The two tiers above 8 travel the same way on both restore paths.
		{opts: RestoreOptions{MemoryMultiplier: &sixteen}, want: `{"memoryMultiplier":16}`},
		{opts: RestoreOptions{MemoryMultiplier: &thirtyTwo}, want: `{"memoryMultiplier":32}`},
		{opts: RestoreOptions{}, want: ""},
	} {
		c, seen := lifecycleStub(t, http.StatusOK, restoredShell, 0)
		if _, err := c.RestoreSession(context.Background(), "s-9", tc.opts); err != nil {
			t.Fatalf("RestoreSession: %v", err)
		}
		if _, err := c.RecoverSession(context.Background(), "s-9", tc.opts); err != nil {
			t.Fatalf("RecoverSession: %v", err)
		}
		if len(*seen) != 2 || (*seen)[0].path != sessionsPath+"/s-9/switch" || (*seen)[1].path != sessionsPath+"/s-9/recover" {
			t.Fatalf("requests = %+v", *seen)
		}
		for _, r := range *seen {
			if r.body != tc.want {
				t.Fatalf("%s body = %q, want %q", r.path, r.body, tc.want)
			}
		}
	}
}

func TestInstallGitHubCredentialsPostsTheArgumentsAndReadsTheMetadata(t *testing.T) {
	result := `{"session":` + createdShell + `,"path":"active","expiresAt":"2026-12-09T15:00:00Z",
  "repositorySelection":"selected","permissions":"contents=write","files":["~/.git-credentials"]}`
	c, seen := lifecycleStub(t, http.StatusOK, result, 0)

	got, err := c.InstallGitHubCredentials(context.Background(), "s-9", GitHubCredentialsRequest{
		Repositories: []string{"session-platform"}, Permissions: map[string]string{"contents": "write"},
	})
	if err != nil {
		t.Fatalf("InstallGitHubCredentials: %v", err)
	}
	if got.Session.ID != "s-9" || got.Path != "active" || got.ExpiresAt != "2026-12-09T15:00:00Z" ||
		got.Permissions != "contents=write" || len(got.Files) != 1 {
		t.Fatalf("result = %+v", got)
	}
	want := lifecycleRequest{method: http.MethodPost, path: sessionsPath + "/s-9/github-credentials",
		body: `{"repositories":["session-platform"],"permissions":{"contents":"write"}}`}
	if len(*seen) != 1 || (*seen)[0] != want {
		t.Fatalf("requests = %+v, want [%+v]", *seen, want)
	}

	c, seen = lifecycleStub(t, http.StatusOK, result, 0)
	if _, err := c.InstallGitHubCredentials(context.Background(), "s-9", GitHubCredentialsRequest{}); err != nil {
		t.Fatal(err)
	}
	if (*seen)[0].body != "{}" {
		t.Fatalf("empty request body = %q, want {} so the K3s MCP applies its own defaults", (*seen)[0].body)
	}
}

func TestInstallGitHubCredentialsRefusalsAreDistinct(t *testing.T) {
	for _, tc := range []struct {
		status int
		kind   errKind
	}{
		{http.StatusNotFound, kindNotFound},
		{http.StatusBadRequest, kindInvalidArgument},
		{http.StatusUnprocessableEntity, kindInvalidArgument},
		{http.StatusConflict, kindConflict},
		// The target session's sidecar, not this server, is what is missing.
		{http.StatusServiceUnavailable, kindAPI},
		{http.StatusBadGateway, kindAPI},
	} {
		c, _ := lifecycleStub(t, tc.status, `{"error":"refused"}`, 0)
		_, err := c.InstallGitHubCredentials(context.Background(), "s-9", GitHubCredentialsRequest{})
		var got *Error
		if !errors.As(err, &got) || got.kind != tc.kind {
			t.Errorf("status %d: err = %v, want kind %v", tc.status, err, tc.kind)
		}
	}
	c, seen := lifecycleStub(t, http.StatusOK, "{}", 0)
	if _, err := c.InstallGitHubCredentials(context.Background(), "", GitHubCredentialsRequest{}); err == nil || len(*seen) != 0 {
		t.Fatalf("empty id: err = %v, requests = %v", err, *seen)
	}
}
