package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
)

// docstoreStub answers the assignment lookup from a map and records every
// other request, so a test sees exactly what reached the caller's data.
type docstoreStub struct {
	mu      sync.Mutex
	tenants map[string]string
	// shares maps "tenant/database" to its owner and access.
	shares   map[string][2]string
	down     bool
	data     []string
	refusals []string
}

func (s *docstoreStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		http.Error(w, "down", http.StatusServiceUnavailable)
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/_tenant/_system/") {
		s.data = append(s.data, r.Method+" "+r.URL.Path)
		switch {
		case strings.HasSuffix(r.URL.Path, "/_query"):
			_, _ = w.Write([]byte(`{"columns":[],"rows":[]}`))
		default:
			_, _ = w.Write([]byte(`{}`))
		}
		return
	}
	var body struct {
		SQL    string `json:"sql"`
		Params []any  `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	rows := [][]any{}
	switch {
	case strings.HasPrefix(body.SQL, "SELECT tenant FROM identity"):
		if tenant := s.tenants[body.Params[0].(string)]; tenant != "" {
			rows = append(rows, []any{tenant})
		}
	case strings.HasPrefix(body.SQL, "SELECT i.tenant"):
		if tenant := s.tenants[body.Params[1].(string)]; tenant != "" {
			place := [2]string{tenant, "write"}
			if share, ok := s.shares[tenant+"/"+body.Params[0].(string)]; ok {
				place = share
			}
			rows = append(rows, []any{tenant, place[0], place[1]})
		}
	case strings.HasPrefix(body.SQL, "INSERT INTO identity (identity, label, refused"):
		s.refusals = append(s.refusals, body.Params[0].(string))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"columns": []string{}, "rows": rows})
}

func newBackend(t *testing.T, stub *docstoreStub) *Backend {
	t.Helper()
	srv := httptest.NewServer(stub)
	t.Cleanup(srv.Close)
	t.Setenv("OPENSEARCH_ENDPOINT", srv.URL)
	client, err := opensearch.FromEnv(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return NewBackend(client, NewRegistry(client))
}

func everyCall(b *Backend, ctx context.Context) map[string]error {
	out := map[string]error{}
	_, out["search"] = b.Search(ctx, "q", nil, nil)
	_, out["put"] = b.PutDocument(ctx, "notes", nil, map[string]any{})
	_, out["delete"] = b.DeleteDocument(ctx, "notes", "1")
	_, out["query"] = b.SQLQuery(ctx, "ledger", "SELECT 1", nil, nil)
	_, out["exec"] = b.SQLExec(ctx, "ledger", "CREATE TABLE t (x)", nil)
	return out
}

func TestEveryCallRunsInTheCallersTenant(t *testing.T) {
	caller := JWT("user-1")
	stub := &docstoreStub{tenants: map[string]string{caller.Key: "team"}}
	b := newBackend(t, stub)
	for name, err := range everyCall(b, WithIdentity(context.Background(), caller)) {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(stub.data) != 5 {
		t.Fatalf("requests = %v, want 5", stub.data)
	}
	for _, got := range stub.data {
		if !strings.Contains(got, " /_tenant/team/") {
			t.Errorf("request outside the caller's tenant: %s", got)
		}
	}
}

func TestSharedDatabaseIsTheOwnersWithinTheGivenAccess(t *testing.T) {
	caller := JWT("user-1")
	stub := &docstoreStub{
		tenants: map[string]string{caller.Key: "team"},
		shares:  map[string][2]string{"team/seen": {"default", "read"}, "team/edited": {"default", "write"}},
	}
	b := newBackend(t, stub)
	ctx := WithIdentity(context.Background(), caller)
	query := func(name string) error {
		_, err := b.SQLQuery(ctx, name, "SELECT 1", nil, nil)
		return err
	}
	exec := func(name string) error {
		_, err := b.SQLExec(ctx, name, "DELETE FROM t", nil)
		return err
	}
	if err := exec("seen"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Errorf("write to a read-only share: err = %v", err)
	}
	if len(stub.data) != 0 {
		t.Fatalf("the refused write reached docstore: %v", stub.data)
	}
	for name, err := range map[string]error{
		"read share": query("seen"), "read of write share": query("edited"),
		"write share": exec("edited"), "own": exec("mine"),
	} {
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	slices.Sort(stub.data)
	want := []string{
		"POST /_tenant/default/_db/edited/_exec",
		"POST /_tenant/default/_db/edited/_query",
		"POST /_tenant/default/_db/seen/_query",
		"POST /_tenant/team/_db/mine/_exec",
	}
	if !slices.Equal(stub.data, want) {
		t.Errorf("requests = %v, want %v", stub.data, want)
	}
}

func TestUnassignedCallerIsRefusedAndRecorded(t *testing.T) {
	stub := &docstoreStub{tenants: map[string]string{"jwt:someone-else": "team"}}
	b := newBackend(t, stub)
	for _, id := range []Identity{JWT("stranger"), Anonymous} {
		stub.refusals = nil
		ctx := context.Background()
		if id != Anonymous {
			ctx = WithIdentity(ctx, id)
		}
		for name, err := range everyCall(b, ctx) {
			if err == nil || !strings.Contains(err.Error(), "tenant not assigned: caller "+id.Key) {
				t.Errorf("%s as %s: err = %v", name, id.Key, err)
			}
		}
		if len(stub.refusals) != 5 || stub.refusals[0] != id.Key {
			t.Errorf("recorded refusals = %v, want five of %s", stub.refusals, id.Key)
		}
	}
	if len(stub.data) != 0 {
		t.Errorf("a refused call reached docstore: %v", stub.data)
	}
}

func TestFailedLookupRefusesInsteadOfFallingBack(t *testing.T) {
	stub := &docstoreStub{down: true}
	b := newBackend(t, stub)
	for name, err := range everyCall(b, WithIdentity(context.Background(), JWT("user-1"))) {
		if err == nil || !strings.Contains(err.Error(), "lookup failed") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	stub.down = false
	stub.tenants = map[string]string{"jwt:user-1": "team"}
	if _, err := b.Search(WithIdentity(context.Background(), JWT("user-1")), "q", nil, nil); err != nil {
		t.Errorf("after the backend came back: %v", err)
	}
}

func TestAPIKeyIdentityFollowsTheKeyNotItsPosition(t *testing.T) {
	first, moved, other := APIKey("secret-a", "1"), APIKey("secret-a", "2"), APIKey("secret-b", "1")
	if first.Key != moved.Key {
		t.Errorf("moving a key changed its identity: %s, %s", first.Key, moved.Key)
	}
	if first.Key == other.Key {
		t.Error("two keys share an identity")
	}
	if strings.Contains(first.Key+first.Label, "secret") {
		t.Errorf("identity shows the key: %+v", first)
	}
}

func TestChangesAreCheckedBeforeTheyAreWritten(t *testing.T) {
	stub := &docstoreStub{}
	r := newBackend(t, stub).registry
	ctx := context.Background()
	for name, err := range map[string]error{
		"reserved tenant":     r.AddTenant(ctx, "_system", ""),
		"upper case":          r.AddTenant(ctx, "Team", ""),
		"path in name":        r.AddTenant(ctx, "a/b", ""),
		"long note":           r.AddTenant(ctx, "team", strings.Repeat("가", maxNote+1)),
		"unregistered tenant": r.Assign(ctx, "jwt:x", "nowhere", ""),
		"empty identity":      r.Assign(ctx, " ", DefaultTenant, ""),
		"remove default":      r.RemoveTenant(ctx, DefaultTenant),
		"unknown access":      r.SetShare(ctx, Share{Owner: "a", Database: "d", Tenant: "b", Access: "admin"}),
		"share with owner":    r.SetShare(ctx, Share{Owner: "a", Database: "d", Tenant: "a", Access: ReadOnly}),
	} {
		var refused Invalid
		if !errors.As(err, &refused) {
			t.Errorf("%s: err = %v, want Invalid", name, err)
		}
	}
}
