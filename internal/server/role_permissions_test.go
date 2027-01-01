package server_test

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/roles"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

// prd-roles AC6: a role session may call only what its role's newest
// permission opens, checked by the server on every call.

func permissionApp(store *fakeRoles) (inside, unbound, owner http.Handler) {
	store.bindings = map[string]roles.Binding{"s-9": {Session: "s-9", Role: "ops", Version: 2, WorkType: "incident"}}
	app, _ := rolesApp(store)
	return as(tenancy.APIKey("k", "1"), "s-9", app), as(tenancy.APIKey("k", "1"), "s-plain", app), as(tenancy.JWT("me"), "", app)
}

func listedTools(t *testing.T, h http.Handler) []string {
	t.Helper()
	body := rpc(t, h, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	items, _ := at(t, body, "result", "tools").([]any)
	var names []string
	for _, item := range items {
		names = append(names, item.(map[string]any)["name"].(string))
	}
	return names
}

func refusal(t *testing.T, h http.Handler, tool string, args map[string]any) string {
	t.Helper()
	body := callTool(t, h, 7, tool, args)
	if text := resultText(t, body); strings.HasPrefix(text, "refused:") {
		return text
	}
	return ""
}

func TestRoleWithoutPermissionMayOnlyReadItsRole(t *testing.T) {
	inside, unbound, owner := permissionApp(&fakeRoles{})
	if got := listedTools(t, inside); !slices.Equal(got, []string{"role_get"}) {
		t.Errorf("role session lists %v", got)
	}
	if text := refusal(t, inside, "session_list", nil); !strings.Contains(text, "no permission written") {
		t.Errorf("session_list from a role without permission: %q", text)
	}
	if text := refusal(t, inside, "role_get", nil); text != "" {
		t.Errorf("role_get refused: %q", text)
	}
	for name, h := range map[string]http.Handler{"session without a role": unbound, "owner": owner} {
		if n := len(listedTools(t, h)); n < 30 {
			t.Errorf("%s lists %d tools", name, n)
		}
		if text := refusal(t, h, "session_list", nil); text != "" {
			t.Errorf("%s refused: %q", name, text)
		}
	}
}

func TestGradeZeroOpensOnlyTheReadOnlyToolsOfTheList(t *testing.T) {
	store := &fakeRoles{permission: &roles.Permission{
		Role: "ops", Revision: 3, Tools: []string{"db_query", "session_list", "session_write"}, Grades: map[string]int{},
	}}
	inside, _, _ := permissionApp(store)
	if got, want := listedTools(t, inside), []string{"db_query", "role_get", "session_list"}; !slices.Equal(sorted(got), want) {
		t.Errorf("grade 0 lists %v, want %v", got, want)
	}
	if text := refusal(t, inside, "session_write", map[string]any{"id": "s-1", "payload": "x"}); !strings.Contains(text, "grade 0, permission revision 3") {
		t.Errorf("session_write at grade 0: %q", text)
	}
	if text := refusal(t, inside, "session_delete", map[string]any{"id": "s-1"}); text == "" {
		t.Error("a tool off the list was not refused")
	}

	// A new revision reaches the running session on its next call.
	store.permission = &roles.Permission{Role: "ops", Revision: 4, Tools: store.permission.Tools, Grades: map[string]int{"incident": roles.GradeApproved}}
	if got := listedTools(t, inside); !slices.Contains(got, "session_write") {
		t.Errorf("grade 1 lists %v", got)
	}
	if text := refusal(t, inside, "session_write", map[string]any{"id": "s-1", "payload": "x"}); text != "" {
		t.Errorf("session_write at grade 1: %q", text)
	}
	if text := refusal(t, inside, "session_delete", map[string]any{"id": "s-1"}); text == "" {
		t.Error("grade 1 opened a tool off the list")
	}
	sc := at(t, callTool(t, inside, 8, "role_get", nil), "result", "structuredContent")
	if at(t, sc, "permission", "revision") != float64(4) || at(t, sc, "permission", "grade") != float64(1) {
		t.Errorf("role_get permission = %v", at(t, sc, "permission"))
	}
	if store.bindingReads != 1 {
		t.Errorf("binding read %d times; a session never changes roles", store.bindingReads)
	}
}

func TestUnreadablePermissionRefusesTheRoleSession(t *testing.T) {
	store := &fakeRoles{permErr: errors.New("docstore is down")}
	inside, unbound, _ := permissionApp(store)
	if text := refusal(t, inside, "session_list", nil); !strings.Contains(text, "could not be read") {
		t.Errorf("session_list with the permission unreadable: %q", text)
	}
	if got := listedTools(t, inside); !slices.Equal(got, []string{"role_get"}) {
		t.Errorf("lists %v", got)
	}
	if text := refusal(t, unbound, "session_list", nil); text != "" {
		t.Errorf("a session without a role was refused: %q", text)
	}
}

func sorted(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}
