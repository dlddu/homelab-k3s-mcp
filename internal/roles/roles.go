// Package roles keeps the agents' roles: what each one is told, in versions
// that only ever accumulate, what each may do, in revisions that accumulate the
// same way, and which session works as which version. They
// live in a docstore SQL database no db_* call can reach. People change them on
// the admin page (internal/admin); the role_* tools read them and bind sessions.
package roles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

const (
	database = "role"

	// MaxContent bounds a version, in characters. The whole text stands in the
	// system instructions of every session of the role, so each one pays for it.
	MaxContent = 8000

	maxTitle = 60
	maxNote  = 200
)

var (
	slug     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	toolName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

// Grades a work type can run at (design: 권한과 자율성 등급). Grade 0 opens only
// the read-only tools of the role's list; grade 1 opens the whole list, each
// tool behind whatever approval the server already asks for it.
const (
	GradeRead     = 0
	GradeApproved = 1
)

// ReadTool is the one tool every role session may call whatever its
// permission: without it a session could not learn what it is.
const ReadTool = "role_get"

// ErrNoBinding means the session was not started as a role.
var ErrNoBinding = errors.New("this session has no role: it was not started with role_session_start")

func invalid(format string, args ...any) error {
	return tenancy.Invalid(fmt.Sprintf(format, args...))
}

// Role is one role. Version is the current one, 0 while nothing is written.
type Role struct {
	Name    string
	Title   string
	Version int64
}

// Version is one immutable text of a role. Lists leave Content empty.
type Version struct {
	Role      string
	Version   int64
	Content   string
	Note      string
	CreatedBy string
	CreatedAt time.Time
}

// WorkType routes one kind of work to the role that does it.
type WorkType struct {
	Name        string
	Role        string
	Description string
}

// Tool is one tool a permission can name.
type Tool struct {
	Name     string
	ReadOnly bool
}

// Permission is what a role may do. Unlike a version it is not pinned to a
// session: every call of every session of the role is checked against the
// newest revision, so taking a tool away takes it away at once.
type Permission struct {
	Role     string
	Revision int64
	// Tools the role may call, sorted.
	Tools []string
	// Grades maps a work type to its grade. A work type missing here is at
	// GradeRead, so a route moved to this role starts with read-only tools.
	Grades    map[string]int
	Note      string
	CreatedBy string
	CreatedAt time.Time
}

// Grade is the grade sessions of workType run at.
func (p Permission) Grade(workType string) int { return p.Grades[workType] }

// Binding is the role version a session works as, for as long as it lives.
type Binding struct {
	Session   string
	Role      string
	Version   int64
	WorkType  string
	StartedBy string
	StartedAt time.Time
}

// Store reads and writes the roles.
type Store struct {
	sql opensearch.SQLService
	now func() time.Time

	mu    sync.Mutex
	ready bool
}

// NewStore keeps the roles in a database of sql's backend.
func NewStore(sql opensearch.SQLService) *Store {
	return &Store{sql: sql, now: time.Now}
}

// The triggers hold the two promises the rest of the server relies on even
// against a later statement written without them in mind: a version never
// changes once a session may have read it, and a session never changes roles.
// Writing a version is also what makes it current, in one step.
const schema = `BEGIN;
CREATE TABLE IF NOT EXISTS role (
  name TEXT PRIMARY KEY,
  title TEXT NOT NULL,
  current INTEGER,
  FOREIGN KEY (name, current) REFERENCES role_version(role, version)
);
CREATE TABLE IF NOT EXISTS role_version (
  role TEXT NOT NULL REFERENCES role(name),
  version INTEGER NOT NULL,
  content TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  PRIMARY KEY (role, version)
);
CREATE TABLE IF NOT EXISTS work_type (
  name TEXT PRIMARY KEY,
  role TEXT NOT NULL REFERENCES role(name),
  description TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS role_session (
  session TEXT PRIMARY KEY,
  role TEXT NOT NULL,
  version INTEGER NOT NULL,
  work_type TEXT NOT NULL,
  started_by TEXT NOT NULL,
  started_at TEXT NOT NULL,
  FOREIGN KEY (role, version) REFERENCES role_version(role, version)
);
CREATE TABLE IF NOT EXISTS role_permission (
  role TEXT NOT NULL REFERENCES role(name),
  revision INTEGER NOT NULL,
  tools TEXT NOT NULL,
  grades TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  PRIMARY KEY (role, revision)
);
CREATE TRIGGER IF NOT EXISTS role_permission_is_immutable BEFORE UPDATE ON role_permission
BEGIN SELECT RAISE(ABORT, 'a permission revision never changes'); END;
CREATE TRIGGER IF NOT EXISTS role_permission_is_kept BEFORE DELETE ON role_permission
BEGIN SELECT RAISE(ABORT, 'a permission revision is never deleted'); END;
CREATE TABLE IF NOT EXISTS role_change (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  role TEXT NOT NULL REFERENCES role(name),
  kind TEXT NOT NULL CHECK (kind IN ('version', 'permission')),
  base INTEGER NOT NULL,
  payload TEXT NOT NULL,
  reason TEXT NOT NULL,
  proposed_by TEXT NOT NULL,
  proposed_at TEXT NOT NULL,
  approval_id TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK (status IN ('pending', 'applying', 'applied', 'rejected', 'expired', 'refused', 'failed')),
  status_note TEXT NOT NULL DEFAULT '',
  settled_at TEXT NOT NULL DEFAULT ''
);
CREATE TRIGGER IF NOT EXISTS role_change_is_frozen
BEFORE UPDATE OF role, kind, base, payload, reason, proposed_by, proposed_at, approval_id ON role_change
BEGIN SELECT RAISE(ABORT, 'a change proposal never changes once made'); END;
CREATE TRIGGER IF NOT EXISTS role_change_moves_forward BEFORE UPDATE OF status ON role_change
WHEN NOT ((OLD.status = 'pending' AND NEW.status IN ('applying', 'rejected', 'expired', 'refused'))
  OR (OLD.status = 'applying' AND NEW.status IN ('applied', 'failed')))
BEGIN SELECT RAISE(ABORT, 'a change proposal only moves forward'); END;
CREATE TRIGGER IF NOT EXISTS role_change_is_kept BEFORE DELETE ON role_change
BEGIN SELECT RAISE(ABORT, 'a change proposal is never deleted'); END;
CREATE TRIGGER IF NOT EXISTS role_version_becomes_current AFTER INSERT ON role_version
BEGIN UPDATE role SET current = NEW.version WHERE name = NEW.role; END;
CREATE TRIGGER IF NOT EXISTS role_version_is_immutable BEFORE UPDATE ON role_version
BEGIN SELECT RAISE(ABORT, 'a role version never changes'); END;
CREATE TRIGGER IF NOT EXISTS role_version_is_kept BEFORE DELETE ON role_version
BEGIN SELECT RAISE(ABORT, 'a role version is never deleted'); END;
CREATE TRIGGER IF NOT EXISTS role_session_is_immutable BEFORE UPDATE ON role_session
BEGIN SELECT RAISE(ABORT, 'a session never changes roles'); END;
CREATE TRIGGER IF NOT EXISTS role_session_is_kept BEFORE DELETE ON role_session
BEGIN SELECT RAISE(ABORT, 'a session never changes roles'); END;
COMMIT;`

func scoped(ctx context.Context) context.Context {
	return opensearch.WithTenant(ctx, tenancy.SystemTenant)
}

func (s *Store) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready {
		return nil
	}
	if _, err := s.sql.SQLExec(scoped(ctx), database, schema, nil); err != nil {
		return fmt.Errorf("prepare the role database: %w", err)
	}
	s.ready = true
	return nil
}

