package tenancy

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
)

const (
	// DefaultTenant holds everything written before tenants existed.
	DefaultTenant = "default"

	// SystemTenant holds what the server itself keeps. No identity can be given
	// it (tenantName refuses a leading underscore), so db_exec cannot reach it.
	SystemTenant = "_system"
	database     = "tenancy"

	maxNote = 200
)

var tenantName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Invalid is a change refused for what it asks, not for a failing backend. Its
// text is shown on the admin page.
type Invalid string

func (e Invalid) Error() string { return string(e) }

func invalid(format string, args ...any) error { return Invalid(fmt.Sprintf(format, args...)) }

// Assignment is one known identity. Tenant is empty while nobody assigned one.
type Assignment struct {
	Identity      string
	Label         string
	Note          string
	Tenant        string
	Refused       int64
	LastRefusedAt time.Time
}

// Tenant is one registered tenant.
type Tenant struct {
	Name       string
	Note       string
	Identities int64
}

// Access is what a share lets the other tenant do with a database.
type Access string

const (
	ReadOnly  Access = "read"
	ReadWrite Access = "write"
)

// Share opens one tenant's SQL database to another tenant, under the same name.
type Share struct {
	Owner    string
	Database string
	Tenant   string
	Access   Access
}

// RegistryBackend is the docstore the assignments live in.
type RegistryBackend interface {
	opensearch.SQLService
	Tenants(ctx context.Context) ([]opensearch.TenantUsage, error)
}

// Registry reads and writes the assignments.
type Registry struct {
	sql RegistryBackend
	now func() time.Time

	mu    sync.Mutex
	ready bool
}

// NewRegistry keeps the assignments in a database of sql's backend.
func NewRegistry(sql RegistryBackend) *Registry {
	return &Registry{sql: sql, now: time.Now}
}

const schema = `BEGIN;
CREATE TABLE IF NOT EXISTS tenant (
  name TEXT PRIMARY KEY,
  note TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS identity (
  identity TEXT PRIMARY KEY,
  label TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  tenant TEXT REFERENCES tenant(name),
  refused INTEGER NOT NULL DEFAULT 0,
  last_refused_at TEXT
);
CREATE TABLE IF NOT EXISTS share (
  tenant TEXT NOT NULL REFERENCES tenant(name),
  database TEXT NOT NULL,
  owner TEXT NOT NULL REFERENCES tenant(name),
  access TEXT NOT NULL CHECK (access IN ('read', 'write')),
  PRIMARY KEY (tenant, database),
  CHECK (owner <> tenant)
);
INSERT OR IGNORE INTO tenant (name, note) VALUES ('default', '테넌트 도입 전부터 있던 데이터');
COMMIT;`

func scoped(ctx context.Context) context.Context {
	return opensearch.WithTenant(ctx, SystemTenant)
}

func (r *Registry) ensure(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ready {
		return nil
	}
	if _, err := r.sql.SQLExec(scoped(ctx), database, schema, nil); err != nil {
		return fmt.Errorf("prepare the tenancy database: %w", err)
	}
	r.ready = true
	return nil
}

func (r *Registry) query(ctx context.Context, statement string, params ...any) ([][]json.RawMessage, error) {
	if err := r.ensure(ctx); err != nil {
		return nil, err
	}
	if params == nil {
		params = []any{}
	}
	rows := opensearch.MaxSQLMaxRows
	result, err := r.sql.SQLQuery(scoped(ctx), database, statement, params, &rows)
	if err != nil {
		return nil, err
	}
	return result.Rows, nil
}

func (r *Registry) exec(ctx context.Context, statement string, params ...any) (int64, error) {
	if err := r.ensure(ctx); err != nil {
		return 0, err
	}
	result, err := r.sql.SQLExec(scoped(ctx), database, statement, params)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected, nil
}

func scan(row []json.RawMessage, into ...any) error {
	if len(row) != len(into) {
		return fmt.Errorf("tenancy database returned %d columns, expected %d", len(row), len(into))
	}
	for i := range into {
		if err := json.Unmarshal(row[i], into[i]); err != nil {
			return fmt.Errorf("tenancy database column %d: %w", i, err)
		}
	}
	return nil
}

