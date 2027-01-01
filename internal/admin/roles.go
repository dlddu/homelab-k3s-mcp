package admin

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/dlddu/homelab-k3s-mcp/internal/roles"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

// Roles is the part of roles.Store the page uses.
type Roles interface {
	Roles(ctx context.Context) ([]roles.Role, error)
	Versions(ctx context.Context) ([]roles.Version, error)
	Version(ctx context.Context, role string, version int64) (roles.Role, roles.Version, error)
	WorkTypes(ctx context.Context) ([]roles.WorkType, error)
	SaveRole(ctx context.Context, name, title string) error
	RemoveRole(ctx context.Context, name string) error
	AddVersion(ctx context.Context, v roles.Version, base int64) error
	SetCurrent(ctx context.Context, role string, version int64) error
	SaveWorkType(ctx context.Context, w roles.WorkType) error
	RemoveWorkType(ctx context.Context, name string) error
	Permissions(ctx context.Context) ([]roles.Permission, error)
	RecentChanges(ctx context.Context, limit int) ([]roles.Change, error)
	SavePermission(ctx context.Context, p roles.Permission, base int64) error
}

// A character of role content is up to 12 bytes of form body.
const maxRoleForm = 12*roles.MaxContent + 16<<10

//go:embed roles.html
var rolesPageSource string

var rolesPage = parsePage("roles", rolesPageSource)

type roleRow struct {
	roles.Role
	Versions []roles.Version
	// Newest is the version an edit builds on, 0 before the first.
	Newest int64
	// Text is what the editor opens with: the current content, or after a
	// refused save what the person had typed.
	Text      string
	Draft     bool
	DraftNote string
	Removable bool

	// Permission is the newest one, Revision 0 before the first.
	Permission roles.Permission
	Tools      []toolChoice
	Grades     []workGrade
}

// toolChoice is one box of a role's permission form.
type toolChoice struct {
	roles.Tool
	Checked bool
}

// workGrade is one work type routed to the role, with its grade.
type workGrade struct {
	Name  string
	Grade int
}

type rolesView struct {
	Notice     string
	Problem    string
	Roles      []roleRow
	WorkTypes  []roles.WorkType
	Changes    []roles.Change
	MaxContent int
}

// recentChanges is how many proposals the page lists.
const recentChanges = 20

func (h *handler) loadRoles(ctx context.Context) (rolesView, error) {
	v := rolesView{MaxContent: roles.MaxContent}
	all, err := h.roles.Roles(ctx)
	if err != nil {
		return v, err
	}
	versions, err := h.roles.Versions(ctx)
	if err != nil {
		return v, err
	}
	permissions, err := h.roles.Permissions(ctx)
	if err != nil {
		return v, err
	}
	if v.Changes, err = h.roles.RecentChanges(ctx, recentChanges); err != nil {
		return v, err
	}
	if v.WorkTypes, err = h.roles.WorkTypes(ctx); err != nil {
		return v, err
	}
	routed := map[string]bool{}
	for _, w := range v.WorkTypes {
		routed[w.Role] = true
	}
	for _, r := range all {
		row := roleRow{Role: r}
		for _, version := range versions {
			if version.Role == r.Name {
				row.Versions = append(row.Versions, version)
				row.Newest = max(row.Newest, version.Version)
			}
		}
		if r.Version != 0 {
			_, current, err := h.roles.Version(ctx, r.Name, r.Version)
			if err != nil {
				return v, err
			}
			row.Text = current.Content
		}
		for _, p := range permissions {
			if p.Role == r.Name {
				row.Permission = p
			}
		}
		for _, t := range h.tools {
			row.Tools = append(row.Tools, toolChoice{Tool: t, Checked: slices.Contains(row.Permission.Tools, t.Name)})
		}
		for _, w := range v.WorkTypes {
			if w.Role == r.Name {
				row.Grades = append(row.Grades, workGrade{Name: w.Name, Grade: row.Permission.Grade(w.Name)})
			}
		}
		row.Removable = len(row.Versions) == 0 && row.Permission.Revision == 0 && !routed[r.Name]
		v.Roles = append(v.Roles, row)
	}
	return v, nil
}

