package server_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/awsconfig"
	"github.com/dlddu/homelab-k3s-mcp/internal/github"
	"github.com/dlddu/homelab-k3s-mcp/internal/grafana"
	"github.com/dlddu/homelab-k3s-mcp/internal/k8s"
	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
	"github.com/dlddu/homelab-k3s-mcp/internal/server"
	"github.com/dlddu/homelab-k3s-mcp/internal/sessionplatform"
)

func rpc(t *testing.T, handler http.Handler, payload any) map[string]any {
	t.Helper()
	return bodyJSON(t, serve(handler, jsonRequest("/mcp", payload)))
}

func callTool(t *testing.T, handler http.Handler, id int, name string, args any) map[string]any {
	t.Helper()
	return rpc(t, handler, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "tools/call",
		"params":  map[string]any{"name": name, "arguments": args},
	})
}

func toolsList(t *testing.T, handler http.Handler) []any {
	t.Helper()
	body := rpc(t, handler, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	tools, ok := at(t, body, "result", "tools").([]any)
	if !ok {
		t.Fatalf("tools is not an array")
	}
	return tools
}

func findTool(t *testing.T, tools []any, name string) map[string]any {
	t.Helper()
	for _, x := range tools {
		m := x.(map[string]any)
		if m["name"] == name {
			return m
		}
	}
	t.Fatalf("tool %s not found", name)
	return nil
}

func enumStrings(t *testing.T, v any) []string {
	t.Helper()
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("expected array, got %T", v)
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		out = append(out, x.(string))
	}
	return out
}

func wantStrSlice(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("slice = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("slice = %v, want %v", got, want)
		}
	}
}

func TestInitializeReturnsServerInfo(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := rpc(t, app, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})

	if body["jsonrpc"] != "2.0" {
		t.Fatalf("jsonrpc = %v", body["jsonrpc"])
	}
	if at(t, body, "id") != float64(1) {
		t.Fatalf("id = %v", at(t, body, "id"))
	}
	if at(t, body, "result", "serverInfo", "name") != "homelab-k3s-mcp" {
		t.Fatalf("serverInfo.name = %v", at(t, body, "result", "serverInfo", "name"))
	}
	if _, ok := at(t, body, "result", "capabilities", "tools").(map[string]any); !ok {
		t.Fatalf("capabilities.tools is not an object")
	}
}

func TestToolsListIncludesAllTools(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	want := []string{
		"ping", "api_resources", "resource_list", "resource_get", "resource_watch",
		"resource_create", "resource_update", "resource_patch", "resource_delete",
		"resource_delete_collection",
		"resource_exec", "resource_attach", "resource_port_forward", "resource_proxy",
		"dear_baby_reset_user", "github_app_installation_token",
		"github_commit_status_request",
		"aws_config_get", "grafana_token",
		"opensearch_search", "opensearch_document_put", "opensearch_document_delete",
		"db_query", "db_exec",
		"session_create", "session_list", "session_read", "session_write",
		"session_tool_approvals", "session_tool_approval_decide", "session_delete",
		"session_recover", "session_archive", "session_restore", "session_github_credentials_install",
		"pocket_aide_notification_send", "pocket_aide_chat_presence_get",
		"pocket_aide_chat_diagnostics_get", "pocket_aide_app_update_get",
		"pocket_aide_app_update_start", "drop_token_issue",
		"role_get", "role_session_start",
	}
	if len(tools) != len(want) {
		t.Fatalf("len(tools) = %d, want %d", len(tools), len(want))
	}
	for _, name := range want {
		findTool(t, tools, name)
	}
}

func TestToolsListAdvertisesAnnotations(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)

	ping := findTool(t, tools, "ping")
	if at(t, ping, "annotations", "title") != "Ping" ||
		at(t, ping, "annotations", "readOnlyHint") != true ||
		at(t, ping, "annotations", "idempotentHint") != true ||
		at(t, ping, "annotations", "openWorldHint") != false {
		t.Fatalf("ping annotations = %v", ping["annotations"])
	}

	list := findTool(t, tools, "resource_list")
	if at(t, list, "annotations", "title") != "List Resources" ||
		at(t, list, "annotations", "readOnlyHint") != true {
		t.Fatalf("resource_list annotations = %v", list["annotations"])
	}

	patch := findTool(t, tools, "resource_patch")
	if at(t, patch, "annotations", "title") != "Patch Resource" ||
		at(t, patch, "annotations", "readOnlyHint") != false ||
		at(t, patch, "annotations", "destructiveHint") != true ||
		at(t, patch, "annotations", "idempotentHint") != false {
		t.Fatalf("resource_patch annotations = %v", patch["annotations"])
	}
}

func TestPingToolReturnsPong(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := callTool(t, app, 3, "ping", map[string]any{})
	if at(t, body, "result", "content", 0, "text") != "pong" {
		t.Fatalf("text = %v", at(t, body, "result", "content", 0, "text"))
	}
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
}

func TestUnknownMethodReturnsError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := rpc(t, app, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "does/not/exist"})
	if at(t, body, "error", "code") != float64(-32601) {
		t.Fatalf("error.code = %v", at(t, body, "error", "code"))
	}
}

func TestUnknownToolReturnsError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := rpc(t, app, map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": "tools/call",
		"params": map[string]any{"name": "nonexistent"},
	})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("error.code = %v", at(t, body, "error", "code"))
	}
}

func TestToolsListAdvertisesResourceTools(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)

	api := findTool(t, tools, "api_resources")
	if props := at(t, api, "inputSchema", "properties").(map[string]any); len(props) != 0 {
		t.Fatalf("api_resources takes no arguments, got %v", props)
	}

	list := findTool(t, tools, "resource_list")
	wantStrSlice(t, enumStrings(t, at(t, list, "inputSchema", "required")), "apiVersion", "kind")

	get := findTool(t, tools, "resource_get")
	wantStrSlice(t, enumStrings(t, at(t, get, "inputSchema", "required")), "apiVersion", "kind", "name")
	wantStrSlice(t, enumStrings(t, at(t, get, "inputSchema", "properties", "subresource", "enum")), "log", "scale", "status")

	// AC6's ceiling is advertised as well as enforced: a client that reads the
	// schema should not have to discover the bound by being refused.
	watch := findTool(t, tools, "resource_watch")
	wantStrSlice(t, enumStrings(t, at(t, watch, "inputSchema", "required")), "apiVersion", "kind")
	if got := at(t, watch, "inputSchema", "properties", "watchSeconds", "maximum"); got != float64(k8s.WatchMaxSeconds) {
		t.Fatalf("advertised watchSeconds maximum = %v, want %d", got, k8s.WatchMaxSeconds)
	}
	if at(t, watch, "annotations", "readOnlyHint") != true {
		t.Fatalf("resource_watch annotations = %v, want a read-only tool", watch["annotations"])
	}

	// AC10 rests on an absence, so the advertised schema is asserted for one:
	// a client that is offered a selector will send one, and the refusal that
	// follows is a worse answer than never having advertised it.
	del := findTool(t, tools, "resource_delete")
	wantStrSlice(t, enumStrings(t, at(t, del, "inputSchema", "required")), "apiVersion", "kind", "name", "reason")
	props := at(t, del, "inputSchema", "properties").(map[string]any)
	for _, absent := range []string{"labelSelector", "fieldSelector", "subresource"} {
		if _, ok := props[absent]; ok {
			t.Errorf("resource_delete advertises %q; deleting a selection is the deletecollection verb", absent)
		}
	}

	coll := findTool(t, tools, "resource_delete_collection")
	wantStrSlice(t, enumStrings(t, at(t, coll, "inputSchema", "required")), "apiVersion", "kind", "namespace", "reason")
	collProps := at(t, coll, "inputSchema", "properties").(map[string]any)
	for _, absent := range []string{"name", "subresource"} {
		if _, ok := collProps[absent]; ok {
			t.Errorf("resource_delete_collection advertises %q; deleting one named object is the delete verb", absent)
		}
	}
	for _, present := range []string{"labelSelector", "fieldSelector"} {
		if _, ok := collProps[present]; !ok {
			t.Errorf("resource_delete_collection does not advertise %q, which is how a selection is chosen", present)
		}
	}
}

func TestAPIResourcesDispatchesToService(t *testing.T) {
	fake := &fakeK8s{apiResources: []k8s.APIResource{
		{Group: "", Version: "v1", Kind: "Pod", Name: "pods", Namespaced: true},
		{Group: "apps", Version: "v1", Kind: "Deployment", Name: "deployments", Namespaced: true},
	}}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 20, "api_resources", map[string]any{})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	items := at(t, body, "result", "structuredContent", "items").([]any)
	if len(items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(items))
	}
	if fake.apiResourceCalls != 1 {
		t.Fatalf("apiResourceCalls = %d, want 1", fake.apiResourceCalls)
	}
}

// The assertion is on the query the service received, not on the rows it
// answered with: a handler that accepted the selectors and filtered the answer
// itself would look identical from the outside and would have moved the work
// off the apiserver.
func TestResourceListPassesCoordinateAndSelectors(t *testing.T) {
	fake := &fakeK8s{}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	callTool(t, app, 21, "resource_list", map[string]any{
		"apiVersion":    "networking.k8s.io/v1",
		"kind":          "Ingress",
		"namespace":     "prod",
		"labelSelector": "app=api",
		"fieldSelector": "metadata.name=web",
	})

	if len(fake.listCalls) != 1 {
		t.Fatalf("listCalls = %d, want 1", len(fake.listCalls))
	}
	q := fake.listCalls[0].query
	if q.APIVersion != "networking.k8s.io/v1" || q.Kind != "Ingress" {
		t.Fatalf("coordinate = %s/%s", q.APIVersion, q.Kind)
	}
	if q.Namespace == nil || *q.Namespace != "prod" {
		t.Fatalf("namespace = %v", q.Namespace)
	}
	if q.LabelSelector == nil || *q.LabelSelector != "app=api" ||
		q.FieldSelector == nil || *q.FieldSelector != "metadata.name=web" {
		t.Fatalf("selectors = %v %v", q.LabelSelector, q.FieldSelector)
	}
}

