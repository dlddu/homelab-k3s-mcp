package roles

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

func TestCallerIsBelievedOnlyWhereItCannotBeForged(t *testing.T) {
	for name, tc := range map[string]struct {
		identity tenancy.Identity
		header   string
		owner    bool
		session  string
		refused  bool
	}{
		"signed in":                       {identity: tenancy.JWT("me"), owner: true},
		"signed in, with a session name":  {identity: tenancy.JWT("me"), header: "s-1", owner: true},
		"sidecar":                         {identity: tenancy.APIKey("k", "1"), header: "s-1", session: "s-1"},
		"API key outside a session":       {identity: tenancy.APIKey("k", "1"), refused: true},
		"workflow":                        {identity: tenancy.GitHubOIDC("o/r/w"), refused: true},
		"workflow naming a session":       {identity: tenancy.GitHubOIDC("o/r/w"), header: "s-1", refused: true},
		"no authentication":               {identity: tenancy.Anonymous, owner: true},
		"no authentication, in a session": {identity: tenancy.Anonymous, header: "s-1", session: "s-1"},
	} {
		got, err := CallerOf(tenancy.WithIdentity(context.Background(), tc.identity), tc.header)
		if (err != nil) != tc.refused || got.Owner != tc.owner || got.Session != tc.session {
			t.Errorf("%s: caller %+v, err %v", name, got, err)
		}
	}
}

type sqlStub struct {
	statements []string
	params     [][]any
	affected   int64
}

func (s *sqlStub) SQLQuery(context.Context, string, string, []any, *int64) (*opensearch.SQLQueryResult, error) {
	return &opensearch.SQLQueryResult{}, nil
}

func (s *sqlStub) SQLExec(_ context.Context, database, statement string, params []any) (*opensearch.SQLExecResult, error) {
	if database != "role" {
		return nil, errors.New("wrong database " + database)
	}
	if params != nil {
		s.statements = append(s.statements, statement)
		s.params = append(s.params, params)
	}
	return &opensearch.SQLExecResult{RowsAffected: s.affected}, nil
}

func TestChangesAreCheckedBeforeTheyAreWritten(t *testing.T) {
	ctx := context.Background()
	long := strings.Repeat("가", MaxContent)
	for name, tc := range map[string]struct {
		change func(*Store) error
		writes bool
	}{
		"role":                 {func(s *Store) error { return s.SaveRole(ctx, "chief-of-staff", "비서실장") }, true},
		"role in capitals":     {func(s *Store) error { return s.SaveRole(ctx, "Chief", "비서실장") }, false},
		"role with a slash":    {func(s *Store) error { return s.SaveRole(ctx, "a/b", "비서실장") }, false},
		"role without a title": {func(s *Store) error { return s.SaveRole(ctx, "chief", " ") }, false},
		"longest content":      {func(s *Store) error { return s.AddVersion(ctx, Version{Role: "r", Content: long}, 0) }, true},
		"too long content":     {func(s *Store) error { return s.AddVersion(ctx, Version{Role: "r", Content: long + "가"}, 0) }, false},
		"blank content":        {func(s *Store) error { return s.AddVersion(ctx, Version{Role: "r", Content: "\r\n "}, 0) }, false},
		"work type":            {func(s *Store) error { return s.SaveWorkType(ctx, WorkType{Name: "ops", Role: "r"}) }, true},
		"work type, no name":   {func(s *Store) error { return s.SaveWorkType(ctx, WorkType{Role: "r"}) }, false},
		"permission": {func(s *Store) error {
			return s.SavePermission(ctx, Permission{Role: "r", Tools: []string{"db_query"}, Grades: map[string]int{"ops": GradeApproved}}, 0)
		}, true},
		"permission, no tools": {func(s *Store) error { return s.SavePermission(ctx, Permission{Role: "r"}, 0) }, true},
		"permission, bad tool": {func(s *Store) error {
			return s.SavePermission(ctx, Permission{Role: "r", Tools: []string{"db query"}}, 0)
		}, false},
		"permission, grade 2": {func(s *Store) error {
			return s.SavePermission(ctx, Permission{Role: "r", Grades: map[string]int{"ops": 2}}, 0)
		}, false},
		"permission, bad work type": {func(s *Store) error {
			return s.SavePermission(ctx, Permission{Role: "r", Grades: map[string]int{"Ops!": 0}}, 0)
		}, false},
	} {
		stub := &sqlStub{affected: 1}
		err := tc.change(NewStore(stub))
		var refused tenancy.Invalid
		if tc.writes != (err == nil) || (!tc.writes && !errors.As(err, &refused)) || (len(stub.statements) == 1) != tc.writes {
			t.Errorf("%s: err = %v, statements = %d", name, err, len(stub.statements))
		}
	}
}

func TestContentIsStoredWithPlainLineEnds(t *testing.T) {
	stub := &sqlStub{affected: 1}
	if err := NewStore(stub).AddVersion(context.Background(), Version{Role: "r", Content: "a\r\nb\r\n"}, 0); err != nil {
		t.Fatal(err)
	}
	if got := stub.params[0][2]; got != "a\nb" {
		t.Errorf("content = %q", got)
	}
}

func TestChangesThatMatchNothingAreRefused(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(*Store) error{
		"stale edit":        func(s *Store) error { return s.AddVersion(ctx, Version{Role: "r", Content: "x"}, 3) },
		"stale permission":  func(s *Store) error { return s.SavePermission(ctx, Permission{Role: "r"}, 3) },
		"unknown version":   func(s *Store) error { return s.SetCurrent(ctx, "r", 9) },
		"unknown role":      func(s *Store) error { return s.SaveWorkType(ctx, WorkType{Name: "ops", Role: "ghost"}) },
		"role with history": func(s *Store) error { return s.RemoveRole(ctx, "r") },
	} {
		var refused tenancy.Invalid
		if err := change(NewStore(&sqlStub{})); !errors.As(err, &refused) {
			t.Errorf("%s: err = %v, want a refusal", name, err)
		}
	}
}

func TestPermissionIsStoredSortedAndOnce(t *testing.T) {
	stub := &sqlStub{affected: 1}
	err := NewStore(stub).SavePermission(context.Background(), Permission{
		Role: "r", Tools: []string{"session_list", " db_query", "session_list"}, Grades: map[string]int{"ops": 1},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := stub.params[0][2]; got != `["db_query","session_list"]` {
		t.Errorf("tools = %v", got)
	}
	if got := stub.params[0][3]; got != `{"ops":1}` {
		t.Errorf("grades = %v", got)
	}
}
