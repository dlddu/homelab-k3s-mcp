package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/pocketaide"
)

const (
	updatePhone = "a0000000000000000000000000000001"
	updateID    = "c0000000000000000000000000000003"
)

type updateHit struct{ method, path, auth, body string }

func updateUpstream(t *testing.T, status int, body string) (http.Handler, *[]updateHit) {
	t.Helper()
	var hits []updateHit
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		hits = append(hits, updateHit{r.Method, r.URL.Path, r.Header.Get("authorization"), string(raw)})
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(upstream.Close)
	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte("sa-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	return pocketAideApp(pocketaide.New(upstream.URL, tokenPath, upstream.Client())), &hits
}

func updateArgs(extra map[string]any) map[string]any {
	args := map[string]any{"installation_id": updatePhone, "version_code": 5, "requester": "채팅 세션"}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

func TestToolsListAdvertisesPocketAideAppUpdateTools(t *testing.T) {
	tools := toolsList(t, pocketAideApp(nil))
	get := findTool(t, tools, "pocket_aide_app_update_get")
	if at(t, get, "annotations", "readOnlyHint") != true || at(t, get, "inputSchema", "additionalProperties") != false {
		t.Fatalf("get = %v", get)
	}
	start := findTool(t, tools, "pocket_aide_app_update_start")
	props := at(t, start, "inputSchema", "properties").(map[string]any)
	if len(props) != 3 || props["installation_id"] == nil || props["version_code"] == nil || props["requester"] == nil {
		t.Fatalf("start properties = %v", props)
	}
	if at(t, start, "annotations", "readOnlyHint") != false || at(t, start, "annotations", "idempotentHint") != true {
		t.Fatalf("start annotations = %v", at(t, start, "annotations"))
	}
}

func TestPocketAideAppUpdateStartReportsAcceptance(t *testing.T) {
	app, hits := updateUpstream(t, http.StatusCreated, `{"created":true,"request":{"id":"`+updateID+`","state":"REQUESTED","current_version":4,"target_version":5}}`)
	body := callTool(t, app, 501, "pocket_aide_app_update_start", updateArgs(nil))
	if at(t, body, "result", "isError") != false ||
		at(t, body, "result", "structuredContent", "created") != true ||
		at(t, body, "result", "structuredContent", "request", "state") != "REQUESTED" {
		t.Fatalf("result = %v", body)
	}
	want := updateHit{http.MethodPost, "/api/external/app-updates", "Bearer sa-token", `{"installation_id":"` + updatePhone + `","version_code":5,"requester":"채팅 세션"}`}
	if len(*hits) != 1 || (*hits)[0] != want {
		t.Fatalf("upstream got %+v, want %+v", *hits, want)
	}
}

func TestPocketAideAppUpdateGetReadsTheOverviewOrOneUpdate(t *testing.T) {
	app, hits := updateUpstream(t, http.StatusOK, `{"state":"INSTALLED","current_version":5}`)
	body := callTool(t, app, 502, "pocket_aide_app_update_get", map[string]any{"update_id": updateID})
	if at(t, body, "result", "structuredContent", "state") != "INSTALLED" ||
		at(t, body, "result", "structuredContent", "current_version") != float64(5) {
		t.Fatalf("result = %v", body)
	}
	callTool(t, app, 503, "pocket_aide_app_update_get", map[string]any{})
	if len(*hits) != 2 || (*hits)[0].path != "/api/external/app-updates/"+updateID || (*hits)[1].path != "/api/external/app-updates" {
		t.Fatalf("upstream got %+v", *hits)
	}
}

func TestPocketAideAppUpdateRefusesBadArgumentsWithoutAsking(t *testing.T) {
	app, hits := updateUpstream(t, http.StatusCreated, `{}`)
	for name, args := range map[string]map[string]any{
		"url":           updateArgs(map[string]any{"url": "https://evil.example/app.apk"}),
		"user":          updateArgs(map[string]any{"user": "bob"}),
		"no device":     {"version_code": 5, "requester": "x"},
		"path as id":    updateArgs(map[string]any{"installation_id": "../approvals"}),
		"no version":    {"installation_id": updatePhone, "requester": "x"},
		"no requester":  updateArgs(map[string]any{"requester": " "}),
		"text version":  updateArgs(map[string]any{"version_code": "latest"}),
		"zero version":  updateArgs(map[string]any{"version_code": 0}),
		"float version": updateArgs(map[string]any{"version_code": 5.5}),
	} {
		body := callTool(t, app, 504, "pocket_aide_app_update_start", args)
		if body["error"] == nil && at(t, body, "result", "isError") != true {
			t.Errorf("%s: accepted: %v", name, body)
		}
	}
	for _, args := range []map[string]any{{"update_id": "../notifications"}, {"update_id": ""}, {"user": "bob"}} {
		body := callTool(t, app, 505, "pocket_aide_app_update_get", args)
		if body["error"] == nil && at(t, body, "result", "isError") != true {
			t.Errorf("get %v: accepted: %v", args, body)
		}
	}
	if len(*hits) != 0 {
		t.Fatalf("upstream got %+v, want nothing", *hits)
	}
}

func TestPocketAideAppUpdateSurfacesRefusals(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{http.StatusUnauthorized, ``, "registered as a caller"},
		{http.StatusNotFound, `404 page not found`, "no app update endpoint"},
		{http.StatusNotFound, `{"error":"not found","code":"not_found"}`, "not_found"},
		{http.StatusConflict, `{"error":"this installation cannot update itself","code":"unsupported_installation"}`, "unsupported_installation"},
		{http.StatusConflict, `{"error":"the release is not newer than the installed version","code":"not_newer"}`, "not_newer"},
		{http.StatusInternalServerError, `{"error":"app update failed"}`, "returned 500"},
	} {
		app, _ := updateUpstream(t, tc.status, tc.body)
		body := callTool(t, app, 506, "pocket_aide_app_update_start", updateArgs(nil))
		text, _ := at(t, body, "result", "content").([]any)[0].(map[string]any)["text"].(string)
		if at(t, body, "result", "isError") != true || !strings.Contains(text, tc.want) {
			t.Errorf("%d %s: %v, want %q", tc.status, tc.body, body["result"], tc.want)
		}
	}
	app := pocketAideApp(pocketaide.NewUnavailable(""))
	for name, args := range map[string]map[string]any{"pocket_aide_app_update_get": {}, "pocket_aide_app_update_start": updateArgs(nil)} {
		body := callTool(t, app, 507, name, args)
		text, _ := at(t, body, "result", "content").([]any)[0].(map[string]any)["text"].(string)
		if at(t, body, "result", "isError") != true || !strings.Contains(text, "unavailable") {
			t.Errorf("%s unconfigured: %v", name, body["result"])
		}
	}
}