func (h *handler) renderRoles(w http.ResponseWriter, r *http.Request, status int, notice, problem string) {
	v, err := h.loadRoles(r.Context())
	if err != nil {
		slog.Error("admin page could not read the role database", "error", err)
		status = http.StatusBadGateway
		problem = "docstore에서 역할을 읽지 못했습니다: " + err.Error()
	}
	v.Notice, v.Problem = notice, problem
	if draft := r.PostForm.Get("content"); draft != "" && status != http.StatusOK {
		for i := range v.Roles {
			if v.Roles[i].Name == r.PostForm.Get("role") {
				v.Roles[i].Text, v.Roles[i].DraftNote, v.Roles[i].Draft = draft, r.PostForm.Get("note"), true
				// The draft was written over this version, so sending it again
				// must be refused again until the page is opened anew.
				v.Roles[i].Newest, _ = strconv.ParseInt(r.PostForm.Get("base"), 10, 64)
			}
		}
	}
	writePage(w, rolesPage, status, v)
}

func (h *handler) showRoles(w http.ResponseWriter, r *http.Request) {
	h.renderRoles(w, r, http.StatusOK, notices[r.URL.Query().Get("done")], "")
}

func (h *handler) showVersion(w http.ResponseWriter, r *http.Request) {
	version, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if err != nil || version < 1 {
		http.Error(w, "version must be a positive integer", http.StatusBadRequest)
		return
	}
	_, v, err := h.roles.Version(r.Context(), r.URL.Query().Get("role"), version)
	var refused tenancy.Invalid
	switch {
	case errors.As(err, &refused):
		http.Error(w, refused.Error(), http.StatusNotFound)
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadGateway)
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(v.Content))
	}
}

func (h *handler) roleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /roles", h.showRoles)
	mux.HandleFunc("GET /roles/version", h.showVersion)
	change := func(path, done string, apply func(ctx context.Context, f url.Values, by string) error) {
		mux.Handle("POST "+path, h.change(formPage{path: "/roles", limit: maxRoleForm, render: h.renderRoles}, done, apply))
	}
	change("/roles", "role-saved", func(ctx context.Context, f url.Values, _ string) error {
		return h.roles.SaveRole(ctx, f.Get("name"), f.Get("title"))
	})
	change("/roles/delete", "role-removed", func(ctx context.Context, f url.Values, _ string) error {
		return h.roles.RemoveRole(ctx, f.Get("name"))
	})
	change("/roles/versions", "version-saved", func(ctx context.Context, f url.Values, by string) error {
		base, err := strconv.ParseInt(f.Get("base"), 10, 64)
		if err != nil {
			return tenancy.Invalid("어느 버전에서 고친 것인지 알 수 없습니다. 화면을 다시 열어 주세요")
		}
		return h.roles.AddVersion(ctx, roles.Version{
			Role: f.Get("role"), Content: f.Get("content"), Note: f.Get("note"), CreatedBy: by,
		}, base)
	})
	change("/roles/current", "version-current", func(ctx context.Context, f url.Values, _ string) error {
		version, err := strconv.ParseInt(f.Get("version"), 10, 64)
		if err != nil {
			return tenancy.Invalid("버전은 숫자입니다")
		}
		return h.roles.SetCurrent(ctx, f.Get("role"), version)
	})
	change("/roles/permissions", "permission-saved", func(ctx context.Context, f url.Values, by string) error {
		base, err := strconv.ParseInt(f.Get("base"), 10, 64)
		if err != nil {
			return tenancy.Invalid("어느 권한에서 고친 것인지 알 수 없습니다. 화면을 다시 열어 주세요")
		}
		grades := map[string]int{}
		for key, values := range f {
			workType, ok := strings.CutPrefix(key, "grade:")
			if !ok || len(values) != 1 {
				continue
			}
			grade, err := strconv.Atoi(values[0])
			if err != nil {
				return tenancy.Invalid("등급은 숫자입니다")
			}
			grades[workType] = grade
		}
		return h.roles.SavePermission(ctx, roles.Permission{
			Role: f.Get("role"), Tools: f["tool"], Grades: grades, Note: f.Get("note"), CreatedBy: by,
		}, base)
	})
	change("/work-types", "work-type-saved", func(ctx context.Context, f url.Values, _ string) error {
		return h.roles.SaveWorkType(ctx, roles.WorkType{Name: f.Get("name"), Role: f.Get("role"), Description: f.Get("description")})
	})
	change("/work-types/delete", "work-type-removed", func(ctx context.Context, f url.Values, _ string) error {
		return h.roles.RemoveWorkType(ctx, f.Get("name"))
	})
}

func writePage(w http.ResponseWriter, t *template.Template, status int, v any) {
	var body bytes.Buffer
	if err := t.Execute(&body, v); err != nil {
		slog.Error("admin page template failed", "error", err)
		http.Error(w, "page error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}