// AC6. The events go back as structured content and the text stays one line
// per change: a window of whole objects rendered into the text is the flooding
// the event ceiling exists to prevent, and it would not show up in a test that
// only counted events.
func TestResourceWatchReturnsEventsWithoutDumpingObjects(t *testing.T) {
	fake := &fakeK8s{}
	fake.watchResponse = func() (*k8s.WatchResult, error) {
		return &k8s.WatchResult{
			Resource:   "deployments",
			Namespaced: true,
			Namespace:  "prod",
			Events: []k8s.WatchEvent{{
				Type: "MODIFIED",
				Object: map[string]any{
					"metadata": map[string]any{
						"name": "api", "namespace": "prod", "resourceVersion": "4816",
					},
					"spec": map[string]any{"replicas": int64(3)},
				},
			}},
		}, nil
	}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 22, "resource_watch", map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment", "namespace": "prod",
		"watchSeconds": 30, "resourceVersion": "4800",
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}

	if len(fake.watchCalls) != 1 {
		t.Fatalf("watchCalls = %d, want 1", len(fake.watchCalls))
	}
	q := fake.watchCalls[0].query
	if q.Seconds != 30 || q.ResourceVersion != "4800" {
		t.Fatalf("window = %ds from rv %q, want 30s from \"4800\"", q.Seconds, q.ResourceVersion)
	}

	events := at(t, body, "result", "structuredContent", "events").([]any)
	if len(events) != 1 {
		t.Fatalf("len(events) = %d, want 1", len(events))
	}
	if at(t, body, "result", "structuredContent", "truncated") != false {
		t.Fatalf("truncated = %v, want false", at(t, body, "result", "structuredContent", "truncated"))
	}

	text := at(t, body, "result", "content").([]any)[0].(map[string]any)["text"].(string)
	for _, want := range []string{"MODIFIED", "prod/api", "rv=4816"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text = %q, want it to mention %q", text, want)
		}
	}
	if strings.Contains(text, "replicas") {
		t.Fatalf("text = %q, want the object body left in structuredContent", text)
	}
}

func TestResourceListWithoutNamespaceSpansAll(t *testing.T) {
	fake := &fakeK8s{}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	callTool(t, app, 22, "resource_list", map[string]any{"apiVersion": "v1", "kind": "Namespace"})
	if fake.listCalls[0].query.Namespace != nil {
		t.Fatalf("namespace = %v, want nil", fake.listCalls[0].query.Namespace)
	}
}

// The negative half carries this test: a renderer that pasted whole objects in
// would still contain every cell the positive assertions look for.
func TestResourceListReturnsTheTable(t *testing.T) {
	fake := &fakeK8s{listResponse: func() (*k8s.ListResult, error) {
		return &k8s.ListResult{
			Resource:   "pods",
			Namespaced: true,
			Columns:    []k8s.ListColumn{{Name: "Name", Type: "string"}, {Name: "Ready", Type: "string"}},
			Rows:       [][]any{{"api-0", "1/1"}, {"api-1", "0/1"}},
		}, nil
	}}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 23, "resource_list", map[string]any{"apiVersion": "v1", "kind": "Pod", "namespace": "default"})
	if at(t, body, "result", "structuredContent", "resource") != "pods" {
		t.Fatalf("resource = %v", at(t, body, "result", "structuredContent", "resource"))
	}
	rows := at(t, body, "result", "structuredContent", "rows").([]any)
	if len(rows) != 2 {
		t.Fatalf("len(rows) = %d, want 2", len(rows))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "NAME") || !strings.Contains(text, "api-0") || !strings.Contains(text, "1/1") {
		t.Fatalf("rendered table = %q", text)
	}
	if strings.Contains(text, "\"metadata\"") {
		t.Fatalf("table rendering leaked whole objects: %q", text)
	}
}

// An over-limit request has to fail. A clamp would pass any assertion phrased
// as "the call went through", and the caller would never learn it saw less.
func TestResourceListLimitDefaultsAndCeiling(t *testing.T) {
	fake := &fakeK8s{}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	callTool(t, app, 24, "resource_list", map[string]any{"apiVersion": "v1", "kind": "Pod"})
	if fake.listCalls[0].query.Limit != 0 {
		t.Fatalf("limit = %d, want the service default", fake.listCalls[0].query.Limit)
	}
	body := callTool(t, app, 25, "resource_list", map[string]any{"apiVersion": "v1", "kind": "Pod"})
	if at(t, body, "result", "structuredContent", "limit") != float64(k8s.ListDefaultLimit) {
		t.Fatalf("reported limit = %v, want %d", at(t, body, "result", "structuredContent", "limit"), k8s.ListDefaultLimit)
	}

	over := callTool(t, app, 26, "resource_list", map[string]any{"apiVersion": "v1", "kind": "Pod", "limit": 501})
	if at(t, over, "error", "code") != float64(-32602) {
		t.Fatalf("limit=501 error = %v, want a rejection rather than a silent clamp", at(t, over, "error"))
	}
}

func TestResourceListReportsTruncation(t *testing.T) {
	remaining := int64(42)
	fake := &fakeK8s{listResponse: func() (*k8s.ListResult, error) {
		return &k8s.ListResult{
			Resource:  "pods",
			Columns:   []k8s.ListColumn{{Name: "Name", Type: "string"}},
			Rows:      [][]any{{"api-0"}},
			Continue:  "eyJ2IjoibWV0YS5rOHMuaW8vdjEi",
			Truncated: true,
			Remaining: &remaining,
		}, nil
	}}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 27, "resource_list", map[string]any{"apiVersion": "v1", "kind": "Pod", "limit": 1})
	if at(t, body, "result", "structuredContent", "truncated") != true {
		t.Fatalf("truncated = %v", at(t, body, "result", "structuredContent", "truncated"))
	}
	if at(t, body, "result", "structuredContent", "continue") != "eyJ2IjoibWV0YS5rOHMuaW8vdjEi" {
		t.Fatalf("continue = %v", at(t, body, "result", "structuredContent", "continue"))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "truncated") {
		t.Fatalf("a cut page must say so in the text an operator reads: %q", text)
	}
}

func TestResourceListPassesContinueToken(t *testing.T) {
	fake := &fakeK8s{}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	callTool(t, app, 28, "resource_list", map[string]any{"apiVersion": "v1", "kind": "Pod", "continue": "token-1"})
	if fake.listCalls[0].query.Continue != "token-1" {
		t.Fatalf("continue = %q", fake.listCalls[0].query.Continue)
	}
}

func TestResourceListRequiresCoordinate(t *testing.T) {
	app := server.App(nil, &fakeK8s{}, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	for _, args := range []map[string]any{{"kind": "Pod"}, {"apiVersion": "v1"}} {
		body := callTool(t, app, 29, "resource_list", args)
		if at(t, body, "error", "code") != float64(-32602) {
			t.Fatalf("%v error = %v", args, at(t, body, "error"))
		}
	}
}

func TestResourceGetRequiresNameAndSaysWhere(t *testing.T) {
	app := server.App(nil, &fakeK8s{}, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := callTool(t, app, 30, "resource_get", map[string]any{"apiVersion": "v1", "kind": "Pod", "namespace": "default"})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("error = %v", at(t, body, "error"))
	}
	msg, _ := at(t, body, "error", "message").(string)
	if !strings.Contains(msg, "resource_list") {
		t.Fatalf("message = %q, want it to point at resource_list", msg)
	}
}

func TestResourceGetReturnsTheObject(t *testing.T) {
	fake := &fakeK8s{getResponse: func() (*k8s.ResourceResult, error) {
		return &k8s.ResourceResult{
			Resource:  "pods",
			Namespace: "default",
			Object: map[string]any{
				"apiVersion": "v1",
				"kind":       "Pod",
				"metadata":   map[string]any{"name": "api-0"},
				"status":     map[string]any{"phase": "Running"},
			},
		}, nil
	}}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 31, "resource_get", map[string]any{"apiVersion": "v1", "kind": "Pod", "namespace": "default", "name": "api-0"})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if at(t, body, "result", "structuredContent", "object", "status", "phase") != "Running" {
		t.Fatalf("object = %v", at(t, body, "result", "structuredContent", "object"))
	}
	if fake.getCalls[0].ref.Name != "api-0" || fake.getCalls[0].ref.Subresource != "" {
		t.Fatalf("ref = %+v", fake.getCalls[0].ref)
	}
}

func TestResourceGetLogSubresourceCarriesLogOptions(t *testing.T) {
	fake := &fakeK8s{getResponse: func() (*k8s.ResourceResult, error) {
		return &k8s.ResourceResult{Resource: "pods/log", Namespace: "default", Text: "hello\n"}, nil
	}}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 32, "resource_get", map[string]any{
		"apiVersion": "v1", "kind": "Pod", "namespace": "default", "name": "api-0",
		"subresource": "log", "container": "server", "tailLines": 10,
		"previous": true, "timestamps": true, "sinceSeconds": 60,
	})
	if text, _ := at(t, body, "result", "content", 0, "text").(string); text != "hello\n" {
		t.Fatalf("text = %q", text)
	}
	ref := fake.getCalls[0].ref
	if ref.Subresource != "log" {
		t.Fatalf("subresource = %q", ref.Subresource)
	}
	if ref.Log.Container == nil || *ref.Log.Container != "server" {
		t.Fatalf("container = %v", ref.Log.Container)
	}
	if ref.Log.TailLines == nil || *ref.Log.TailLines != 10 {
		t.Fatalf("tailLines = %v", ref.Log.TailLines)
	}
	if !ref.Log.Previous || !ref.Log.Timestamps {
		t.Fatalf("previous/timestamps = %v/%v", ref.Log.Previous, ref.Log.Timestamps)
	}
	if ref.Log.SinceSeconds == nil || *ref.Log.SinceSeconds != 60 {
		t.Fatalf("sinceSeconds = %v", ref.Log.SinceSeconds)
	}
}

func TestResourceGetLogDefaultsTailLines(t *testing.T) {
	fake := &fakeK8s{getResponse: func() (*k8s.ResourceResult, error) {
		return &k8s.ResourceResult{Resource: "pods/log", Text: ""}, nil
	}}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 33, "resource_get", map[string]any{
		"apiVersion": "v1", "kind": "Pod", "namespace": "default", "name": "api-0", "subresource": "log",
	})
	if ref := fake.getCalls[0].ref; ref.Log.TailLines == nil || *ref.Log.TailLines != 200 {
		t.Fatalf("tailLines = %v, want the documented default of 200", ref.Log.TailLines)
	}
	if text, _ := at(t, body, "result", "content", 0, "text").(string); text != "(no output)" {
		t.Fatalf("empty log text = %q", text)
	}
}

func TestResourceGetRejectsTailLinesOverMax(t *testing.T) {
	app := server.App(nil, &fakeK8s{}, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := callTool(t, app, 34, "resource_get", map[string]any{
		"apiVersion": "v1", "kind": "Pod", "namespace": "default", "name": "api-0",
		"subresource": "log", "tailLines": 5001,
	})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("error = %v, want a rejection rather than a clamp", at(t, body, "error"))
	}
}

