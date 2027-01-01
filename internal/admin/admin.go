// Package admin serves the pages that manage docstore tenants, who is assigned
// to them, and the agents' roles. It authenticates nobody: it has its own
// listener, off unless ADMIN_LISTEN_ADDR is set, and the ingress route to it
// must sit behind the cluster's login.
package admin

import (
	"context"
	_ "embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
	"github.com/dlddu/homelab-k3s-mcp/internal/roles"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

// Registry is the part of tenancy.Registry the page uses.
type Registry interface {
	Assignments(ctx context.Context) ([]tenancy.Assignment, error)
	Tenants(ctx context.Context) ([]tenancy.Tenant, error)
	Assign(ctx context.Context, identity, tenant, note string) error
	Forget(ctx context.Context, identity string) error
	AddTenant(ctx context.Context, name, note string) error
	RemoveTenant(ctx context.Context, name string) error
	Shares(ctx context.Context) ([]tenancy.Share, error)
	SetShare(ctx context.Context, s tenancy.Share) error
	RemoveShare(ctx context.Context, owner, database, tenant string) error
}

// Usage reports what each docstore tenant holds.
type Usage interface {
	Tenants(ctx context.Context) ([]opensearch.TenantUsage, error)
}

const (
	maxForm       = 16 << 10
	contentPolicy = "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
)

// notices is what ?done= may show: the link names a message, never its text.
var notices = map[string]string{
	"identity-saved":   "배정을 저장했습니다.",
	"identity-removed": "신원을 목록에서 지웠습니다.",
	"tenant-saved":     "테넌트를 저장했습니다.",
	"share-saved":      "DB 공유를 저장했습니다.",
	"share-removed":    "DB 공유를 해제했습니다.",
	"tenant-removed":   "테넌트 등록을 지웠습니다. 데이터는 남아 있습니다.",

	"role-saved":        "역할을 저장했습니다.",
	"role-removed":      "역할을 지웠습니다.",
	"version-saved":     "새 버전을 저장했습니다. 새로 시작하는 세션부터 적용됩니다.",
	"version-current":   "현재 버전을 바꿨습니다. 새로 시작하는 세션부터 적용됩니다.",
	"work-type-saved":   "작업 종류를 저장했습니다.",
	"work-type-removed": "작업 종류를 지웠습니다.",
	"permission-saved":  "권한을 저장했습니다. 이 역할로 돌고 있는 세션에도 바로 적용됩니다.",
}

//go:embed page.html
var pageSource string

type assignForm struct {
	Row   tenancy.Assignment
	Names []string
}

//go:embed layout.html
var layoutSource string

var page = parsePage("page", pageSource)

func parsePage(name, source string) *template.Template {
	t := template.New(name).Funcs(template.FuncMap{
		"assignForm": func(row tenancy.Assignment, names []string) assignForm { return assignForm{row, names} },
		"when": func(t time.Time) string {
			return t.In(time.FixedZone("KST", 9*60*60)).Format("2006-01-02 15:04 KST")
		},
	})
	return template.Must(template.Must(t.Parse(source)).Parse(layoutSource))
}

type handler struct {
	registry Registry
	usage    Usage
	roles    Roles
	// tools are what a role's permission can name.
	tools []roles.Tool
}

// Handler serves the admin page and its form posts.
func Handler(registry Registry, usage Usage, roleStore Roles, tools []roles.Tool) http.Handler {
	h := &handler{registry: registry, usage: usage, roles: roleStore, tools: tools}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", h.show)
	change := func(path, done string, apply func(ctx context.Context, f url.Values, by string) error) {
		mux.Handle("POST "+path, h.change(formPage{path: "/", limit: maxForm, render: h.render}, done, apply))
	}
	change("/identities", "identity-saved", func(ctx context.Context, f url.Values, _ string) error {
		return h.registry.Assign(ctx, f.Get("identity"), f.Get("tenant"), f.Get("note"))
	})
	change("/identities/delete", "identity-removed", func(ctx context.Context, f url.Values, _ string) error {
		return h.registry.Forget(ctx, f.Get("identity"))
	})
	change("/tenants", "tenant-saved", func(ctx context.Context, f url.Values, _ string) error {
		return h.registry.AddTenant(ctx, f.Get("name"), f.Get("note"))
	})
	change("/tenants/delete", "tenant-removed", func(ctx context.Context, f url.Values, _ string) error {
		return h.registry.RemoveTenant(ctx, f.Get("name"))
	})
	change("/shares", "share-saved", func(ctx context.Context, f url.Values, _ string) error {
		return h.registry.SetShare(ctx, tenancy.Share{
			Owner: f.Get("owner"), Database: f.Get("database"), Tenant: f.Get("tenant"), Access: tenancy.Access(f.Get("access")),
		})
	})
	change("/shares/delete", "share-removed", func(ctx context.Context, f url.Values, _ string) error {
		return h.registry.RemoveShare(ctx, f.Get("owner"), f.Get("database"), f.Get("tenant"))
	})
	h.roleRoutes(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", contentPolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "same-origin")
		header.Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

type tenantRow struct {
	tenancy.Tenant
	Usage      opensearch.TenantUsage
	Registered bool
	Removable  bool
}

type databaseRow struct {
	Owner  string
	Name   string
	Shares []tenancy.Share
	// Candidates are the tenants it can still be shared with.
	Candidates []string
}

type view struct {
	Notice      string
	Problem     string
	Unassigned  []tenancy.Assignment
	Assigned    []tenancy.Assignment
	Tenants     []tenantRow
	TenantNames []string
	Databases   []databaseRow
}

func (h *handler) load(ctx context.Context) (view, error) {
	var v view
	assignments, err := h.registry.Assignments(ctx)
	if err != nil {
		return v, err
	}
	for _, a := range assignments {
		if a.Tenant == "" {
			v.Unassigned = append(v.Unassigned, a)
		} else {
			v.Assigned = append(v.Assigned, a)
		}
	}
	tenants, err := h.registry.Tenants(ctx)
	if err != nil {
		return v, err
	}
	usage, err := h.usage.Tenants(ctx)
	if err != nil {
		return v, err
	}
	held := make(map[string]opensearch.TenantUsage, len(usage))
	for _, u := range usage {
		held[u.Tenant] = u
	}
	for _, t := range tenants {
		v.TenantNames = append(v.TenantNames, t.Name)
		v.Tenants = append(v.Tenants, tenantRow{
			Tenant: t, Usage: held[t.Name], Registered: true,
			Removable: t.Name != tenancy.DefaultTenant && t.Identities == 0,
		})
		delete(held, t.Name)
	}
	shares, err := h.registry.Shares(ctx)
	if err != nil {
		return v, err
	}
	v.Databases = databaseRows(tenants, usage, shares)
	for i, t := range v.Tenants {
		if slices.ContainsFunc(shares, func(s tenancy.Share) bool { return s.Owner == t.Name || s.Tenant == t.Name }) {
			v.Tenants[i].Removable = false
		}
	}
	for _, u := range usage {
		if _, left := held[u.Tenant]; left && u.Tenant[0] != '_' {
			v.Tenants = append(v.Tenants, tenantRow{Tenant: tenancy.Tenant{Name: u.Tenant}, Usage: u})
		}
	}
	return v, nil
}

func databaseRows(tenants []tenancy.Tenant, usage []opensearch.TenantUsage, shares []tenancy.Share) []databaseRow {
	// A name a tenant already uses, for its own database or a shared one.
	type use struct{ tenant, database string }
	taken := map[use]bool{}
	held := map[string][]string{}
	for _, u := range usage {
		held[u.Tenant] = u.Databases
		for _, name := range u.Databases {
			taken[use{u.Tenant, name}] = true
		}
	}
	for _, s := range shares {
		taken[use{s.Tenant, s.Database}] = true
	}
	var rows []databaseRow
	for _, owner := range tenants {
		for _, name := range held[owner.Name] {
			row := databaseRow{Owner: owner.Name, Name: name}
			for _, s := range shares {
				if s.Owner == owner.Name && s.Database == name {
					row.Shares = append(row.Shares, s)
				}
			}
			for _, t := range tenants {
				if !taken[use{t.Name, name}] {
					row.Candidates = append(row.Candidates, t.Name)
				}
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func (h *handler) render(w http.ResponseWriter, r *http.Request, status int, notice, problem string) {
	v, err := h.load(r.Context())
	if err != nil {
		slog.Error("admin page could not read the tenancy database", "error", err)
		status = http.StatusBadGateway
		problem = "docstore에서 목록을 읽지 못했습니다: " + err.Error()
	}
	v.Notice, v.Problem = notice, problem
	writePage(w, page, status, v)
}

func (h *handler) show(w http.ResponseWriter, r *http.Request) {
	h.render(w, r, http.StatusOK, notices[r.URL.Query().Get("done")], "")
}

// formPage is the page a form belongs to: where a saved change returns to and
// what shows a refused one.
type formPage struct {
	path   string
	limit  int64
	render func(w http.ResponseWriter, r *http.Request, status int, notice, problem string)
}

func (h *handler) change(form formPage, done string, apply func(ctx context.Context, f url.Values, by string) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, form.limit)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "unreadable form", http.StatusBadRequest)
			return
		}
		by := r.Header.Get("Remote-User")
		err := apply(r.Context(), r.PostForm, by)
		var refused tenancy.Invalid
		switch {
		case errors.As(err, &refused):
			form.render(w, r, http.StatusUnprocessableEntity, "", refused.Error())
		case err != nil:
			slog.Error("admin change failed", "path", r.URL.Path, "error", err)
			form.render(w, r, http.StatusBadGateway, "", "저장하지 못했습니다: "+err.Error())
		default:
			slog.Info("admin change saved", "path", r.URL.Path, "by", by,
				"role", r.PostForm.Get("role"), "base", r.PostForm.Get("base"), "version", r.PostForm.Get("version"),
				"identity", r.PostForm.Get("identity"), "tenant", r.PostForm.Get("tenant"), "name", r.PostForm.Get("name"),
				"owner", r.PostForm.Get("owner"), "database", r.PostForm.Get("database"), "access", r.PostForm.Get("access"))
			http.Redirect(w, r, form.path+"?done="+done, http.StatusSeeOther)
		}
	})
}

// sameOrigin stops another site from posting these forms with the operator's
// login cookie. A client that sends neither header is not a browser.
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site == "same-origin" || site == "none"
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}
