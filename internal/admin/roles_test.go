package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/roles"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

type fakeRoles struct {
	calls []string
	err   error
}

func (f *fakeRoles) record(format string, args ...any) error {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
	return f.err
}
func (f *fakeRoles) Roles(context.Context) ([]roles.Role, error) {
	return []roles.Role{{Name: "chief", Title: "비서실장", Version: 1}, {Name: "typo", Title: "<b>오타</b>"}}, nil
}
func (f *fakeRoles) Versions(context.Context) ([]roles.Version, error) {
	return []roles.Version{
		{Role: "chief", Version: 2, Note: "보고 추가", CreatedBy: "silas", CreatedAt: time.Unix(0, 0)},
		{Role: "chief", Version: 1, CreatedAt: time.Unix(0, 0)},
	}, nil
}
func (f *fakeRoles) Version(_ context.Context, role string, version int64) (roles.Role, roles.Version, error) {
	if role != "chief" || version != 1 {
		return roles.Role{}, roles.Version{}, tenancy.Invalid("no such version")
	}
	return roles.Role{}, roles.Version{Content: "</textarea><script>첫 지침"}, nil
}
func (f *fakeRoles) WorkTypes(context.Context) ([]roles.WorkType, error) {
	return []roles.WorkType{{Name: "triage", Role: "chief"}}, nil
}
func (f *fakeRoles) SaveRole(_ context.Context, name, title string) error {
	return f.record("role %s %s", name, title)
}
func (f *fakeRoles) RemoveRole(_ context.Context, name string) error {
	return f.record("unrole %s", name)
}
func (f *fakeRoles) AddVersion(_ context.Context, v roles.Version, base int64) error {
	return f.record("version %s after %d by %s: %s (%s)", v.Role, base, v.CreatedBy, v.Content, v.Note)
}
func (f *fakeRoles) SetCurrent(_ context.Context, role string, version int64) error {
	return f.record("current %s %d", role, version)
}
func (f *fakeRoles) SaveWorkType(_ context.Context, w roles.WorkType) error {
	return f.record("work %s %s %s", w.Name, w.Role, w.Description)
}
func (f *fakeRoles) RemoveWorkType(_ context.Context, name string) error {
	return f.record("unwork %s", name)
}
func (f *fakeRoles) Permissions(context.Context) ([]roles.Permission, error) {
	return []roles.Permission{{Role: "chief", Revision: 3, Tools: []string{"session_list"}, Grades: map[string]int{"triage": 1},
		CreatedBy: "silas", CreatedAt: time.Unix(0, 0)}}, nil
}
func (f *fakeRoles) RecentChanges(context.Context, int) ([]roles.Change, error) {
	return []roles.Change{{ID: 7, Role: "chief", Kind: roles.ChangeVersion, Content: "제안한 지침", Reason: "교훈 반영",
		ProposedBy: "session s-1", ProposedAt: time.Unix(0, 0), ApprovalID: "req-1", Status: roles.ChangePending}}, nil
}
func (f *fakeRoles) SavePermission(_ context.Context, p roles.Permission, base int64) error {
	return f.record("permission %s after %d by %s: %v %v (%s)", p.Role, base, p.CreatedBy, p.Tools, p.Grades, p.Note)
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestRolesPageShowsVersionsAndEscapesContent(t *testing.T) {
	rec := get(Handler(&fakeRegistry{}, fakeUsage{}, &fakeRoles{}, nil), "/roles")
	body := rec.Body.String()
	for _, want := range []string{
		"현재 버전 1", "버전 2개", "보고 추가", "이 버전으로 되돌리기", "첫 지침", `name="base" value="2"`,
		"&lt;b&gt;오타&lt;/b&gt;", "아직 내용이 없음",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "<script>") {
		t.Error("role content is not escaped")
	}
	// Only the role with nothing written can be taken back.
	if n := strings.Count(body, `action="/roles/delete"`); n != 1 {
		t.Errorf("%d roles can be removed, want 1", n)
	}
}

func TestRoleChangesReachTheStore(t *testing.T) {
	for path, want := range map[string]string{
		"/roles":             "role triage 비서실장",
		"/roles/delete":      "unrole triage",
		"/roles/versions":    "version chief after 2 by silas: 새 지침 (이유)",
		"/roles/current":     "current chief 1",
		"/work-types":        "work triage chief 분류",
		"/work-types/delete": "unwork triage",
		"/roles/permissions": "permission chief after 2 by silas: [db_query session_list] map[triage:1] (이유)",
	} {
		store := &fakeRoles{}
		form := url.Values{"name": {"triage"}, "title": {"비서실장"}, "role": {"chief"}, "base": {"2"}, "version": {"1"},
			"content": {"새 지침"}, "note": {"이유"}, "description": {"분류"},
			"tool": {"db_query", "session_list"}, "grade:triage": {"1"}}
		rec := post(Handler(&fakeRegistry{}, fakeUsage{}, store, nil), path, form, map[string]string{"Remote-User": "silas"})
		if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/roles?done=") ||
			len(store.calls) != 1 || store.calls[0] != want {
			t.Errorf("%s: status %d, calls %q, want %q", path, rec.Code, store.calls, want)
		}
		foreign := &fakeRoles{}
		rec = post(Handler(&fakeRegistry{}, fakeUsage{}, foreign, nil), path, form, map[string]string{"Sec-Fetch-Site": "cross-site"})
		if rec.Code != http.StatusForbidden || len(foreign.calls) != 0 {
			t.Errorf("%s from another site: status %d, calls %q", path, rec.Code, foreign.calls)
		}
	}
}

func TestRefusedEditKeepsWhatWasTypedAndItsBase(t *testing.T) {
	store := &fakeRoles{err: tenancy.Invalid("그사이 다른 변경이 저장됐습니다")}
	rec := post(Handler(&fakeRegistry{}, fakeUsage{}, store, nil), "/roles/versions",
		url.Values{"role": {"chief"}, "base": {"1"}, "content": {"길게 쓴 초안"}, "note": {"내 이유"}}, nil)
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d", rec.Code)
	}
	for _, want := range []string{"그사이 다른 변경", "길게 쓴 초안", "내 이유", `name="base" value="1"`, "<details open>"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestLongestRoleContentFitsTheForm(t *testing.T) {
	store := &fakeRoles{}
	content := strings.Repeat("\U0001F600", roles.MaxContent)
	rec := post(Handler(&fakeRegistry{}, fakeUsage{}, store, nil), "/roles/versions",
		url.Values{"role": {"chief"}, "base": {"2"}, "content": {content}}, nil)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d", rec.Code)
	}
}

func TestOneVersionIsServedAsPlainText(t *testing.T) {
	h := Handler(&fakeRegistry{}, fakeUsage{}, &fakeRoles{}, nil)
	rec := get(h, "/roles/version?role=chief&version=1")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(rec.Body.String(), "첫 지침") {
		t.Errorf("status %d, headers %v", rec.Code, rec.Header())
	}
	for path, status := range map[string]int{
		"/roles/version?role=chief&version=7": http.StatusNotFound,
		"/roles/version?role=chief&version=x": http.StatusBadRequest,
	} {
		if rec := get(h, path); rec.Code != status {
			t.Errorf("%s: status %d, want %d", path, rec.Code, status)
		}
	}
}

func TestFailedRoleChangeSaysWhy(t *testing.T) {
	rec := post(Handler(&fakeRegistry{}, fakeUsage{}, &fakeRoles{err: errors.New("docstore is down")}, nil), "/roles",
		url.Values{"name": {"x"}, "title": {"x"}}, nil)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "docstore is down") {
		t.Errorf("status %d", rec.Code)
	}
}

// prd-roles AC6: the page shows a role's newest permission as the form opens
// it, boxes ticked and grades chosen.
func TestRolesPageShowsThePermission(t *testing.T) {
	tools := []roles.Tool{{Name: "db_query", ReadOnly: true}, {Name: "session_list", ReadOnly: true}, {Name: "session_write"}}
	body := get(Handler(&fakeRegistry{}, fakeUsage{}, &fakeRoles{}, tools), "/roles").Body.String()
	for _, want := range []string{
		`action="/roles/permissions"`, `name="base" value="3"`, "3번째",
		`value="session_list" checked`, `value="db_query">`, `value="session_write">`,
		`<select name="grade:triage">`, `<option value="1" selected>`,
		"#7 · chief · 내용 새 버전 · <strong>pending</strong>", "승인 요청 req-1", "이유: 교훈 반영", "제안한 지침",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Count(body, "아직 없음") != 1 {
		t.Error("the role without a permission is not marked")
	}
}