func TestResourceGetRejectsUnknownSubresourceAndStrayLogArgs(t *testing.T) {
	app := server.App(nil, &fakeK8s{}, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 35, "resource_get", map[string]any{
		"apiVersion": "v1", "kind": "Pod", "namespace": "default", "name": "api-0", "subresource": "exec",
	})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("subresource=exec error = %v", at(t, body, "error"))
	}

	stray := callTool(t, app, 36, "resource_get", map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap", "namespace": "default", "name": "app", "tailLines": 10,
	})
	if at(t, stray, "error", "code") != float64(-32602) {
		t.Fatalf("stray log argument error = %v", at(t, stray, "error"))
	}
}

// A cluster-side failure is the tool's answer (isError) rather than a JSON-RPC
// error: the transport layer is for malformed calls, and conflating the two leaves
// a caller retrying a request that was never going to work.
func TestResourceToolsSurfaceK8sErrorsAsToolErrors(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	for _, call := range []struct {
		id   int
		name string
		args map[string]any
	}{
		{40, "api_resources", map[string]any{}},
		{41, "resource_list", map[string]any{"apiVersion": "v1", "kind": "Pod"}},
		{42, "resource_get", map[string]any{"apiVersion": "v1", "kind": "Pod", "namespace": "default", "name": "api-0"}},
	} {
		body := callTool(t, app, call.id, call.name, call.args)
		if at(t, body, "result", "isError") != true {
			t.Fatalf("%s isError = %v", call.name, at(t, body, "result", "isError"))
		}
		text, _ := at(t, body, "result", "content", 0, "text").(string)
		if !strings.Contains(text, "kubernetes") {
			t.Fatalf("%s text = %q", call.name, text)
		}
	}
}

// resource_update inherits the idempotent-destructive slot workload_scale used
// to hold: resource_patch next door is destructive but *not* idempotent, so
// without this case no tool asserts that the pair can be both, and a successor
// that quietly dropped idempotentHint would still pass.
func TestToolsListAdvertisesUpdateAnnotations(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	update := findTool(t, tools, "resource_update")
	if at(t, update, "annotations", "title") != "Update Resource" ||
		at(t, update, "annotations", "destructiveHint") != true ||
		at(t, update, "annotations", "idempotentHint") != true {
		t.Fatalf("resource_update annotations = %v", update["annotations"])
	}
}

func TestToolsListAdvertisesDearBabyReset(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	reset := findTool(t, tools, "dear_baby_reset_user")
	required := enumStrings(t, at(t, reset, "inputSchema", "required"))
	if !contains(required, "namespace") || !contains(required, "email") {
		t.Fatalf("required = %v", required)
	}
	if at(t, reset, "annotations", "title") != "Reset dear-baby User" ||
		at(t, reset, "annotations", "destructiveHint") != true ||
		at(t, reset, "annotations", "idempotentHint") != true {
		t.Fatalf("annotations = %v", reset["annotations"])
	}
}

func TestDearBabyResetDispatchesWithDefaults(t *testing.T) {
	fake := &fakeK8s{execResponse: func() (*k8s.ExecOutcome, error) {
		code := int32(0)
		return &k8s.ExecOutcome{
			Pod:      "dear-baby-7d9c9f6b8b-xyz",
			Stdout:   "reset user for user@example.com\n",
			ExitCode: &code,
			Success:  true,
		}, nil
	}}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 60, "dear_baby_reset_user", map[string]any{
		"namespace": "dear-baby", "email": "user@example.com",
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	sc := at(t, body, "result", "structuredContent").(map[string]any)
	if sc["selector"] != "app=dear-baby" || sc["container"] != "backend" ||
		sc["pod"] != "dear-baby-7d9c9f6b8b-xyz" || sc["exitCode"] != float64(0) || sc["success"] != true {
		t.Fatalf("structuredContent = %v", sc)
	}
	if !strings.Contains(sc["stdout"].(string), "reset user") {
		t.Fatalf("stdout = %v", sc["stdout"])
	}
	if len(fake.execCalls) != 1 {
		t.Fatalf("execCalls = %+v", fake.execCalls)
	}
	c := fake.execCalls[0]
	if c.namespace != "dear-baby" || c.selector != "app=dear-baby" || c.container == nil || *c.container != "backend" {
		t.Fatalf("execCall = %+v", c)
	}
	if len(c.command) != 2 || c.command[0] != "/reset-user" || c.command[1] != "user@example.com" {
		t.Fatalf("command = %v", c.command)
	}
}

func TestDearBabyResetHonoursOverrides(t *testing.T) {
	fake := &fakeK8s{}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 61, "dear_baby_reset_user", map[string]any{
		"namespace": "staging", "email": "qa@example.com",
		"selector": "app=dear-baby,track=canary", "container": "api",
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	c := fake.execCalls[0]
	if c.namespace != "staging" || c.selector != "app=dear-baby,track=canary" || *c.container != "api" {
		t.Fatalf("execCall = %+v", c)
	}
}

func TestDearBabyResetReportsNonZeroExit(t *testing.T) {
	fake := &fakeK8s{execResponse: func() (*k8s.ExecOutcome, error) {
		code := int32(1)
		return &k8s.ExecOutcome{
			Pod:      "dear-baby-1",
			Stderr:   "no user found with email \"missing@example.com\"\n",
			ExitCode: &code,
			Success:  false,
		}, nil
	}}
	app := server.App(nil, fake, unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 62, "dear_baby_reset_user", map[string]any{
		"namespace": "dear-baby", "email": "missing@example.com",
	})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	sc := at(t, body, "result", "structuredContent").(map[string]any)
	if sc["success"] != false || sc["exitCode"] != float64(1) {
		t.Fatalf("structuredContent = %v", sc)
	}
	if !strings.Contains(sc["stderr"].(string), "no user found") {
		t.Fatalf("stderr = %v", sc["stderr"])
	}
}

func TestDearBabyResetRequiresNamespaceAndEmail(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := callTool(t, app, 63, "dear_baby_reset_user", map[string]any{"email": "user@example.com"})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("error.code = %v", at(t, body, "error", "code"))
	}
}

func TestToolsListAdvertisesGitHubToken(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	token := findTool(t, tools, "github_app_installation_token")
	props := at(t, token, "inputSchema", "properties").(map[string]any)
	if _, ok := props["installation_id"]; ok {
		t.Fatalf("should not expose installation_id")
	}
	if _, ok := props["repositories"]; !ok {
		t.Fatalf("missing repositories")
	}
	if _, ok := props["permissions"]; !ok {
		t.Fatalf("missing permissions")
	}
	if at(t, token, "annotations", "title") != "GitHub App Installation Token" ||
		at(t, token, "annotations", "openWorldHint") != true {
		t.Fatalf("annotations = %v", token["annotations"])
	}
}

func TestGitHubTokenDispatchesWithDefaults(t *testing.T) {
	fake := &fakeGitHub{response: func() (*github.InstallationToken, error) {
		return &github.InstallationToken{
			Token:               "ghs_short_lived",
			ExpiresAt:           "2026-05-07T01:00:00Z",
			Permissions:         map[string]any{"contents": "read", "metadata": "read"},
			RepositorySelection: "all",
		}, nil
	}}
	app := server.App(nil, unavailableK8s(), fake, unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 71, "github_app_installation_token", map[string]any{})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if at(t, body, "result", "structuredContent") != nil {
		t.Fatalf("structuredContent should be null")
	}
	resource := at(t, body, "result", "content", 0).(map[string]any)
	if resource["type"] != "resource" {
		t.Fatalf("type = %v", resource["type"])
	}
	if at(t, resource, "resource", "mimeType") != "text/plain" {
		t.Fatalf("mimeType = %v", at(t, resource, "resource", "mimeType"))
	}
	uri := at(t, resource, "resource", "uri").(string)
	if !strings.HasSuffix(uri, ".env") {
		t.Fatalf("uri = %q", uri)
	}
	text := at(t, resource, "resource", "text").(string)
	for _, want := range []string{
		"GITHUB_TOKEN=ghs_short_lived", "# Expires at: 2026-05-07T01:00:00Z",
		"# Repository selection: all", "contents=read", "metadata=read",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("text missing %q:\n%s", want, text)
		}
	}
	if len(fake.calls) != 1 || fake.calls[0].repositories != nil || fake.calls[0].permissions != nil {
		t.Fatalf("calls = %+v", fake.calls)
	}
}

func TestGitHubTokenPassesThroughScope(t *testing.T) {
	fake := &fakeGitHub{}
	app := server.App(nil, unavailableK8s(), fake, unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 72, "github_app_installation_token", map[string]any{
		"repositories": []any{"homelab-k3s-mcp", "infra"},
		"permissions":  map[string]any{"contents": "read", "pull_requests": "write"},
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	c := fake.calls[0]
	if len(c.repositories) != 2 || c.repositories[0] != "homelab-k3s-mcp" || c.repositories[1] != "infra" {
		t.Fatalf("repositories = %v", c.repositories)
	}
	if c.permissions["contents"] != "read" || c.permissions["pull_requests"] != "write" {
		t.Fatalf("permissions = %v", c.permissions)
	}
}

func TestGitHubTokenWithoutArgumentsField(t *testing.T) {
	fake := &fakeGitHub{}
	app := server.App(nil, unavailableK8s(), fake, unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := rpc(t, app, map[string]any{
		"jsonrpc": "2.0", "id": 73, "method": "tools/call",
		"params": map[string]any{"name": "github_app_installation_token"},
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if len(fake.calls) != 1 {
		t.Fatalf("calls = %d", len(fake.calls))
	}
}

func TestGitHubTokenUnavailableReturnsToolError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := callTool(t, app, 74, "github_app_installation_token", map[string]any{})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "github app") {
		t.Fatalf("text = %q", text)
	}
}

func TestGitHubTokenRejectsNonArrayRepositories(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := callTool(t, app, 75, "github_app_installation_token", map[string]any{"repositories": "not-a-list"})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("error.code = %v", at(t, body, "error", "code"))
	}
}

func TestToolsListAdvertisesAWSConfig(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	cfg := findTool(t, tools, "aws_config_get")
	props := at(t, cfg, "inputSchema", "properties").(map[string]any)
	if len(props) != 0 {
		t.Fatalf("properties should be empty, got %v", props)
	}
	if at(t, cfg, "annotations", "title") != "Get AWS Config File" ||
		at(t, cfg, "annotations", "readOnlyHint") != true ||
		at(t, cfg, "annotations", "idempotentHint") != true ||
		at(t, cfg, "annotations", "openWorldHint") != true {
		t.Fatalf("aws_config_get annotations = %v", cfg["annotations"])
	}
}

func TestAWSConfigGetDispatchesToService(t *testing.T) {
	fake := &fakeAWS{response: func() (*awsconfig.Object, error) {
		return &awsconfig.Object{
			Bucket:       "homelab-config",
			Key:          "aws/config",
			Content:      "[default]\nregion = ap-northeast-2\n",
			ContentType:  "text/plain",
			ETag:         "abc123",
			LastModified: "2026-05-10T12:00:00Z",
			Size:         32,
		}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), fake, unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 100, "aws_config_get", map[string]any{})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	sc := at(t, body, "result", "structuredContent").(map[string]any)
	if sc["bucket"] != "homelab-config" || sc["key"] != "aws/config" ||
		sc["contentType"] != "text/plain" || sc["etag"] != "abc123" ||
		sc["lastModified"] != "2026-05-10T12:00:00Z" || sc["size"] != float64(32) {
		t.Fatalf("structuredContent = %v", sc)
	}
	if at(t, body, "result", "content", 0, "text") != "[default]\nregion = ap-northeast-2\n" {
		t.Fatalf("text = %v", at(t, body, "result", "content", 0, "text"))
	}
	if fake.calls != 1 {
		t.Fatalf("calls = %d, want 1", fake.calls)
	}
}

func TestAWSConfigGetEmptyObjectPlaceholder(t *testing.T) {
	fake := &fakeAWS{response: func() (*awsconfig.Object, error) {
		return &awsconfig.Object{Bucket: "homelab-config", Key: "aws/config", Content: ""}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), fake, unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 101, "aws_config_get", map[string]any{})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if at(t, body, "result", "content", 0, "text") != "(empty object)" {
		t.Fatalf("text = %v", at(t, body, "result", "content", 0, "text"))
	}
	if at(t, body, "result", "structuredContent", "content") != "" {
		t.Fatalf("content = %v", at(t, body, "result", "structuredContent", "content"))
	}
}

func TestAWSConfigGetUnavailableReturnsToolError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := callTool(t, app, 102, "aws_config_get", map[string]any{})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "aws config") {
		t.Fatalf("text = %q", text)
	}
}

