package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

type fakeRegistry struct {
	calls []string
	err   error
}

func (f *fakeRegistry) Assignments(context.Context) ([]tenancy.Assignment, error) {
	return []tenancy.Assignment{
		{Identity: "jwt:<script>", Refused: 3},
		{Identity: "api_key:abc", Tenant: "default", Note: "자동화"},
	}, nil
}
func (f *fakeRegistry) Tenants(context.Context) ([]tenancy.Tenant, error) {
	return []tenancy.Tenant{{Name: "default", Identities: 1}, {Name: "empty"}, {Name: "reader"}, {Name: "same-name"}}, nil
}
func (f *fakeRegistry) record(parts ...string) error {
	f.calls = append(f.calls, strings.Join(parts, " "))
	return f.err
}
func (f *fakeRegistry) Assign(_ context.Context, identity, tenant, note string) error {
	return f.record("assign", identity, tenant, note)
}
func (f *fakeRegistry) Forget(_ context.Context, identity string) error {
	return f.record("forget", identity)
}
func (f *fakeRegistry) AddTenant(_ context.Context, name, note string) error {
	return f.record("add", name, note)
}
func (f *fakeRegistry) RemoveTenant(_ context.Context, name string) error {
	return f.record("remove", name)
}

func (f *fakeRegistry) Shares(context.Context) ([]tenancy.Share, error) {
	return []tenancy.Share{{Owner: "default", Database: "notes", Tenant: "reader", Access: tenancy.ReadOnly}}, nil
}
func (f *fakeRegistry) SetShare(_ context.Context, s tenancy.Share) error {
	return f.record("share", s.Owner, s.Database, s.Tenant, string(s.Access))
}
func (f *fakeRegistry) RemoveShare(_ context.Context, owner, database, tenant string) error {
	return f.record("unshare", owner, database, tenant)
}

type fakeUsage struct{ err error }

func (f fakeUsage) Tenants(context.Context) ([]opensearch.TenantUsage, error) {
	return []opensearch.TenantUsage{
		{Tenant: "default", Docs: 42, Databases: []string{"notes"}},
		{Tenant: "same-name", Databases: []string{"notes"}},
		{Tenant: "left-over", Docs: 7},
		{Tenant: "_system", Databases: []string{"tenancy"}},
	}, f.err
}

func post(h http.Handler, path string, form url.Values, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://admin.example"+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPageShowsWaitingIdentitiesAndWhatTenantsHold(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler(&fakeRegistry{}, fakeUsage{}, &fakeRoles{}, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/?done=zzz-injected", nil))
	body := rec.Body.String()
	for _, want := range []string{"jwt:&lt;script&gt;", "거부 3회", "문서 42건", "등록되지 않음, 데이터만 남아 있음 · 문서 7건"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, bad := range []string{"jwt:<script>", "_system", "zzz-injected"} {
		if strings.Contains(body, bad) {
			t.Errorf("page shows %q", bad)
		}
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Error("the page can be framed")
	}
}

func TestDatabasesAreOfferedOnlyToTenantsWhoseNameIsFree(t *testing.T) {
	ctx := context.Background()
	reg := &fakeRegistry{}
	tenants, _ := reg.Tenants(ctx)
	usage, _ := fakeUsage{}.Tenants(ctx)
	shares, _ := reg.Shares(ctx)
	rows := databaseRows(tenants, usage, shares)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want notes of default and of same-name", rows)
	}
	if got := rows[0]; got.Owner != "default" || len(got.Shares) != 1 || !slices.Equal(got.Candidates, []string{"empty"}) {
		t.Errorf("default's notes = %+v", got)
	}
	if got := rows[1]; got.Owner != "same-name" || len(got.Shares) != 0 || !slices.Equal(got.Candidates, []string{"empty"}) {
		t.Errorf("same-name's notes = %+v", got)
	}
}

func TestChangesReachTheRegistry(t *testing.T) {
	for path, want := range map[string]string{
		"/identities":        "assign jwt:x team memo",
		"/identities/delete": "forget jwt:x",
		"/tenants":           "add team memo",
		"/tenants/delete":    "remove team",
		"/shares":            "share default notes team read",
		"/shares/delete":     "unshare default notes team",
	} {
		reg := &fakeRegistry{}
		form := url.Values{"identity": {"jwt:x"}, "tenant": {"team"}, "name": {"team"}, "note": {"memo"},
			"owner": {"default"}, "database": {"notes"}, "access": {"read"}}
		rec := post(Handler(reg, fakeUsage{}, &fakeRoles{}, nil), path, form, nil)
		if rec.Code != http.StatusSeeOther || len(reg.calls) != 1 || reg.calls[0] != want {
			t.Errorf("%s: status %d, calls %q, want %q", path, rec.Code, reg.calls, want)
		}
	}
}

func TestAnotherSiteCannotPostTheForms(t *testing.T) {
	for name, tc := range map[string]struct {
		header map[string]string
		status int
	}{
		"cross-site":    {map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		"sibling host":  {map[string]string{"Sec-Fetch-Site": "same-site"}, http.StatusForbidden},
		"other origin":  {map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		"opaque origin": {map[string]string{"Origin": "null"}, http.StatusForbidden},
		"own page":      {map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusSeeOther},
		"own origin":    {map[string]string{"Origin": "https://admin.example"}, http.StatusSeeOther},
	} {
		reg := &fakeRegistry{}
		rec := post(Handler(reg, fakeUsage{}, &fakeRoles{}, nil), "/tenants", url.Values{"name": {"x"}}, tc.header)
		if rec.Code != tc.status || (len(reg.calls) == 1) != (tc.status == http.StatusSeeOther) {
			t.Errorf("%s: status %d, calls %q", name, rec.Code, reg.calls)
		}
	}
}

func TestRefusedAndFailedChangesSayWhy(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{tenancy.Invalid("이름이 틀렸습니다"), http.StatusUnprocessableEntity},
		{errors.New("docstore is down"), http.StatusBadGateway},
	} {
		rec := post(Handler(&fakeRegistry{err: tc.err}, fakeUsage{}, &fakeRoles{}, nil), "/tenants", url.Values{"name": {"x"}}, nil)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.err.Error()) {
			t.Errorf("%v: status %d", tc.err, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	Handler(&fakeRegistry{}, fakeUsage{err: errors.New("asleep")}, &fakeRoles{}, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "asleep") {
		t.Errorf("failed load: status %d", rec.Code)
	}
}
