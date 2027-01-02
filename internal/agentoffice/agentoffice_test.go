package agentoffice

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientSpeaksToAgentOffice(t *testing.T) {
	var got []string
	status, answer := http.StatusOK, `{"role":"ops","decisions":[{"tool":"ping","allowed":false,"reason":"no"}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization")+" "+string(body))
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGENT_OFFICE_URL", server.URL+"/")
	t.Setenv("AGENT_OFFICE_TOKEN_FILE", file)
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	ctx, tools := context.Background(), []Tool{{Name: "ping", ReadOnly: true}}

	access, err := c.Access(ctx, "s", tools)
	if err != nil || access.Role != "ops" || len(access.Decisions) != 1 || access.Decisions[0] != (Decision{Tool: "ping", Reason: "no"}) {
		t.Errorf("access = %+v, %v", access, err)
	}
	if _, err := c.Read(ctx, ReadRequest{Caller: Caller{Owner: true}}); err != nil {
		t.Error(err)
	}
	if _, err := c.Start(ctx, StartRequest{Caller: Caller{Session: "s"}, WorkType: "w", Name: "n", WorkloadType: "x"}); err != nil {
		t.Error(err)
	}
	if _, err := c.Change(ctx, ChangeRequest{Role: "ops", Kind: "version", Rationale: "r"}); err != nil {
		t.Error(err)
	}
	if _, err := c.GiveTask(ctx, TaskRequest{WorkType: "w", Goal: "g", Criteria: []string{"c"}}); err != nil {
		t.Error(err)
	}
	if _, err := c.Tasks(ctx, TaskQuery{ID: 3}); err != nil {
		t.Error(err)
	}
	if err := c.SaveTools(ctx, tools); err != nil {
		t.Error(err)
	}
	want := []string{
		`POST /api/access Bearer me {"session":"s","tools":[{"name":"ping","readOnly":true}]}`,
		`POST /api/roles/read Bearer me {"caller":{"owner":true}}`,
		`POST /api/roles/sessions Bearer me {"caller":{"session":"s"},"workType":"w","name":"n","workloadType":"x"}`,
		`POST /api/roles/changes Bearer me {"caller":{},"role":"ops","kind":"version","rationale":"r"}`,
		`POST /api/tasks Bearer me {"caller":{},"workType":"w","goal":"g","criteria":["c"]}`,
		`POST /api/tasks/read Bearer me {"caller":{},"id":3}`,
		`PUT /api/tools Bearer me {"tools":[{"name":"ping","readOnly":true}]}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests:\n%s", strings.Join(got, "\n"))
	}

	status, answer = http.StatusUnprocessableEntity, `{"error":"no such role"}`
	var refused Refused
	if _, err := c.Read(ctx, ReadRequest{}); !errors.As(err, &refused) || refused != "no such role" {
		t.Errorf("422: %v", err)
	}
	for code, body := range map[int]string{401: `{"error":"who"}`, 502: `{"error":"docstore"}`, 503: "<html>", 200: "<html>"} {
		status, answer = code, body
		if out, err := c.Access(ctx, "s", tools); err == nil || errors.As(err, &refused) || out.Role != "" {
			t.Errorf("%d: %+v, %v", code, out, err)
		}
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("AGENT_OFFICE_URL", "")
	if c, err := FromEnv(); c != nil || err != nil {
		t.Errorf("unset: %v, %v", c, err)
	}
	t.Setenv("AGENT_OFFICE_URL", "agent-office")
	if _, err := FromEnv(); err == nil {
		t.Error("an address without a scheme was taken")
	}
	t.Setenv("AGENT_OFFICE_URL", "http://127.0.0.1:1")
	t.Setenv("AGENT_OFFICE_TOKEN_FILE", "/no/such/token")
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Access(context.Background(), "s", nil); err == nil {
		t.Error("a call without a token was sent")
	}
}