func TestToolsListAdvertisesGrafanaToken(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	token := findTool(t, tools, "grafana_token")
	props := at(t, token, "inputSchema", "properties").(map[string]any)
	if len(props) != 0 {
		t.Fatalf("properties should be empty, got %v", props)
	}
	if at(t, token, "annotations", "title") != "Grafana Cloud Read Token" ||
		at(t, token, "annotations", "readOnlyHint") != false ||
		at(t, token, "annotations", "openWorldHint") != true {
		t.Fatalf("annotations = %v", token["annotations"])
	}
}

func TestGrafanaTokenDispatchesEnvResource(t *testing.T) {
	fake := &fakeGrafana{response: func() (*grafana.Credentials, error) {
		return &grafana.Credentials{
			Token:       "glc_short_lived",
			ExpiresAt:   "2026-05-27T01:00:00Z",
			MetricsURL:  "https://prometheus-prod-99.grafana.net/api/prom",
			MetricsUser: "123456",
			LogsURL:     "https://logs-prod-99.grafana.net",
			LogsUser:    "654321",
			TracesURL:   "https://tempo-prod-99.grafana.net",
			TracesUser:  "777777",
		}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), fake, unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 110, "grafana_token", map[string]any{})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if at(t, body, "result", "structuredContent") != nil {
		t.Fatalf("structuredContent should be null")
	}
	resource := at(t, body, "result", "content", 0).(map[string]any)
	if resource["type"] != "resource" {
		t.Fatalf("type = %v", resource["type"])
	}
	if at(t, resource, "resource", "mimeType") != "text/plain" {
		t.Fatalf("mimeType = %v", at(t, resource, "resource", "mimeType"))
	}
	uri := at(t, resource, "resource", "uri").(string)
	if !strings.HasSuffix(uri, ".env") {
		t.Fatalf("uri = %q", uri)
	}
	text := at(t, resource, "resource", "text").(string)
	for _, want := range []string{
		"# token expires 2026-05-27T01:00:00Z",
		"GRAFANA_METRICS_URL=https://prometheus-prod-99.grafana.net/api/prom",
		"GRAFANA_METRICS_USER=123456",
		"GRAFANA_LOGS_URL=https://logs-prod-99.grafana.net",
		"GRAFANA_LOGS_USER=654321",
		"GRAFANA_TRACES_URL=https://tempo-prod-99.grafana.net",
		"GRAFANA_TRACES_USER=777777",
		"GRAFANA_TOKEN=glc_short_lived",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("text missing %q:\n%s", want, text)
		}
	}
	if fake.calls != 1 {
		t.Fatalf("calls = %d, want 1", fake.calls)
	}
}

func TestGrafanaTokenWithoutArgumentsField(t *testing.T) {
	fake := &fakeGrafana{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), fake, unavailableOpenSearch(), unavailableSessionPlatform())
	body := rpc(t, app, map[string]any{
		"jsonrpc": "2.0", "id": 111, "method": "tools/call",
		"params": map[string]any{"name": "grafana_token"},
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if fake.calls != 1 {
		t.Fatalf("calls = %d", fake.calls)
	}
}

func TestGrafanaTokenUnavailableReturnsToolError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := callTool(t, app, 112, "grafana_token", map[string]any{})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "grafana") {
		t.Fatalf("text = %q", text)
	}
}

func TestToolsListAdvertisesOpenSearchSearch(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	search := findTool(t, tools, "opensearch_search")
	required := at(t, search, "inputSchema", "required").([]any)
	if len(required) != 1 || required[0] != "query" {
		t.Fatalf("required = %v", required)
	}
	if at(t, search, "inputSchema", "properties", "size", "maximum") != float64(50) {
		t.Fatalf("size.maximum = %v", at(t, search, "inputSchema", "properties", "size", "maximum"))
	}
	if at(t, search, "annotations", "title") != "Search OpenSearch" ||
		at(t, search, "annotations", "readOnlyHint") != true ||
		at(t, search, "annotations", "idempotentHint") != true ||
		at(t, search, "annotations", "openWorldHint") != true {
		t.Fatalf("opensearch_search annotations = %v", search["annotations"])
	}
}

func TestToolsListAdvertisesOpenSearchDocumentPut(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	put := findTool(t, tools, "opensearch_document_put")
	wantStrSlice(t, enumStrings(t, at(t, put, "inputSchema", "required")), "index", "document")
	if at(t, put, "annotations", "title") != "Put OpenSearch Document" ||
		at(t, put, "annotations", "readOnlyHint") != false ||
		at(t, put, "annotations", "destructiveHint") != true ||
		at(t, put, "annotations", "idempotentHint") != false ||
		at(t, put, "annotations", "openWorldHint") != true {
		t.Fatalf("opensearch_document_put annotations = %v", put["annotations"])
	}
}

func TestToolsListAdvertisesOpenSearchDocumentDelete(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	del := findTool(t, tools, "opensearch_document_delete")
	wantStrSlice(t, enumStrings(t, at(t, del, "inputSchema", "required")), "index", "id")
	if at(t, del, "annotations", "title") != "Delete OpenSearch Document" ||
		at(t, del, "annotations", "readOnlyHint") != false ||
		at(t, del, "annotations", "destructiveHint") != true ||
		at(t, del, "annotations", "idempotentHint") != true ||
		at(t, del, "annotations", "openWorldHint") != true {
		t.Fatalf("opensearch_document_delete annotations = %v", del["annotations"])
	}
}

func TestOpenSearchSearchDispatchesToService(t *testing.T) {
	score := 1.5
	fake := &fakeOpenSearch{searchResponse: func() (*opensearch.SearchResult, error) {
		return &opensearch.SearchResult{
			Total: 1,
			Hits: []opensearch.Hit{
				{Index: "runbooks", ID: "r1", Score: &score, Source: json.RawMessage(`{"title":"etcd backup"}`)},
			},
		}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), fake, unavailableSessionPlatform())

	body := callTool(t, app, 120, "opensearch_search", map[string]any{
		"query": "etcd backup",
		"index": "runbooks",
		"size":  25,
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	c := fake.searchCalls[0]
	if c.query != "etcd backup" || c.index == nil || *c.index != "runbooks" || c.size == nil || *c.size != 25 {
		t.Fatalf("call = %+v", c)
	}
	sc := at(t, body, "result", "structuredContent").(map[string]any)
	if sc["query"] != "etcd backup" || sc["index"] != "runbooks" || sc["total"] != float64(1) {
		t.Fatalf("structuredContent = %v", sc)
	}
	hit := at(t, sc, "hits", 0).(map[string]any)
	if hit["index"] != "runbooks" || hit["id"] != "r1" || hit["score"] != float64(1.5) {
		t.Fatalf("hit = %v", hit)
	}
	if at(t, hit, "source", "title") != "etcd backup" {
		t.Fatalf("source = %v", hit["source"])
	}
}

func TestOpenSearchSearchDefaultsIndexAndSize(t *testing.T) {
	fake := &fakeOpenSearch{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), fake, unavailableSessionPlatform())

	body := callTool(t, app, 121, "opensearch_search", map[string]any{"query": "anything"})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	c := fake.searchCalls[0]
	if c.index != nil || c.size != nil {
		t.Fatalf("call = %+v (index and size should pass through as nil)", c)
	}
}

func TestOpenSearchSearchRequiresQuery(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	body := callTool(t, app, 122, "opensearch_search", map[string]any{"index": "runbooks"})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("error.code = %v", at(t, body, "error", "code"))
	}
}

func TestOpenSearchSearchServiceErrorIsToolError(t *testing.T) {
	fake := &fakeOpenSearch{searchResponse: func() (*opensearch.SearchResult, error) {
		return nil, errors.New("opensearch error: size must be <= 50, got 51")
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), fake, unavailableSessionPlatform())

	body := callTool(t, app, 123, "opensearch_search", map[string]any{"query": "q", "size": 51})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "size must be <= 50") {
		t.Fatalf("text = %q", text)
	}
}

func TestOpenSearchDocumentPutDispatchesToService(t *testing.T) {
	fake := &fakeOpenSearch{putResponse: func() (*opensearch.PutResult, error) {
		return &opensearch.PutResult{Index: "notes", ID: "n1", Result: "updated"}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), fake, unavailableSessionPlatform())

	body := callTool(t, app, 130, "opensearch_document_put", map[string]any{
		"index":    "notes",
		"id":       "n1",
		"document": map[string]any{"title": "hello", "count": 3},
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	c := fake.putCalls[0]
	if c.index != "notes" || c.id == nil || *c.id != "n1" {
		t.Fatalf("call = %+v", c)
	}
	if c.document["title"] != "hello" {
		t.Fatalf("document = %v", c.document)
	}
	sc := at(t, body, "result", "structuredContent").(map[string]any)
	if sc["index"] != "notes" || sc["id"] != "n1" || sc["result"] != "updated" {
		t.Fatalf("structuredContent = %v", sc)
	}
}

func TestOpenSearchDocumentPutWithoutID(t *testing.T) {
	fake := &fakeOpenSearch{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), fake, unavailableSessionPlatform())

	body := callTool(t, app, 131, "opensearch_document_put", map[string]any{
		"index":    "notes",
		"document": map[string]any{"title": "hello"},
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if fake.putCalls[0].id != nil {
		t.Fatalf("id = %v, want nil", *fake.putCalls[0].id)
	}
	if at(t, body, "result", "structuredContent", "result") != "created" {
		t.Fatalf("result = %v", at(t, body, "result", "structuredContent", "result"))
	}
}

func TestOpenSearchDocumentPutValidatesArguments(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 132, "opensearch_document_put", map[string]any{"document": map[string]any{}})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("missing index: error.code = %v", at(t, body, "error", "code"))
	}
	body = callTool(t, app, 133, "opensearch_document_put", map[string]any{"index": "notes"})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("missing document: error.code = %v", at(t, body, "error", "code"))
	}
	body = callTool(t, app, 134, "opensearch_document_put", map[string]any{"index": "notes", "document": "not-an-object"})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("non-object document: error.code = %v", at(t, body, "error", "code"))
	}
}