// TenantOf returns the tenant assigned to identity, or "" when there is none.
func (r *Registry) TenantOf(ctx context.Context, identity string) (string, error) {
	rows, err := r.query(ctx, `SELECT tenant FROM identity WHERE identity = ? AND tenant IS NOT NULL`, identity)
	if err != nil || len(rows) == 0 {
		return "", err
	}
	var tenant string
	if err := scan(rows[0], &tenant); err != nil {
		return "", err
	}
	return tenant, nil
}

// Placement is where a caller's database call goes.
type Placement struct {
	// Tenant is the caller's own, "" when none is assigned.
	Tenant string
	// Owner is the tenant holding the database: Tenant, unless it is shared.
	Owner  string
	Access Access
}

// PlacementOf resolves the caller's tenant and, when that tenant was given
// another one's database under this name, the database's owner.
func (r *Registry) PlacementOf(ctx context.Context, identity, name string) (Placement, error) {
	rows, err := r.query(ctx, `SELECT i.tenant, coalesce(s.owner, i.tenant), coalesce(s.access, 'write')
FROM identity i LEFT JOIN share s ON s.tenant = i.tenant AND s.database = ?
WHERE i.identity = ? AND i.tenant IS NOT NULL`, name, identity)
	if err != nil || len(rows) == 0 {
		return Placement{}, err
	}
	var p Placement
	if err := scan(rows[0], &p.Tenant, &p.Owner, &p.Access); err != nil {
		return Placement{}, err
	}
	return p, nil
}

// RecordRefusal leaves an unassigned caller on the admin page.
func (r *Registry) RecordRefusal(ctx context.Context, id Identity) error {
	_, err := r.exec(ctx, `INSERT INTO identity (identity, label, refused, last_refused_at) VALUES (?, ?, 1, ?)
ON CONFLICT (identity) DO UPDATE SET label = excluded.label, refused = refused + 1, last_refused_at = excluded.last_refused_at`,
		id.Key, id.Label, r.now().UTC().Format(time.RFC3339))
	return err
}

