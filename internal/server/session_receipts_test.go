package server_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/server"
	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
)

func TestWorkerReceiptRelay(t *testing.T) {
	type fields = map[string]any
	session := fields{"id": "worker", "state": "active"}
	done := fields{"epoch": "epoch-1", "ticket": "opaque/α", "seq": float64(7), "state": "done", "status": "ok", "ended_at": "2026-01-01T00:00:00Z", "final_answer": "확인\n  second line \n"}
	other := fields{"epoch": "epoch-1", "ticket": "other", "seq": float64(6), "state": "running"}
	for _, tc := range []struct {
		name, tool              string
		args, request, response fields
	}{
		{"accepted", "write", fields{"payload": "hello"}, fields{"payload": "hello"}, fields{"ticket": "opaque/α", "accepted_seq": float64(7)}},
		{"legacy write", "write", fields{"payload": "hello"}, fields{"payload": "hello"}, fields{}},
		{"ticket only", "write", fields{"payload": "hello"}, fields{"payload": "hello"}, fields{"ticket": "opaque/α"}},
		{"selected and page", "read", fields{"ticket": "opaque/α", "offset": 9}, fields{"ticket": "opaque/α", "offset": float64(9)}, fields{"payload": "page", "nextOffset": float64(13), "turn": done, "turns": []any{other, done}}},
		{"keyed write", "write", fields{"payload": "hello", "turnKey": "turn-754"}, fields{"payload": "hello", "turnKey": "turn-754"}, fields{"ticket": "opaque/α", "accepted_seq": float64(7), "turn_key": "turn-754", "replayed": true}},
		{"null key", "write", fields{"payload": "hello", "turnKey": nil}, fields{"payload": "hello"}, fields{}},
		{"keyed read", "read", fields{"turnKey": "turn-754"}, fields{"offset": float64(0), "turnKey": "turn-754"}, fields{"payload": "", "nextOffset": float64(0), "turn": fields{"turn_key": "turn-754", "state": "done", "status": "ok", "final_answer": "확인"}}},
		{"legacy scrollback", "read", fields{}, fields{"offset": float64(0)}, fields{"payload": "end seq=7 status=ok", "nextOffset": float64(19)}},
		{"empty page", "read", fields{}, fields{"offset": float64(0)}, fields{"payload": "", "nextOffset": float64(0), "turns": []any{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/api/v1/sessions/worker" {
					_ = json.NewEncoder(w).Encode(session)
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/sessions/worker/"+tc.tool {
					http.NotFound(w, r)
					return
				}
				var request fields
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || !reflect.DeepEqual(request, tc.request) {
					t.Errorf("request %v (%v), want %v", request, err, tc.request)
				}
				body := fields{"session": session, "path": "active"}
				for k, v := range tc.response {
					body[k] = v
				}
				_ = json.NewEncoder(w).Encode(body)
			}))
			defer upstream.Close()
			t.Setenv("SESSION_PLATFORM_ENDPOINT", upstream.URL)
			t.Setenv("SESSION_PLATFORM_TOKEN_FILE", "")
			client, err := sessionplatform.FromEnv()
			if err != nil {
				t.Fatal(err)
			}
			h := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), client)
			tc.args["id"] = "worker"
			reply := callTool(t, h, 1, "session_"+tc.tool, tc.args)
			if at(t, reply, "result", "isError") != false {
				t.Fatalf("tool failed: %v", reply)
			}
			got := at(t, reply, "result", "structuredContent").(map[string]any)
			content := at(t, reply, "result", "content").([]any)[0].(map[string]any)
			var text fields
			if err := json.Unmarshal([]byte(content["text"].(string)), &text); err != nil || !reflect.DeepEqual(got, text) {
				t.Fatalf("text and structured response differ: %v, %v (%v)", got, text, err)
			}
			if got["path"] != "active" || got["session"].(map[string]any)["id"] != "worker" {
				t.Fatalf("lost routing fields: %v", got)
			}
			delete(got, "path")
			delete(got, "session")
			if !reflect.DeepEqual(got, tc.response) {
				t.Fatalf("got %v, want %v", got, tc.response)
			}
		})
	}
}