func (s *Store) query(ctx context.Context, statement string, params ...any) ([][]json.RawMessage, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	if params == nil {
		params = []any{}
	}
	rows := opensearch.MaxSQLMaxRows
	result, err := s.sql.SQLQuery(scoped(ctx), database, statement, params, &rows)
	if err != nil {
		return nil, err
	}
	if result.Truncated {
		return nil, errors.New("role database answered with only part of the rows")
	}
	return result.Rows, nil
}

func (s *Store) exec(ctx context.Context, statement string, params ...any) (int64, error) {
	if err := s.ensure(ctx); err != nil {
		return 0, err
	}
	result, err := s.sql.SQLExec(scoped(ctx), database, statement, params)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected, nil
}

func (s *Store) stamp() string { return s.now().UTC().Format(time.RFC3339) }

func scan(row []json.RawMessage, into ...any) error {
	if len(row) != len(into) {
		return fmt.Errorf("role database returned %d columns, expected %d", len(row), len(into))
	}
	for i := range into {
		if err := json.Unmarshal(row[i], into[i]); err != nil {
			return fmt.Errorf("role database column %d: %w", i, err)
		}
	}
	return nil
}

func collect[T any](rows [][]json.RawMessage, fields func(*T) []any) ([]T, error) {
	out := make([]T, len(rows))
	for i, row := range rows {
		if err := scan(row, fields(&out[i])...); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Roles lists every role.
func (s *Store) Roles(ctx context.Context) ([]Role, error) {
	rows, err := s.query(ctx, `SELECT name, title, coalesce(current, 0) FROM role ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(r *Role) []any { return []any{&r.Name, &r.Title, &r.Version} })
}

// WorkTypes lists the routes from work to roles.
func (s *Store) WorkTypes(ctx context.Context) ([]WorkType, error) {
	rows, err := s.query(ctx, `SELECT name, role, description FROM work_type ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(w *WorkType) []any { return []any{&w.Name, &w.Role, &w.Description} })
}

const versionColumns = `role, version, note, created_by, created_at`

func (v *Version) fields() []any {
	return []any{&v.Role, &v.Version, &v.Note, &v.CreatedBy, &v.CreatedAt}
}

// Versions lists every version of every role, newest first, without content.
func (s *Store) Versions(ctx context.Context) ([]Version, error) {
	rows, err := s.query(ctx, `SELECT `+versionColumns+` FROM role_version ORDER BY role, version DESC`)
	if err != nil {
		return nil, err
	}
	return collect(rows, (*Version).fields)
}

// Version reads one version with its content; version 0 is the current one.
func (s *Store) Version(ctx context.Context, role string, version int64) (Role, Version, error) {
	rows, err := s.query(ctx, `SELECT r.name, r.title, coalesce(r.current, 0), v.role, v.version, v.note, v.created_by, v.created_at, v.content
FROM role r JOIN role_version v ON v.role = r.name AND v.version = CASE ?2 WHEN 0 THEN r.current ELSE ?2 END
WHERE r.name = ?1`, role, version)
	if err != nil {
		return Role{}, Version{}, err
	}
	if len(rows) == 0 {
		if version == 0 {
			return Role{}, Version{}, invalid("no role %q with anything written", role)
		}
		return Role{}, Version{}, invalid("no version %d of role %q", version, role)
	}
	var r Role
	var v Version
	err = scan(rows[0], append(append([]any{&r.Name, &r.Title, &r.Version}, v.fields()...), &v.Content)...)
	return r, v, err
}

// Route returns the role that does workType, at its current version.
func (s *Store) Route(ctx context.Context, workType string) (Role, error) {
	rows, err := s.query(ctx, `SELECT r.name, r.title, coalesce(r.current, 0)
FROM work_type w JOIN role r ON r.name = w.role WHERE w.name = ?`, workType)
	if err != nil {
		return Role{}, err
	}
	if len(rows) == 0 {
		return Role{}, invalid("no work type %q; role_get lists the ones there are", workType)
	}
	var r Role
	if err := scan(rows[0], &r.Name, &r.Title, &r.Version); err != nil {
		return Role{}, err
	}
	if r.Version == 0 {
		return Role{}, invalid("role %q does work type %q but nothing is written for it yet", r.Name, workType)
	}
	return r, nil
}

// Bind records what a new session works as. A session is bound once.
func (s *Store) Bind(ctx context.Context, b Binding) error {
	if b.Session == "" {
		return errors.New("the session has no id")
	}
	_, err := s.exec(ctx, `INSERT INTO role_session (session, role, version, work_type, started_by, started_at) VALUES (?, ?, ?, ?, ?, ?)`,
		b.Session, b.Role, b.Version, b.WorkType, b.StartedBy, s.stamp())
	return err
}

// BindingOf returns what session works as, or ErrNoBinding.
func (s *Store) BindingOf(ctx context.Context, session string) (Binding, error) {
	rows, err := s.query(ctx, `SELECT session, role, version, work_type, started_by, started_at FROM role_session WHERE session = ?`, session)
	if err != nil {
		return Binding{}, err
	}
	if len(rows) == 0 {
		return Binding{}, ErrNoBinding
	}
	var b Binding
	err = scan(rows[0], &b.Session, &b.Role, &b.Version, &b.WorkType, &b.StartedBy, &b.StartedAt)
	return b, err
}

func checkText(what, value string, limit int) (string, error) {
	value = strings.TrimSpace(value)
	if !utf8.ValidString(value) {
		return "", invalid("%s에 읽을 수 없는 문자가 있습니다", what)
	}
	if n := utf8.RuneCountInString(value); n > limit {
		return "", invalid("%s은(는) %d자까지입니다 (지금 %d자)", what, limit, n)
	}
	return value, nil
}

func checkSlug(what, value string) (string, error) {
	value = strings.TrimSpace(value)
	if !slug.MatchString(value) {
		return "", invalid("%s은(는) 영문 소문자·숫자로 시작하고 소문자·숫자·- 로 40자까지입니다", what)
	}
	return value, nil
}

// SaveRole registers a role, or changes its title.
func (s *Store) SaveRole(ctx context.Context, name, title string) error {
	name, err := checkSlug("역할 이름", name)
	if err != nil {
		return err
	}
	if title, err = checkText("표시 이름", title, maxTitle); err != nil {
		return err
	}
	if title == "" {
		return invalid("표시 이름이 비어 있습니다")
	}
	_, err = s.exec(ctx, `INSERT INTO role (name, title) VALUES (?, ?)
ON CONFLICT (name) DO UPDATE SET title = excluded.title`, name, title)
	return err
}

// RemoveRole takes back a role nothing was ever written for.
func (s *Store) RemoveRole(ctx context.Context, name string) error {
	n, err := s.exec(ctx, `DELETE FROM role WHERE name = ?1
AND NOT EXISTS (SELECT 1 FROM role_version WHERE role = ?1)
AND NOT EXISTS (SELECT 1 FROM role_permission WHERE role = ?1)
AND NOT EXISTS (SELECT 1 FROM role_change WHERE role = ?1)
AND NOT EXISTS (SELECT 1 FROM work_type WHERE role = ?1)`, name)
	if err != nil {
		return err
	}
	if n == 0 {
		return invalid("%s 역할이 없거나, 이미 내용·권한·작업 종류·변경 제안이 있어 지울 수 없습니다", name)
	}
	return nil
}

// AddVersion writes the next version of a role and makes it current. base is
// the newest version the writer had seen, so two edits of one text cannot
// silently drop each other.
func (s *Store) AddVersion(ctx context.Context, v Version, base int64) error {
	// A browser submits a textarea with CRLF line ends.
	content, err := checkText("내용", strings.ReplaceAll(v.Content, "\r\n", "\n"), MaxContent)
	if err != nil {
		return err
	}
	if content == "" {
		return invalid("내용이 비어 있습니다")
	}
	note, err := checkText("바꾼 이유", v.Note, maxNote)
	if err != nil {
		return err
	}
	n, err := s.exec(ctx, `INSERT INTO role_version (role, version, content, note, created_by, created_at)
SELECT r.name, ?2 + 1, ?3, ?4, ?5, ?6 FROM role r
WHERE r.name = ?1 AND (SELECT coalesce(max(version), 0) FROM role_version WHERE role = ?1) = ?2`,
		v.Role, base, content, note, v.CreatedBy, s.stamp())
	if err != nil {
		return err
	}
	if n == 0 {
		return invalid("%s 역할이 없거나, 그사이 다른 변경이 저장됐습니다. 다시 열어 최신 내용에서 고쳐 주세요", v.Role)
	}
	return nil
}

// SetCurrent makes an existing version the one new sessions start with.
func (s *Store) SetCurrent(ctx context.Context, role string, version int64) error {
	n, err := s.exec(ctx, `UPDATE role SET current = ?2
WHERE name = ?1 AND EXISTS (SELECT 1 FROM role_version WHERE role = ?1 AND version = ?2)`, role, version)
	if err != nil {
		return err
	}
	if n == 0 {
		return invalid("%s 역할에 버전 %d이(가) 없습니다", role, version)
	}
	return nil
}

// SaveWorkType routes a kind of work to a role, replacing any earlier route.
func (s *Store) SaveWorkType(ctx context.Context, w WorkType) error {
	name, err := checkSlug("작업 종류", w.Name)
	if err != nil {
		return err
	}
	description, err := checkText("설명", w.Description, maxNote)
	if err != nil {
		return err
	}
	n, err := s.exec(ctx, `INSERT INTO work_type (name, role, description)
SELECT ?1, name, ?3 FROM role WHERE name = ?2
ON CONFLICT (name) DO UPDATE SET role = excluded.role, description = excluded.description`, name, w.Role, description)
	if err != nil {
		return err
	}
	if n == 0 {
		return invalid("등록되지 않은 역할입니다: %s", w.Role)
	}
	return nil
}

// RemoveWorkType removes a route. Sessions already started keep their role.
func (s *Store) RemoveWorkType(ctx context.Context, name string) error {
	_, err := s.exec(ctx, `DELETE FROM work_type WHERE name = ?`, name)
	return err
}

const permissionColumns = `role, revision, tools, grades, note, created_by, created_at`

func scanPermission(row []json.RawMessage) (Permission, error) {
	var p Permission
	var tools, grades string
	if err := scan(row, &p.Role, &p.Revision, &tools, &grades, &p.Note, &p.CreatedBy, &p.CreatedAt); err != nil {
		return Permission{}, err
	}
	if err := json.Unmarshal([]byte(tools), &p.Tools); err != nil {
		return Permission{}, fmt.Errorf("role %s permission %d tools: %w", p.Role, p.Revision, err)
	}
	if err := json.Unmarshal([]byte(grades), &p.Grades); err != nil {
		return Permission{}, fmt.Errorf("role %s permission %d grades: %w", p.Role, p.Revision, err)
	}
	return p, nil
}

// Permissions lists the newest permission of every role that has one.
func (s *Store) Permissions(ctx context.Context) ([]Permission, error) {
	rows, err := s.query(ctx, `SELECT `+permissionColumns+` FROM role_permission p
WHERE revision = (SELECT max(revision) FROM role_permission WHERE role = p.role) ORDER BY role`)
	if err != nil {
		return nil, err
	}
	out := make([]Permission, 0, len(rows))
	for _, row := range rows {
		p, err := scanPermission(row)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// CurrentPermission is the newest permission of role; false when none was
// ever written, which leaves the role nothing but ReadTool.
func (s *Store) CurrentPermission(ctx context.Context, role string) (Permission, bool, error) {
	rows, err := s.query(ctx, `SELECT `+permissionColumns+` FROM role_permission
WHERE role = ? ORDER BY revision DESC LIMIT 1`, role)
	if err != nil || len(rows) == 0 {
		return Permission{}, false, err
	}
	p, err := scanPermission(rows[0])
	return p, err == nil, err
}

// NormalizePermission checks a permission's tools and grades and returns its
// tools sorted and once each.
func NormalizePermission(p Permission) (Permission, error) {
	tools := make([]string, 0, len(p.Tools))
	for _, t := range p.Tools {
		t = strings.TrimSpace(t)
		if !toolName.MatchString(t) {
			return Permission{}, invalid("도구 이름이 올바르지 않습니다: %q", t)
		}
		if !slices.Contains(tools, t) {
			tools = append(tools, t)
		}
	}
	slices.Sort(tools)
	grades := map[string]int{}
	for workType, grade := range p.Grades {
		if !slug.MatchString(workType) {
			return Permission{}, invalid("작업 종류 이름이 올바르지 않습니다: %q", workType)
		}
		if grade != GradeRead && grade != GradeApproved {
			return Permission{}, invalid("%s 작업 종류의 등급은 0이나 1입니다 (받은 값 %d)", workType, grade)
		}
		grades[workType] = grade
	}
	p.Tools, p.Grades = tools, grades
	return p, nil
}

// Narrows reports whether next opens nothing that current does not: no tool
// current lacks, no work type at a higher grade. A narrowing needs no
// approval (design: 권한을 줄이는 변경은 승인 없이 바로).
func Narrows(current, next Permission) bool {
	for _, t := range next.Tools {
		if !slices.Contains(current.Tools, t) {
			return false
		}
	}
	for workType, grade := range next.Grades {
		if grade > current.Grade(workType) {
			return false
		}
	}
	return true
}

// SavePermission writes the next permission of a role. base is the newest
// revision the writer had seen, as for AddVersion.
func (s *Store) SavePermission(ctx context.Context, p Permission, base int64) error {
	p, err := NormalizePermission(p)
	if err != nil {
		return err
	}
	tools, grades := p.Tools, p.Grades
	note, err := checkText("바꾼 이유", p.Note, maxNote)
	if err != nil {
		return err
	}
	toolsJSON, err := json.Marshal(tools)
	if err != nil {
		return err
	}
	gradesJSON, err := json.Marshal(grades)
	if err != nil {
		return err
	}
	n, err := s.exec(ctx, `INSERT INTO role_permission (role, revision, tools, grades, note, created_by, created_at)
SELECT r.name, ?2 + 1, ?3, ?4, ?5, ?6, ?7 FROM role r
WHERE r.name = ?1 AND (SELECT coalesce(max(revision), 0) FROM role_permission WHERE role = ?1) = ?2`,
		p.Role, base, string(toolsJSON), string(gradesJSON), note, p.CreatedBy, s.stamp())
	if err != nil {
		return err
	}
	if n == 0 {
		return invalid("%s 역할이 없거나, 그사이 다른 권한 변경이 저장됐습니다. 다시 열어 최신 권한에서 고쳐 주세요", p.Role)
	}
	return nil
}