func TestOpenSearchDocumentDeleteDispatchesToService(t *testing.T) {
	fake := &fakeOpenSearch{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), fake, unavailableSessionPlatform())

	body := callTool(t, app, 140, "opensearch_document_delete", map[string]any{"index": "notes", "id": "n1"})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	c := fake.deleteCalls[0]
	if c.index != "notes" || c.id != "n1" {
		t.Fatalf("call = %+v", c)
	}
	sc := at(t, body, "result", "structuredContent").(map[string]any)
	if sc["index"] != "notes" || sc["id"] != "n1" || sc["result"] != "deleted" {
		t.Fatalf("structuredContent = %v", sc)
	}
}

func TestOpenSearchDocumentDeleteReportsNotFound(t *testing.T) {
	fake := &fakeOpenSearch{deleteResponse: func() (*opensearch.DeleteResult, error) {
		return &opensearch.DeleteResult{Index: "notes", ID: "ghost", Result: "not_found"}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), fake, unavailableSessionPlatform())

	body := callTool(t, app, 141, "opensearch_document_delete", map[string]any{"index": "notes", "id": "ghost"})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if at(t, body, "result", "structuredContent", "result") != "not_found" {
		t.Fatalf("result = %v", at(t, body, "result", "structuredContent", "result"))
	}
}

func TestOpenSearchDocumentDeleteRequiresIndexAndID(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 142, "opensearch_document_delete", map[string]any{"id": "n1"})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("missing index: error.code = %v", at(t, body, "error", "code"))
	}
	body = callTool(t, app, 143, "opensearch_document_delete", map[string]any{"index": "notes"})
	if at(t, body, "error", "code") != float64(-32602) {
		t.Fatalf("missing id: error.code = %v", at(t, body, "error", "code"))
	}
}

func TestOpenSearchUnavailableReturnsToolError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	for id, call := range map[int]struct {
		name string
		args map[string]any
	}{
		150: {"opensearch_search", map[string]any{"query": "q"}},
		151: {"opensearch_document_put", map[string]any{"index": "notes", "document": map[string]any{}}},
		152: {"opensearch_document_delete", map[string]any{"index": "notes", "id": "n1"}},
	} {
		body := callTool(t, app, id, call.name, call.args)
		if at(t, body, "result", "isError") != true {
			t.Fatalf("%s: isError = %v", call.name, at(t, body, "result", "isError"))
		}
		text, _ := at(t, body, "result", "content", 0, "text").(string)
		if !strings.Contains(text, "opensearch") {
			t.Fatalf("%s: text = %q", call.name, text)
		}
	}
}

func TestToolsListAdvertisesSessionList(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	list := findTool(t, tools, "session_list")
	props := at(t, list, "inputSchema", "properties").(map[string]any)
	if len(props) != 0 {
		t.Fatalf("properties should be empty, got %v", props)
	}
	if at(t, list, "annotations", "title") != "List Sessions" ||
		at(t, list, "annotations", "readOnlyHint") != true ||
		at(t, list, "annotations", "destructiveHint") != false ||
		at(t, list, "annotations", "idempotentHint") != true ||
		at(t, list, "annotations", "openWorldHint") != true {
		t.Fatalf("annotations = %v", list["annotations"])
	}
}

func TestSessionListEnumeratesSessions(t *testing.T) {
	fake := &fakeSessionPlatform{listResponse: func() ([]sessionplatform.Session, error) {
		return []sessionplatform.Session{
			{
				ID: "s-1", Name: "live shell", WorkloadType: "shell", State: "active",
				Pod: "session-s-1", CreatedAt: "2026-09-01T00:00:00Z", LastAccess: "2026-09-03T11:00:00Z",
			},
			{
				ID: "s-2", Name: "parked agent", WorkloadType: "claude-code", State: "snapshot",
				CreatedAt: "2026-08-30T09:30:00Z", LastAccess: "2026-09-02T18:45:00Z",
			},
		}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 160, "session_list", map[string]any{})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	sessions, ok := at(t, body, "result", "structuredContent", "sessions").([]any)
	if !ok {
		t.Fatalf("sessions is not an array: %v", at(t, body, "result", "structuredContent"))
	}
	if len(sessions) != 2 {
		t.Fatalf("len(sessions) = %d, want 2", len(sessions))
	}

	live := sessions[0].(map[string]any)
	if live["id"] != "s-1" || live["name"] != "live shell" || live["workloadType"] != "shell" ||
		live["state"] != "active" || live["pod"] != "session-s-1" ||
		live["createdAt"] != "2026-09-01T00:00:00Z" || live["lastAccess"] != "2026-09-03T11:00:00Z" {
		t.Fatalf("sessions[0] = %v", live)
	}

	parked := sessions[1].(map[string]any)
	if parked["id"] != "s-2" || parked["state"] != "snapshot" || parked["workloadType"] != "claude-code" {
		t.Fatalf("sessions[1] = %v", parked)
	}
	if _, present := parked["pod"]; present {
		t.Fatalf("sessions[1] should omit pod, got %v", parked["pod"])
	}

	if fake.listCalls != 1 {
		t.Fatalf("listCalls = %d, want 1", fake.listCalls)
	}
}

func TestSessionListEmptyInventoryIsNotAnError(t *testing.T) {
	fake := &fakeSessionPlatform{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 161, "session_list", map[string]any{})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	sessions, ok := at(t, body, "result", "structuredContent", "sessions").([]any)
	if !ok || len(sessions) != 0 {
		t.Fatalf("sessions = %v, want an empty array", at(t, body, "result", "structuredContent", "sessions"))
	}
}

func TestToolsListAdvertisesSessionRead(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	read := findTool(t, tools, "session_read")

	props := at(t, read, "inputSchema", "properties").(map[string]any)
	if _, ok := props["id"]; !ok {
		t.Fatalf("inputSchema is missing id: %v", props)
	}
	if _, ok := props["offset"]; !ok {
		t.Fatalf("inputSchema is missing offset: %v", props)
	}
	required, _ := at(t, read, "inputSchema", "required").([]any)
	if len(required) != 1 || required[0] != "id" {
		t.Fatalf("required = %v, want [id]: offset defaults to 0", required)
	}

	if at(t, read, "annotations", "title") != "Read Session Output" ||
		at(t, read, "annotations", "readOnlyHint") != false ||
		at(t, read, "annotations", "destructiveHint") != false ||
		at(t, read, "annotations", "idempotentHint") != true ||
		at(t, read, "annotations", "openWorldHint") != true {
		t.Fatalf("annotations = %v", read["annotations"])
	}
}

func TestSessionReadReturnsPayloadCursorAndBranch(t *testing.T) {
	fake := &fakeSessionPlatform{readResponse: func(id string, offset int64) (*sessionplatform.ReadResult, error) {
		return &sessionplatform.ReadResult{
			Session: sessionplatform.Session{
				ID: id, Name: "parked agent", WorkloadType: "claude-code", State: "active",
				Pod: "session-" + id, CreatedAt: "2026-08-30T09:30:00Z",
				LastAccess: "2026-09-04T00:00:00Z",
			},
			Path: "idle->active->read",
			// An absolute cursor, not len(payload): the two differ here on purpose.
			Payload:    "parked output\n",
			NextOffset: 1024,
		}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 170, "session_read", map[string]any{"id": "s-2", "offset": 0})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if at(t, body, "result", "structuredContent", "payload") != "parked output\n" {
		t.Fatalf("payload = %v", at(t, body, "result", "structuredContent", "payload"))
	}
	if fmt.Sprint(at(t, body, "result", "structuredContent", "nextOffset")) != "1024" {
		t.Fatalf("nextOffset = %v, want the server-issued cursor passed through verbatim",
			at(t, body, "result", "structuredContent", "nextOffset"))
	}
	if at(t, body, "result", "structuredContent", "path") != "idle->active->read" {
		t.Fatalf("path = %v", at(t, body, "result", "structuredContent", "path"))
	}
	if at(t, body, "result", "structuredContent", "session", "state") != "active" {
		t.Fatalf("session.state = %v", at(t, body, "result", "structuredContent", "session", "state"))
	}
	if at(t, body, "result", "structuredContent", "session", "pod") != "session-s-2" {
		t.Fatalf("session.pod = %v", at(t, body, "result", "structuredContent", "session", "pod"))
	}

	if len(fake.readCalls) != 1 || fake.readCalls[0].id != "s-2" || fake.readCalls[0].offset != 0 {
		t.Fatalf("readCalls = %+v, want one read of s-2 at offset 0", fake.readCalls)
	}
}

func TestSessionReadOffsetDefaultsToZero(t *testing.T) {
	fake := &fakeSessionPlatform{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 171, "session_read", map[string]any{"id": "s-1"})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if len(fake.readCalls) != 1 || fake.readCalls[0].offset != 0 {
		t.Fatalf("readCalls = %+v, want offset 0", fake.readCalls)
	}
}

func TestSessionReadRejectsBadArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{name: "missing id", args: map[string]any{"offset": 0}, want: "id is required"},
		{name: "negative offset", args: map[string]any{"id": "s-1", "offset": -1}, want: "offset must be >= 0"},
		{name: "fractional offset", args: map[string]any{"id": "s-1", "offset": 1.5}, want: "offset must be an integer"},
		{name: "string offset", args: map[string]any{"id": "s-1", "offset": "12"}, want: "offset must be an integer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeSessionPlatform{}
			app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

			body := callTool(t, app, 172, "session_read", tc.args)
			message, _ := at(t, body, "error", "message").(string)
			if !strings.Contains(message, tc.want) {
				t.Fatalf("error message = %q, want it to contain %q", message, tc.want)
			}
			if len(fake.readCalls) != 0 {
				t.Fatalf("readCalls = %+v, want none: a rejected call must not touch the session", fake.readCalls)
			}
		})
	}
}

