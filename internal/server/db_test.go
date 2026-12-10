package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/mcp"
	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
	"github.com/dlddu/homelab-k3s-mcp/internal/server"
)

type sqlCall struct {
	op        string
	database  string
	statement string
	params    []any
	maxRows   *int64
}

type fakeSQL struct {
	mu    sync.Mutex
	calls []sqlCall
	err   error
}

func (f *fakeSQL) SQLQuery(_ context.Context, database, statement string, params []any, maxRows *int64) (*opensearch.SQLQueryResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, sqlCall{"query", database, statement, params, maxRows})
	if f.err != nil {
		return nil, f.err
	}
	return &opensearch.SQLQueryResult{
		Columns:  []string{"id", "title"},
		Rows:     [][]json.RawMessage{{json.RawMessage(`1`), json.RawMessage(`"a"`)}},
		RowCount: 1,
	}, nil
}

func (f *fakeSQL) SQLExec(_ context.Context, database, statement string, params []any) (*opensearch.SQLExecResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, sqlCall{"exec", database, statement, params, nil})
	if f.err != nil {
		return nil, f.err
	}
	return &opensearch.SQLExecResult{RowsAffected: 3, LastInsertRowID: 9}, nil
}

func TestToolsListAdvertisesDBTools(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	tools := toolsList(t, app)

	q := findTool(t, tools, "db_query")
	if at(t, q, "annotations", "readOnlyHint") != true || at(t, q, "annotations", "idempotentHint") != true {
		t.Fatalf("db_query annotations = %v", q["annotations"])
	}
	e := findTool(t, tools, "db_exec")
	if at(t, e, "annotations", "readOnlyHint") != false || at(t, e, "annotations", "destructiveHint") != true ||
		at(t, e, "annotations", "idempotentHint") != false {
		t.Fatalf("db_exec annotations = %v", e["annotations"])
	}
	for _, tool := range []map[string]any{q, e} {
		required, _ := at(t, tool, "inputSchema", "required").([]any)
		if !reflect.DeepEqual(required, []any{"database", "sql"}) {
			t.Fatalf("%s required = %v", tool["name"], required)
		}
	}
	if _, ok := at(t, q, "inputSchema", "properties").(map[string]any)["max_rows"]; !ok {
		t.Fatal("db_query lacks max_rows")
	}
	if _, ok := at(t, e, "inputSchema", "properties").(map[string]any)["max_rows"]; ok {
		t.Fatal("db_exec must not offer max_rows")
	}
}

func TestDBQueryPassesArgumentsAndReturnsRows(t *testing.T) {
	fake := &fakeSQL{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform(), mcp.WithSQL(fake))

	body := callTool(t, app, 401, "db_query", map[string]any{
		"database": "notes", "sql": "SELECT id, title FROM note WHERE id = ?", "params": []any{1}, "max_rows": 5,
	})
	if at(t, body, "result", "isError") != false ||
		at(t, body, "result", "structuredContent", "database") != "notes" ||
		at(t, body, "result", "structuredContent", "row_count") != float64(1) ||
		at(t, body, "result", "structuredContent", "truncated") != false {
		t.Fatalf("result = %v", at(t, body, "result"))
	}
	rows, _ := at(t, body, "result", "structuredContent", "rows").([]any)
	if !reflect.DeepEqual(rows, []any{[]any{float64(1), "a"}}) {
		t.Fatalf("rows = %v", rows)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("calls = %+v", fake.calls)
	}
	c := fake.calls[0]
	// Numbers stay json.Number, which marshals back to the caller's text.
	if p, _ := json.Marshal(c.params); c.op != "query" || c.database != "notes" || string(p) != "[1]" || c.maxRows == nil || *c.maxRows != 5 {
		t.Fatalf("call = %+v", c)
	}
}

// Omitted params means "batch" to db_exec; an empty array means one
// statement. The handler must not collapse the two.
func TestDBExecKeepsOmittedParamsApartFromEmpty(t *testing.T) {
	fake := &fakeSQL{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform(), mcp.WithSQL(fake))

	body := callTool(t, app, 402, "db_exec", map[string]any{"database": "notes", "sql": "CREATE TABLE a (x); CREATE TABLE b (y)"})
	if at(t, body, "result", "isError") != false ||
		at(t, body, "result", "structuredContent", "rows_affected") != float64(3) ||
		at(t, body, "result", "structuredContent", "last_insert_rowid") != float64(9) {
		t.Fatalf("result = %v", at(t, body, "result"))
	}
	callTool(t, app, 403, "db_exec", map[string]any{"database": "notes", "sql": "DELETE FROM a", "params": []any{}})

	if len(fake.calls) != 2 || fake.calls[0].params != nil || fake.calls[1].params == nil || len(fake.calls[1].params) != 0 {
		t.Fatalf("calls = %+v", fake.calls)
	}
}

func TestDBToolsRejectBadArgumentsBeforeTheBackend(t *testing.T) {
	fake := &fakeSQL{}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform(), mcp.WithSQL(fake))

	cases := []struct {
		tool string
		args map[string]any
		want string
	}{
		{"db_query", map[string]any{"sql": "SELECT 1"}, "database is required"},
		{"db_query", map[string]any{"database": "d"}, "sql is required"},
		{"db_query", map[string]any{"database": "d", "sql": "  "}, "sql is required"},
		{"db_query", map[string]any{"database": "d", "sql": "SELECT 1", "params": "x"}, "params must be an array"},
		{"db_query", map[string]any{"database": "d", "sql": "SELECT 1", "max_rows": "5"}, "max_rows must be an integer"},
		{"db_exec", map[string]any{"database": "d", "sql": "SELECT 1", "max_rows": 5}, "max_rows applies to db_query only"},
	}
	for i, c := range cases {
		body := callTool(t, app, 410+i, c.tool, c.args)
		msg, _ := at(t, body, "error", "message").(string)
		if !strings.Contains(msg, c.want) {
			t.Errorf("%s %v: error = %v, want %q", c.tool, c.args, body["error"], c.want)
		}
	}
	if len(fake.calls) != 0 {
		t.Fatalf("backend called: %+v", fake.calls)
	}
}

func TestDBBackendErrorIsAToolError(t *testing.T) {
	fake := &fakeSQL{err: errors.New("opensearch error: _exec notes: status 409: constraint_violation_exception: UNIQUE constraint failed: note.title")}
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform(), mcp.WithSQL(fake))

	body := callTool(t, app, 420, "db_exec", map[string]any{"database": "notes", "sql": "INSERT INTO note VALUES (?)", "params": []any{"a"}})
	if at(t, body, "result", "isError") != true {
		t.Fatalf("result = %v", at(t, body, "result"))
	}
	text, _ := at(t, body, "result", "content").([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "UNIQUE constraint failed") {
		t.Fatalf("text = %q", text)
	}
}

func TestDBToolsUnavailableWithoutBackend(t *testing.T) {
	app := server.App(nil, unavailableK8s(), unavailableGitHub(), unavailableAWS(), unavailableGrafana(), unavailableOpenSearch(), unavailableSessionPlatform())
	for i, tool := range []string{"db_query", "db_exec"} {
		body := callTool(t, app, 430+i, tool, map[string]any{"database": "d", "sql": "SELECT 1"})
		if at(t, body, "result", "isError") != true {
			t.Fatalf("%s result = %v", tool, at(t, body, "result"))
		}
		text, _ := at(t, body, "result", "content").([]any)[0].(map[string]any)["text"].(string)
		if !strings.Contains(text, "unavailable") {
			t.Fatalf("%s text = %q", tool, text)
		}
	}
}
