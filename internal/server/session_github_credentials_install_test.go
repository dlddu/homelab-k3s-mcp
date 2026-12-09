package server_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/server"
	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
)

func TestToolsListAdvertisesSessionGitHubCredentialsInstall(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	rec := findTool(t, toolsList(t, app), "session_github_credentials_install")
	required, _ := at(t, rec, "inputSchema", "required").([]any)
	if len(required) != 1 || required[0] != "id" {
		t.Fatalf("required = %v, want [id]", required)
	}
	props, _ := at(t, rec, "inputSchema", "properties").(map[string]any)
	for _, key := range []string{"id", "repositories", "permissions"} {
		if _, ok := props[key]; !ok {
			t.Errorf("inputSchema lacks %s", key)
		}
	}
	if at(t, rec, "annotations", "readOnlyHint") != false || at(t, rec, "annotations", "destructiveHint") != false {
		t.Fatalf("annotations = %v", rec["annotations"])
	}
}

// The arguments reach the control plane as given and the answer is the
// metadata, with no token anywhere in it.
func TestSessionGitHubCredentialsInstallPassesArgumentsThrough(t *testing.T) {
	fake := &fakeSessionPlatform{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 320, "session_github_credentials_install", map[string]any{
		"id": "s-1", "repositories": []string{"session-platform"},
		"permissions": map[string]string{"contents": "write", "pull_requests": "write"},
	})
	if at(t, body, "result", "isError") != false ||
		at(t, body, "result", "structuredContent", "session", "id") != "s-1" ||
		at(t, body, "result", "structuredContent", "expiresAt") != "2026-12-09T15:00:00Z" ||
		at(t, body, "result", "structuredContent", "path") != "active" {
		t.Fatalf("result = %v", at(t, body, "result"))
	}
	want := []githubCredentialsCall{{"s-1", sessionplatform.GitHubCredentialsRequest{
		Repositories: []string{"session-platform"},
		Permissions:  map[string]string{"contents": "write", "pull_requests": "write"},
	}}}
	if !reflect.DeepEqual(fake.githubCalls, want) {
		t.Fatalf("githubCalls = %+v, want %+v", fake.githubCalls, want)
	}
	if len(fake.writeCalls) != 0 || len(fake.createCalls) != 0 {
		t.Fatalf("install touched other endpoints: write=%v create=%v", fake.writeCalls, fake.createCalls)
	}
	if raw, _ := json.Marshal(body); strings.Contains(string(raw), "ghs_") {
		t.Fatalf("result carries a token: %v", body)
	}
}

func TestSessionGitHubCredentialsInstallRefusesArchivedAndMalformed(t *testing.T) {
	fake := &fakeSessionPlatform{getResponse: func(id string) (*sessionplatform.Session, error) {
		return &sessionplatform.Session{ID: id, State: "snapshot"}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 321, "session_github_credentials_install", map[string]any{"id": "s-1"})
	text, _ := at(t, body, "result", "content").([]any)
	if at(t, body, "result", "isError") != true || len(text) == 0 ||
		!strings.Contains(text[0].(map[string]any)["text"].(string), "session_restore") {
		t.Fatalf("archived result = %v", at(t, body, "result"))
	}
	for _, args := range []map[string]any{
		{},
		{"id": "s-1", "repositories": "session-platform"},
		{"id": "s-1", "repositories": []any{1}},
		{"id": "s-1", "permissions": []string{"contents"}},
		{"id": "s-1", "permissions": map[string]any{"contents": 1}},
	} {
		body := callTool(t, app, 322, "session_github_credentials_install", args)
		if _, isRPCError := body["error"]; !isRPCError {
			t.Errorf("%v: want an invalid-params error, got %v", args, body)
		}
	}
	if len(fake.githubCalls) != 0 {
		t.Fatalf("a refused call reached the control plane: %v", fake.githubCalls)
	}
}