func TestSessionReadSurfacesNotFound(t *testing.T) {
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"session not found"}`))
	}))
	defer control.Close()

	t.Setenv("SESSION_PLATFORM_ENDPOINT", control.URL)
	client, err := sessionplatform.FromEnv()
	if err != nil || client == nil {
		t.Fatalf("FromEnv() = (%v, %v), want a client", client, err)
	}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), client)

	body := callTool(t, app, 173, "session_read", map[string]any{"id": "s-missing"})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("isError = %v, want a tool error", at(t, body, "result", "isError"))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "session platform not found") ||
		!strings.Contains(text, "s-missing") {
		t.Fatalf("text = %q, want a not-found error naming the session", text)
	}
	if strings.Contains(text, "unavailable") {
		t.Fatalf("text = %q, want a missing session to read differently from an unconfigured server", text)
	}
}

func TestSessionReadUnavailableReturnsToolError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 174, "session_read", map[string]any{"id": "s-1"})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "session platform unavailable") {
		t.Fatalf("text = %q", text)
	}

	survivor := callTool(t, app, 175, "ping", map[string]any{})
	if at(t, survivor, "result", "isError") != false ||
		at(t, survivor, "result", "content", 0, "text") != "pong" {
		t.Fatalf("ping did not survive the refusal: %v", survivor)
	}
}

func TestSessionListUnavailableReturnsToolError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 162, "session_list", map[string]any{})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "session platform unavailable") {
		t.Fatalf("text = %q", text)
	}

	survivor := callTool(t, app, 163, "ping", map[string]any{})
	if at(t, survivor, "result", "isError") != false {
		t.Fatalf("ping isError = %v", at(t, survivor, "result", "isError"))
	}
	if at(t, survivor, "result", "content", 0, "text") != "pong" {
		t.Fatalf("ping text = %v", at(t, survivor, "result", "content", 0, "text"))
	}
}

func contains(s []string, want string) bool {
	for _, x := range s {
		if x == want {
			return true
		}
	}
	return false
}

func strptr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func TestToolsListAdvertisesSessionWrite(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)
	write := findTool(t, tools, "session_write")

	props := at(t, write, "inputSchema", "properties").(map[string]any)
	if _, ok := props["id"]; !ok {
		t.Fatalf("inputSchema is missing id: %v", props)
	}
	if _, ok := props["payload"]; !ok {
		t.Fatalf("inputSchema is missing payload: %v", props)
	}
	if at(t, write, "inputSchema", "properties", "toolApprovals", "type") != "boolean" {
		t.Fatalf("toolApprovals must be a boolean: %v", props)
	}
	if _, ok := props["permissionMode"]; ok {
		t.Fatalf("permissionMode was withdrawn upstream and must not be offered: %v", props)
	}
	required, _ := at(t, write, "inputSchema", "required").([]any)
	if len(required) != 2 || !contains([]string{fmt.Sprint(required[0]), fmt.Sprint(required[1])}, "id") ||
		!contains([]string{fmt.Sprint(required[0]), fmt.Sprint(required[1])}, "payload") {
		t.Fatalf("required = %v, want both id and payload", required)
	}

	if at(t, write, "annotations", "title") != "Write to Session" ||
		at(t, write, "annotations", "readOnlyHint") != false ||
		at(t, write, "annotations", "destructiveHint") != true ||
		at(t, write, "annotations", "idempotentHint") != false ||
		at(t, write, "annotations", "openWorldHint") != true {
		t.Fatalf("annotations = %v", write["annotations"])
	}
}

func TestSessionWriteReturnsBranchAndSession(t *testing.T) {
	fake := &fakeSessionPlatform{writeResponse: func(id, _ string) (*sessionplatform.WriteResult, error) {
		return &sessionplatform.WriteResult{
			Session: sessionplatform.Session{
				ID: id, Name: "parked agent", WorkloadType: "claude-code", State: "active",
				Pod: "pod-91ab", CreatedAt: "2026-08-30T09:30:00Z",
				LastAccess: "2026-09-04T00:00:00Z",
			},
			Path: "idle->active->write",
		}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 180, "session_write", map[string]any{"id": "s-2", "payload": "summarise the diff\n"})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if at(t, body, "result", "structuredContent", "path") != "idle->active->write" {
		t.Fatalf("path = %v", at(t, body, "result", "structuredContent", "path"))
	}
	if at(t, body, "result", "structuredContent", "session", "state") != "active" {
		t.Fatalf("session.state = %v", at(t, body, "result", "structuredContent", "session", "state"))
	}
	if at(t, body, "result", "structuredContent", "session", "pod") != "pod-91ab" {
		t.Fatalf("session.pod = %v", at(t, body, "result", "structuredContent", "session", "pod"))
	}
	sc, _ := at(t, body, "result", "structuredContent").(map[string]any)
	if _, present := sc["payload"]; present {
		t.Fatalf("structuredContent = %v, want no output field: output is recovered with session_read", sc)
	}

	if len(fake.writeCalls) != 1 || fake.writeCalls[0].id != "s-2" ||
		fake.writeCalls[0].payload != "summarise the diff\n" {
		t.Fatalf("writeCalls = %+v, want one verbatim write to s-2", fake.writeCalls)
	}
}

// session-platform AC-E2 through this tool: the turn's choice reaches the
// control plane as given, and a write that does not ask for it carries none.
func TestSessionWritePassesToolApprovalsThrough(t *testing.T) {
	fake := &fakeSessionPlatform{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	for i, args := range []map[string]any{
		{"id": "s-3", "payload": "edit it", "toolApprovals": true},
		{"id": "s-3", "payload": "plain"},
		{"id": "s-3", "payload": "null ask", "toolApprovals": nil},
		{"id": "s-3", "payload": "explicit false", "toolApprovals": false},
	} {
		body := callTool(t, app, 200+i, "session_write", args)
		if at(t, body, "result", "isError") != false {
			t.Fatalf("call %d isError = %v", i, at(t, body, "result", "isError"))
		}
	}
	want := []bool{true, false, false, false}
	if len(fake.writeCalls) != len(want) {
		t.Fatalf("writeCalls = %+v, want %d", fake.writeCalls, len(want))
	}
	for i, call := range fake.writeCalls {
		if call.toolApprovals != want[i] {
			t.Fatalf("writeCalls[%d].toolApprovals = %v, want %v", i, call.toolApprovals, want[i])
		}
	}
}

// Each refusal is a JSON-RPC invalid-params error rather than a tool error, and
// — the part that matters for a destructive tool — none of them reaches the
// control plane, so a malformed call cannot restore a snapshot as a side effect.
func TestSessionWriteRejectsBadArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{name: "missing id", args: map[string]any{"payload": "ls\n"}, want: "id is required"},
		{name: "missing payload", args: map[string]any{"id": "s-1"}, want: "payload is required"},
		{name: "null payload", args: map[string]any{"id": "s-1", "payload": nil}, want: "payload is required"},
		{name: "numeric payload", args: map[string]any{"id": "s-1", "payload": 12}, want: "payload must be a string"},
		{name: "object payload", args: map[string]any{"id": "s-1", "payload": map[string]any{}}, want: "payload must be a string"},
		// Anything but a bool is a mistake, not an ask the turn runs without.
		{name: "string tool approvals", args: map[string]any{"id": "s-1", "payload": "x", "toolApprovals": "true"}, want: "toolApprovals must be a boolean"},
		{name: "turn key with a space", args: map[string]any{"id": "s-1", "payload": "x", "turnKey": "turn 754"}, want: "turnKey must be 1..128"},
		{name: "empty turn key", args: map[string]any{"id": "s-1", "payload": "x", "turnKey": ""}, want: "turnKey must be 1..128"},
		{name: "numeric turn key", args: map[string]any{"id": "s-1", "payload": "x", "turnKey": 754}, want: "turnKey must be 1..128"},
		{name: "numeric tool approvals", args: map[string]any{"id": "s-1", "payload": "x", "toolApprovals": 1}, want: "toolApprovals must be a boolean"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeSessionPlatform{}
			app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

			body := callTool(t, app, 181, "session_write", tc.args)
			message, _ := at(t, body, "error", "message").(string)
			if !strings.Contains(message, tc.want) {
				t.Fatalf("error message = %q, want it to contain %q", message, tc.want)
			}
			if len(fake.writeCalls) != 0 {
				t.Fatalf("writeCalls = %+v, want none: a rejected call must not touch the session", fake.writeCalls)
			}
		})
	}
}

func TestSessionWriteSurfacesRefusalsDistinctly(t *testing.T) {
	const sameReason = "refused"

	var status int
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The tool's passive look at the session before writing finds it
		// active; the refusal under test is the write's own.
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"id":"s-1","state":"active","pod":"session-s-1"}`))
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"` + sameReason + `"}`))
	}))
	defer control.Close()

	t.Setenv("SESSION_PLATFORM_ENDPOINT", control.URL)
	client, err := sessionplatform.FromEnv()
	if err != nil || client == nil {
		t.Fatalf("FromEnv() = (%v, %v), want a client", client, err)
	}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), client)

	seen := map[string]string{}
	for _, tc := range []struct {
		name      string
		status    int
		retryable bool
	}{
		{name: "not found", status: http.StatusNotFound},
		{name: "too large", status: http.StatusRequestEntityTooLarge},
		{name: "queue full", status: http.StatusTooManyRequests, retryable: true},
		{name: "quota full", status: http.StatusInsufficientStorage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status = tc.status

			body := callTool(t, app, 182, "session_write", map[string]any{"id": "s-1", "payload": "ls\n"})
			if at(t, body, "result", "isError") != true {
				t.Fatalf("isError = %v, want a tool error", at(t, body, "result", "isError"))
			}
			text, _ := at(t, body, "result", "content", 0, "text").(string)
			if !strings.Contains(text, sameReason) {
				t.Fatalf("text = %q, want the control plane's reason carried through", text)
			}
			if strings.Contains(text, "unavailable") {
				t.Fatalf("text = %q, want a refusal to read differently from an unconfigured server", text)
			}
			if tc.retryable != strings.Contains(text, "retry after") {
				t.Fatalf("text = %q, retryable = %v", text, tc.retryable)
			}
			for prior, priorText := range seen {
				if priorText == text {
					t.Fatalf("%s and %s produced the same tool error %q", prior, tc.name, text)
				}
			}
			seen[tc.name] = text
		})
	}
	if len(seen) != 4 {
		t.Fatalf("collected %d distinct refusals, want 4", len(seen))
	}
}

func TestSessionWriteUnavailableReturnsToolError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 183, "session_write", map[string]any{"id": "s-1", "payload": "ls\n"})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "session platform unavailable") {
		t.Fatalf("text = %q", text)
	}

	survivor := callTool(t, app, 184, "ping", map[string]any{})
	if at(t, survivor, "result", "isError") != false ||
		at(t, survivor, "result", "content", 0, "text") != "pong" {
		t.Fatalf("ping did not survive the refusal: %v", survivor)
	}
}

func TestToolsListAdvertisesSessionCreate(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	create := findTool(t, toolsList(t, app), "session_create")

	props := at(t, create, "inputSchema", "properties").(map[string]any)
	for _, key := range []string{"name", "workloadType", "model", "plugins", "memoryMultiplier"} {
		if _, ok := props[key]; !ok {
			t.Fatalf("inputSchema is missing %s: %v", key, props)
		}
	}
	if typ := at(t, create, "inputSchema", "properties", "plugins", "type"); typ != "array" {
		t.Fatalf("plugins type = %v, want array", typ)
	}
	if typ := at(t, create, "inputSchema", "properties", "plugins", "items", "type"); typ != "string" {
		t.Fatalf("plugins items type = %v, want string", typ)
	}
	if typ := at(t, create, "inputSchema", "properties", "memoryMultiplier", "type"); typ != "integer" {
		t.Fatalf("memoryMultiplier type = %v, want integer", typ)
	}
	// The advertised tiers are the whole allowed-value contract a caller reads
	// before sending anything, so they must be exactly the tiers the tool
	// accepts — no more (a caller would send a value the handler refuses) and
	// no fewer (a usable tier would stay invisible).
	if enum := at(t, create, "inputSchema", "properties", "memoryMultiplier", "enum"); !reflect.DeepEqual(enum,
		[]any{float64(1), float64(2), float64(4), float64(8), float64(16), float64(32)}) {
		t.Fatalf("memoryMultiplier enum = %v, want [1 2 4 8 16 32]", enum)
	}
	required, _ := at(t, create, "inputSchema", "required").([]any)
	if len(required) != 1 || required[0] != "name" {
		t.Fatalf("required = %v, want [name]", required)
	}
	if enum, ok := at(t, create, "inputSchema", "properties", "workloadType").(map[string]any)["enum"]; ok {
		t.Fatalf("workloadType enum = %v, want none: the control plane decides which types it offers", enum)
	}

	if at(t, create, "annotations", "title") != "Create Session" ||
		at(t, create, "annotations", "readOnlyHint") != false ||
		at(t, create, "annotations", "destructiveHint") != false ||
		at(t, create, "annotations", "idempotentHint") != false ||
		at(t, create, "annotations", "openWorldHint") != true {
		t.Fatalf("annotations = %v", create["annotations"])
	}
}

func TestSessionCreateReturnsTheActiveSession(t *testing.T) {
	fake := &fakeSessionPlatform{createResponse: func(req sessionplatform.CreateRequest) (*sessionplatform.Session, error) {
		return &sessionplatform.Session{
			ID: "s-9", Name: req.Name, WorkloadType: "claude-code", State: "active",
			Pod: "session-s-9", CreatedAt: "2026-10-16T00:00:00Z", LastAccess: "2026-10-16T00:00:00Z",
		}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 190, "session_create", map[string]any{
		"name": "agent", "workloadType": "claude-code", "model": "sonnet",
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	if at(t, body, "result", "structuredContent", "session", "id") != "s-9" ||
		at(t, body, "result", "structuredContent", "session", "state") != "active" ||
		at(t, body, "result", "structuredContent", "session", "pod") != "session-s-9" {
		t.Fatalf("structuredContent = %v", at(t, body, "result", "structuredContent"))
	}

	want := sessionplatform.CreateRequest{Name: "agent", WorkloadType: "claude-code", Model: "sonnet"}
	if len(fake.createCalls) != 1 || !reflect.DeepEqual(fake.createCalls[0], want) {
		t.Fatalf("createCalls = %+v, want one %+v", fake.createCalls, want)
	}
}

// session-platform AC-L1 through this tool: the selection reaches the control
// plane as given and the created session reports it back.
func TestSessionCreatePassesPluginsThrough(t *testing.T) {
	fake := &fakeSessionPlatform{createResponse: func(req sessionplatform.CreateRequest) (*sessionplatform.Session, error) {
		return &sessionplatform.Session{
			ID: "s-10", Name: req.Name, WorkloadType: "claude-code", State: "active", Pod: "session-s-10",
			Plugins: req.Plugins, CreatedAt: "2026-11-07T00:00:00Z", LastAccess: "2026-11-07T00:00:00Z",
		}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 194, "session_create", map[string]any{
		"name": "agent", "workloadType": "claude-code", "plugins": []any{"session-platform", "development"},
	})
	if at(t, body, "result", "isError") != false {
		t.Fatalf("isError = %v", at(t, body, "result", "isError"))
	}
	got, _ := at(t, body, "result", "structuredContent", "session", "plugins").([]any)
	if len(got) != 2 || got[0] != "session-platform" || got[1] != "development" {
		t.Fatalf("session.plugins = %v, want [session-platform development]", got)
	}
	want := sessionplatform.CreateRequest{Name: "agent", WorkloadType: "claude-code", Plugins: []string{"session-platform", "development"}}
	if len(fake.createCalls) != 1 || !reflect.DeepEqual(fake.createCalls[0], want) {
		t.Fatalf("createCalls = %+v, want one %+v", fake.createCalls, want)
	}
}

// session-platform `memoryMultiplier` through this tool: the tier reaches the
// control plane as given and the created session reports it back.
func TestSessionCreatePassesMemoryMultiplierThrough(t *testing.T) {
	fake := &fakeSessionPlatform{createResponse: func(req sessionplatform.CreateRequest) (*sessionplatform.Session, error) {
		return &sessionplatform.Session{
			ID: "s-11", Name: req.Name, WorkloadType: "claude-code", State: "active", Pod: "session-s-11",
			MemoryMultiplier: req.MemoryMultiplier, CreatedAt: "2026-11-09T00:00:00Z", LastAccess: "2026-11-09T00:00:00Z",
		}, nil
	}}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	// Every tier the tool advertises, so a tier added to the enum cannot reach
	// the control plane as a different number than the caller asked for.
	for i, tier := range []int{1, 2, 4, 8, 16, 32} {
		body := callTool(t, app, 195+i, "session_create", map[string]any{
			"name": "agent", "workloadType": "claude-code", "memoryMultiplier": tier,
		})
		if at(t, body, "result", "isError") != false {
			t.Fatalf("tier %d: isError = %v", tier, at(t, body, "result", "isError"))
		}
		// The reported session carries the tier only above 1 — tier 1 is the
		// default and stays absent, exactly as the control plane reports it.
		got := at(t, body, "result", "structuredContent", "session", "memoryMultiplier")
		if tier == 1 && got != nil {
			t.Fatalf("tier 1: session.memoryMultiplier = %v, want absent", got)
		}
		if tier > 1 && got != float64(tier) {
			t.Fatalf("tier %d: session.memoryMultiplier = %v", tier, got)
		}
		want := sessionplatform.CreateRequest{Name: "agent", WorkloadType: "claude-code", MemoryMultiplier: tier}
		if len(fake.createCalls) != i+1 || !reflect.DeepEqual(fake.createCalls[i], want) {
			t.Fatalf("tier %d: createCalls = %+v, want %+v at %d", tier, fake.createCalls, want, i)
		}
	}

	// Neither neighbour of the top tier is a tier, a tier spelled as a string
	// is not one either, and none of them may reach the control plane.
	before := len(fake.createCalls)
	for i, bad := range []any{3, 12, 24, 64, "16", 2.5, 0, -16, true} {
		body := callTool(t, app, 220+i, "session_create", map[string]any{
			"name": "agent", "workloadType": "claude-code", "memoryMultiplier": bad,
		})
		if message, _ := at(t, body, "error", "message").(string); !strings.Contains(message, "memoryMultiplier must be one of 1, 2, 4, 8, 16, 32") {
			t.Fatalf("memoryMultiplier %v: error message = %q", bad, message)
		}
	}
	if len(fake.createCalls) != before {
		t.Fatalf("refused creates reached the control plane: createCalls = %+v", fake.createCalls)
	}
}

func TestSessionCreateRejectsBadArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{name: "missing name", args: map[string]any{}, want: "name is required"},
		{name: "blank name", args: map[string]any{"name": "   "}, want: "name is required"},
		{name: "numeric name", args: map[string]any{"name": 7}, want: "name must be a string"},
		{name: "numeric workload", args: map[string]any{"name": "x", "workloadType": 7}, want: "workloadType must be a string"},
		{name: "numeric model", args: map[string]any{"name": "x", "model": 3}, want: "model must be a string"},
		// An empty list would vanish under omitempty and silently mean "type default".
		{name: "empty plugins", args: map[string]any{"name": "x", "workloadType": "claude-code", "plugins": []any{}}, want: "plugins must be a non-empty array"},
		{name: "string plugins", args: map[string]any{"name": "x", "workloadType": "claude-code", "plugins": "development"}, want: "plugins must be a non-empty array"},
		{name: "numeric plugin", args: map[string]any{"name": "x", "workloadType": "claude-code", "plugins": []any{"development", 7}}, want: "plugins must be a non-empty array"},
		{name: "string memoryMultiplier", args: map[string]any{"name": "x", "memoryMultiplier": "4"}, want: "memoryMultiplier must be one of 1, 2, 4, 8"},
		{name: "unknown memoryMultiplier", args: map[string]any{"name": "x", "memoryMultiplier": 3}, want: "memoryMultiplier must be one of 1, 2, 4, 8"},
		{name: "fractional memoryMultiplier", args: map[string]any{"name": "x", "memoryMultiplier": 2.5}, want: "memoryMultiplier must be one of 1, 2, 4, 8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeSessionPlatform{}
			app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

			body := callTool(t, app, 191, "session_create", tc.args)
			message, _ := at(t, body, "error", "message").(string)
			if !strings.Contains(message, tc.want) {
				t.Fatalf("error message = %q, want it to contain %q", message, tc.want)
			}
			if len(fake.createCalls) != 0 {
				t.Fatalf("createCalls = %+v, want none", fake.createCalls)
			}
		})
	}
}

func TestToolsListAdvertisesSessionCreatePluginsSchema(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tool := findTool(t, toolsList(t, app), "session_create")

	plugins, ok := at(t, tool, "inputSchema", "properties", "plugins").(map[string]any)
	if !ok {
		t.Fatalf("plugins schema is not an object")
	}
	if plugins["type"] != "array" {
		t.Fatalf("plugins.type = %v, want array", plugins["type"])
	}
	if plugins["minItems"] != float64(1) {
		t.Fatalf("plugins.minItems = %v, want 1", plugins["minItems"])
	}
	items, ok := plugins["items"].(map[string]any)
	if !ok {
		t.Fatalf("plugins.items is not an object")
	}
	if items["type"] != "string" {
		t.Fatalf("plugins.items.type = %v, want string", items["type"])
	}
	for _, banned := range []string{"maxItems", "uniqueItems", "pattern"} {
		if _, ok := plugins[banned]; ok {
			t.Fatalf("plugins.%s is advertised but the control plane owns it", banned)
		}
	}
	if _, ok := items["pattern"]; ok {
		t.Fatalf("plugins.items.pattern is advertised but the control plane owns it")
	}
}

func TestSessionCreateSurfacesControlPlaneRefusalAsInvalidArgument(t *testing.T) {
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid input"}`))
	}))
	defer control.Close()

	t.Setenv("SESSION_PLATFORM_ENDPOINT", control.URL)
	client, err := sessionplatform.FromEnv()
	if err != nil || client == nil {
		t.Fatalf("FromEnv() = (%v, %v), want a client", client, err)
	}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), client)

	body := callTool(t, app, 192, "session_create", map[string]any{"name": "scratch", "model": "sonnet"})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("isError = %v, want a tool error", at(t, body, "result", "isError"))
	}
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if !strings.Contains(text, "invalid argument") || !strings.Contains(text, "invalid input") {
		t.Fatalf("text = %q, want an invalid-argument refusal carrying the control plane's reason", text)
	}
}