// Assignments lists the known identities, unassigned ones first.
func (r *Registry) Assignments(ctx context.Context) ([]Assignment, error) {
	rows, err := r.query(ctx, `SELECT identity, label, note, coalesce(tenant, ''), refused, coalesce(last_refused_at, '')
FROM identity ORDER BY tenant IS NOT NULL, identity`)
	if err != nil {
		return nil, err
	}
	out := make([]Assignment, 0, len(rows))
	for _, row := range rows {
		var a Assignment
		var refusedAt string
		if err := scan(row, &a.Identity, &a.Label, &a.Note, &a.Tenant, &a.Refused, &refusedAt); err != nil {
			return nil, err
		}
		if refusedAt != "" {
			if a.LastRefusedAt, err = time.Parse(time.RFC3339, refusedAt); err != nil {
				return nil, fmt.Errorf("tenancy database: last_refused_at of %s: %w", a.Identity, err)
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// Tenants lists the registered tenants with how many identities each has.
func (r *Registry) Tenants(ctx context.Context) ([]Tenant, error) {
	rows, err := r.query(ctx, `SELECT t.name, t.note, (SELECT count(*) FROM identity i WHERE i.tenant = t.name)
FROM tenant t ORDER BY t.name <> 'default', t.name`)
	if err != nil {
		return nil, err
	}
	out := make([]Tenant, 0, len(rows))
	for _, row := range rows {
		var t Tenant
		if err := scan(row, &t.Name, &t.Note, &t.Identities); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func checkNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) > maxNote {
		return "", invalid("메모는 %d자까지입니다", maxNote)
	}
	return note, nil
}

// Assign gives identity a tenant, replacing any earlier one. An empty tenant
// takes the assignment away: the identity's calls are refused again.
func (r *Registry) Assign(ctx context.Context, identity, tenant, note string) error {
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return invalid("신원이 비어 있습니다")
	}
	note, err := checkNote(note)
	if err != nil {
		return err
	}
	var value any
	if tenant != "" {
		rows, err := r.query(ctx, `SELECT 1 FROM tenant WHERE name = ?`, tenant)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return invalid("등록되지 않은 테넌트입니다: %s", tenant)
		}
		value = tenant
	}
	_, err = r.exec(ctx, `INSERT INTO identity (identity, tenant, note) VALUES (?, ?, ?)
ON CONFLICT (identity) DO UPDATE SET tenant = excluded.tenant, note = excluded.note`, identity, value, note)
	return err
}

// Forget removes identity from the list. Its calls are refused, and the next
// one puts it back as unassigned.
func (r *Registry) Forget(ctx context.Context, identity string) error {
	_, err := r.exec(ctx, `DELETE FROM identity WHERE identity = ?`, identity)
	return err
}

// AddTenant registers a tenant, or updates its note.
func (r *Registry) AddTenant(ctx context.Context, name, note string) error {
	name = strings.TrimSpace(name)
	if !tenantName.MatchString(name) {
		return invalid("테넌트 이름은 영문 소문자·숫자로 시작하고 소문자·숫자·-·_ 로 64자까지입니다")
	}
	note, err := checkNote(note)
	if err != nil {
		return err
	}
	_, err = r.exec(ctx, `INSERT INTO tenant (name, note) VALUES (?, ?)
ON CONFLICT (name) DO UPDATE SET note = excluded.note`, name, note)
	return err
}

// Shares lists every share.
func (r *Registry) Shares(ctx context.Context) ([]Share, error) {
	rows, err := r.query(ctx, `SELECT owner, database, tenant, access FROM share ORDER BY owner, database, tenant`)
	if err != nil {
		return nil, err
	}
	out := make([]Share, 0, len(rows))
	for _, row := range rows {
		var s Share
		if err := scan(row, &s.Owner, &s.Database, &s.Tenant, &s.Access); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// SetShare opens a database to another tenant, or changes its access.
func (r *Registry) SetShare(ctx context.Context, s Share) error {
	if s.Access != ReadOnly && s.Access != ReadWrite {
		return invalid("권한은 읽기 전용이나 읽기·쓰기 중 하나입니다")
	}
	if s.Owner == s.Tenant {
		return invalid("소유한 테넌트에는 공유할 필요가 없습니다")
	}
	for _, name := range []string{s.Owner, s.Tenant} {
		rows, err := r.query(ctx, `SELECT 1 FROM tenant WHERE name = ?`, name)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return invalid("등록되지 않은 테넌트입니다: %s", name)
		}
	}
	usage, err := r.sql.Tenants(ctx)
	if err != nil {
		return err
	}
	holds := func(tenant string) bool {
		return slices.ContainsFunc(usage, func(u opensearch.TenantUsage) bool {
			return u.Tenant == tenant && slices.Contains(u.Databases, s.Database)
		})
	}
	if !holds(s.Owner) {
		return invalid("%s 테넌트에 %s DB가 없습니다", s.Owner, s.Database)
	}
	// A shared database is called by its own name, so the name must be free.
	if holds(s.Tenant) {
		return invalid("%s 테넌트에 이미 같은 이름의 DB가 있어 %s DB를 공유할 수 없습니다", s.Tenant, s.Database)
	}
	n, err := r.exec(ctx, `INSERT INTO share (owner, database, tenant, access) VALUES (?, ?, ?, ?)
ON CONFLICT (tenant, database) DO UPDATE SET access = excluded.access WHERE owner = excluded.owner`,
		s.Owner, s.Database, s.Tenant, string(s.Access))
	if err != nil {
		return err
	}
	if n == 0 {
		return invalid("%s 테넌트는 이미 다른 테넌트의 %s DB를 공유받고 있습니다", s.Tenant, s.Database)
	}
	return nil
}

// RemoveShare closes a database to a tenant again. The database stays.
func (r *Registry) RemoveShare(ctx context.Context, owner, name, tenant string) error {
	_, err := r.exec(ctx, `DELETE FROM share WHERE owner = ? AND database = ? AND tenant = ?`, owner, name, tenant)
	return err
}

// RemoveTenant unregisters a tenant nobody is assigned to and that is on
// neither side of a share. Its data stays.
func (r *Registry) RemoveTenant(ctx context.Context, name string) error {
	if name == DefaultTenant {
		return invalid("%s 테넌트는 지울 수 없습니다", DefaultTenant)
	}
	n, err := r.exec(ctx, `DELETE FROM tenant WHERE name = ?1
AND NOT EXISTS (SELECT 1 FROM identity WHERE tenant = ?1)
AND NOT EXISTS (SELECT 1 FROM share WHERE ?1 IN (owner, tenant))`, name)
	if err != nil {
		return err
	}
	if n == 0 {
		return invalid("%s 테넌트가 없거나, 아직 배정된 신원이나 DB 공유가 있습니다", name)
	}
	return nil
}