func TestSessionCreateUnavailableReturnsToolError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 193, "session_create", map[string]any{"name": "scratch"})
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if at(t, body, "result", "isError") != true || !strings.Contains(text, "session platform unavailable") {
		t.Fatalf("result = %v", at(t, body, "result"))
	}

	survivor := callTool(t, app, 194, "ping", map[string]any{})
	if at(t, survivor, "result", "content", 0, "text") != "pong" {
		t.Fatalf("ping did not survive the refusal: %v", survivor)
	}
}

func TestToolsListAdvertisesSessionDelete(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	del := findTool(t, toolsList(t, app), "session_delete")

	required, _ := at(t, del, "inputSchema", "required").([]any)
	if len(required) != 1 || required[0] != "id" {
		t.Fatalf("required = %v, want [id]", required)
	}
	if at(t, del, "annotations", "title") != "Delete Session" ||
		at(t, del, "annotations", "readOnlyHint") != false ||
		at(t, del, "annotations", "destructiveHint") != true ||
		at(t, del, "annotations", "idempotentHint") != true ||
		at(t, del, "annotations", "openWorldHint") != true {
		t.Fatalf("annotations = %v", del["annotations"])
	}
}

func TestSessionDeleteReportsTheDeletedSession(t *testing.T) {
	fake := &fakeSessionPlatform{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 195, "session_delete", map[string]any{"id": "s-9"})
	if at(t, body, "result", "isError") != false ||
		at(t, body, "result", "structuredContent", "id") != "s-9" ||
		at(t, body, "result", "structuredContent", "deleted") != true {
		t.Fatalf("result = %v", at(t, body, "result"))
	}
	if len(fake.deleteCalls) != 1 || fake.deleteCalls[0] != "s-9" {
		t.Fatalf("deleteCalls = %v, want [s-9]", fake.deleteCalls)
	}
	if fake.listCalls != 0 || len(fake.readCalls) != 0 || len(fake.writeCalls) != 0 {
		t.Fatalf("delete touched other endpoints: list=%d read=%v write=%v",
			fake.listCalls, fake.readCalls, fake.writeCalls)
	}
}

func TestSessionDeleteRejectsBadArguments(t *testing.T) {
	for _, args := range []map[string]any{{}, {"id": ""}, {"id": 9}} {
		fake := &fakeSessionPlatform{}
		app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

		body := callTool(t, app, 196, "session_delete", args)
		message, _ := at(t, body, "error", "message").(string)
		if !strings.Contains(message, "id is required") {
			t.Fatalf("args %v: error message = %q", args, message)
		}
		if len(fake.deleteCalls) != 0 {
			t.Fatalf("args %v: deleteCalls = %v, want none", args, fake.deleteCalls)
		}
	}
}

func TestSessionDeleteSurfacesRefusalsDistinctly(t *testing.T) {
	var status int
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"refused"}`))
	}))
	defer control.Close()

	t.Setenv("SESSION_PLATFORM_ENDPOINT", control.URL)
	client, err := sessionplatform.FromEnv()
	if err != nil || client == nil {
		t.Fatalf("FromEnv() = (%v, %v), want a client", client, err)
	}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), client)

	texts := map[int]string{}
	for _, code := range []int{http.StatusNotFound, http.StatusConflict} {
		status = code
		body := callTool(t, app, 197, "session_delete", map[string]any{"id": "s-1"})
		if at(t, body, "result", "isError") != true {
			t.Fatalf("status %d: isError = %v", code, at(t, body, "result", "isError"))
		}
		texts[code], _ = at(t, body, "result", "content", 0, "text").(string)
	}
	if !strings.Contains(texts[http.StatusNotFound], "not found") ||
		strings.Contains(texts[http.StatusNotFound], "retry") {
		t.Fatalf("not found text = %q", texts[http.StatusNotFound])
	}
	if !strings.Contains(texts[http.StatusConflict], "retry after") {
		t.Fatalf("conflict text = %q", texts[http.StatusConflict])
	}
}

func TestSessionDeleteUnavailableReturnsToolError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 198, "session_delete", map[string]any{"id": "s-1"})
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if at(t, body, "result", "isError") != true || !strings.Contains(text, "session platform unavailable") {
		t.Fatalf("result = %v", at(t, body, "result"))
	}

	survivor := callTool(t, app, 199, "ping", map[string]any{})
	if at(t, survivor, "result", "content", 0, "text") != "pong" {
		t.Fatalf("ping did not survive the refusal: %v", survivor)
	}
}

func TestToolsListAdvertisesSessionRecover(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	rec := findTool(t, toolsList(t, app), "session_recover")

	required, _ := at(t, rec, "inputSchema", "required").([]any)
	if len(required) != 1 || required[0] != "id" {
		t.Fatalf("required = %v, want [id]", required)
	}
	if at(t, rec, "annotations", "title") != "Recover Session" ||
		at(t, rec, "annotations", "readOnlyHint") != false ||
		at(t, rec, "annotations", "destructiveHint") != false ||
		at(t, rec, "annotations", "idempotentHint") != false ||
		at(t, rec, "annotations", "openWorldHint") != true {
		t.Fatalf("annotations = %v", rec["annotations"])
	}
}

func TestSessionRecoverReturnsTheRecoveredSession(t *testing.T) {
	fake := &fakeSessionPlatform{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

	body := callTool(t, app, 300, "session_recover", map[string]any{"id": "s-gone"})
	if at(t, body, "result", "isError") != false ||
		at(t, body, "result", "structuredContent", "session", "id") != "s-gone" ||
		at(t, body, "result", "structuredContent", "session", "state") != "active" {
		t.Fatalf("result = %v", at(t, body, "result"))
	}
	if len(fake.recoverCalls) != 1 || fake.recoverCalls[0] != "s-gone" {
		t.Fatalf("recoverCalls = %v, want [s-gone]", fake.recoverCalls)
	}
	if len(fake.createCalls) != 0 || fake.listCalls != 0 || len(fake.readCalls) != 0 || len(fake.writeCalls) != 0 {
		t.Fatalf("recover touched other endpoints: create=%v list=%d read=%v write=%v",
			fake.createCalls, fake.listCalls, fake.readCalls, fake.writeCalls)
	}
}

func TestSessionRecoverRejectsBadArguments(t *testing.T) {
	for _, args := range []map[string]any{{}, {"id": ""}, {"id": 9}} {
		fake := &fakeSessionPlatform{}
		app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), fake)

		body := callTool(t, app, 301, "session_recover", args)
		message, _ := at(t, body, "error", "message").(string)
		if !strings.Contains(message, "id is required") {
			t.Fatalf("args %v: error message = %q", args, message)
		}
		if len(fake.recoverCalls) != 0 {
			t.Fatalf("args %v: recoverCalls = %v, want none", args, fake.recoverCalls)
		}
	}
}

func TestSessionRecoverSurfacesRefusalsDistinctly(t *testing.T) {
	var status int
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"refused"}`))
	}))
	defer control.Close()

	t.Setenv("SESSION_PLATFORM_ENDPOINT", control.URL)
	client, err := sessionplatform.FromEnv()
	if err != nil || client == nil {
		t.Fatalf("FromEnv() = (%v, %v), want a client", client, err)
	}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), client)

	texts := map[int]string{}
	for _, code := range []int{http.StatusNotFound, http.StatusConflict, http.StatusServiceUnavailable} {
		status = code
		body := callTool(t, app, 302, "session_recover", map[string]any{"id": "s-1"})
		if at(t, body, "result", "isError") != true {
			t.Fatalf("status %d: isError = %v", code, at(t, body, "result", "isError"))
		}
		texts[code], _ = at(t, body, "result", "content", 0, "text").(string)
	}
	if !strings.Contains(texts[http.StatusNotFound], "not found") ||
		strings.Contains(texts[http.StatusNotFound], "retry") {
		t.Fatalf("not found text = %q", texts[http.StatusNotFound])
	}
	if !strings.Contains(texts[http.StatusConflict], "still exists") ||
		strings.Contains(texts[http.StatusConflict], "retry") {
		t.Fatalf("still-exists text = %q", texts[http.StatusConflict])
	}
	if !strings.Contains(texts[http.StatusServiceUnavailable], "unavailable") {
		t.Fatalf("unavailable text = %q", texts[http.StatusServiceUnavailable])
	}
}

func TestSessionRecoverUnavailableReturnsToolError(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())

	body := callTool(t, app, 303, "session_recover", map[string]any{"id": "s-1"})
	text, _ := at(t, body, "result", "content", 0, "text").(string)
	if at(t, body, "result", "isError") != true || !strings.Contains(text, "session platform unavailable") {
		t.Fatalf("result = %v", at(t, body, "result"))
	}

	survivor := callTool(t, app, 304, "ping", map[string]any{})
	if at(t, survivor, "result", "content", 0, "text") != "pong" {
		t.Fatalf("ping did not survive the refusal: %v", survivor)
	}
}

func TestGrafanaTokenOmitsTracesWhenNotConfigured(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), &fakeGrafana{}, unavailableOpenSearch(), unavailableSessionPlatform())
	body := callTool(t, app, 112, "grafana_token", map[string]any{})
	text := at(t, body, "result", "content", 0).(map[string]any)["resource"].(map[string]any)["text"].(string)
	if strings.Contains(text, "GRAFANA_TRACES_") || !strings.Contains(text, "GRAFANA_LOGS_USER=222222") {
		t.Fatalf("text = %s", text)
	}
}
