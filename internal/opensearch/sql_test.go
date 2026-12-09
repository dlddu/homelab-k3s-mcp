package opensearch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func decodeBody(t *testing.T, req *http.Request) map[string]any {
	t.Helper()
	raw, _ := io.ReadAll(req.Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("request body %q: %v", raw, err)
	}
	return body
}

func TestSQLQueryPostsStatementAndDecodesRows(t *testing.T) {
	fake := &fakeDoer{status: http.StatusOK, body: `{"took":0,"columns":["id","title"],"rows":[[1,"a"],[2,null]],"row_count":2,"truncated":false}`}
	c := testClient(fake)

	got, err := c.SQLQuery(context.Background(), "notes", "SELECT id, title FROM note WHERE id > ?", []any{0}, int64Ptr(5))
	if err != nil {
		t.Fatalf("SQLQuery: %v", err)
	}
	if fake.got.Method != http.MethodPost || fake.got.URL.Path != "/_db/notes/_query" {
		t.Fatalf("request = %s %s", fake.got.Method, fake.got.URL.Path)
	}
	body := decodeBody(t, fake.got)
	if body["sql"] != "SELECT id, title FROM note WHERE id > ?" || body["max_rows"] != float64(5) {
		t.Fatalf("body = %v", body)
	}
	if p, ok := body["params"].([]any); !ok || len(p) != 1 || p[0] != float64(0) {
		t.Fatalf("params = %v", body["params"])
	}
	if strings.Join(got.Columns, ",") != "id,title" || got.RowCount != 2 || got.Truncated {
		t.Fatalf("result = %+v", got)
	}
	if string(got.Rows[1][1]) != "null" {
		t.Fatalf("rows = %s", got.Rows)
	}
}

func TestSQLQueryOmitsAbsentParamsAndMaxRows(t *testing.T) {
	fake := &fakeDoer{status: http.StatusOK, body: `{"columns":[],"rows":[],"row_count":0,"truncated":false}`}
	if _, err := testClient(fake).SQLQuery(context.Background(), "notes", "SELECT 1 WHERE 0", nil, nil); err != nil {
		t.Fatalf("SQLQuery: %v", err)
	}
	body := decodeBody(t, fake.got)
	if _, ok := body["params"]; ok {
		t.Fatalf("params sent: %v", body)
	}
	if _, ok := body["max_rows"]; ok {
		t.Fatalf("max_rows sent: %v", body)
	}
}

func TestSQLQueryRejectsMaxRowsOutOfRangeWithoutCalling(t *testing.T) {
	for _, n := range []int64{0, MaxSQLMaxRows + 1} {
		fake := &fakeDoer{status: http.StatusOK}
		_, err := testClient(fake).SQLQuery(context.Background(), "notes", "SELECT 1", nil, int64Ptr(n))
		if err == nil || !strings.Contains(err.Error(), "max_rows") {
			t.Fatalf("max_rows %d: err = %v", n, err)
		}
		if fake.got != nil {
			t.Fatalf("max_rows %d reached the backend", n)
		}
	}
}

// An empty params array still means "one statement" to docstore, so it must
// not be dropped the way nil is.
func TestSQLExecDistinguishesEmptyParamsFromBatch(t *testing.T) {
	fake := &fakeDoer{status: http.StatusOK, body: `{"rows_affected":2,"last_insert_rowid":7}`}
	c := testClient(fake)

	got, err := c.SQLExec(context.Background(), "notes", "CREATE TABLE a (x); CREATE TABLE b (y)", nil)
	if err != nil {
		t.Fatalf("SQLExec: %v", err)
	}
	if fake.got.URL.Path != "/_db/notes/_exec" {
		t.Fatalf("path = %s", fake.got.URL.Path)
	}
	if _, ok := decodeBody(t, fake.got)["params"]; ok {
		t.Fatal("a batch must be sent without params")
	}
	if got.RowsAffected != 2 || got.LastInsertRowID != 7 {
		t.Fatalf("result = %+v", got)
	}

	if _, err := c.SQLExec(context.Background(), "notes", "DELETE FROM a", []any{}); err != nil {
		t.Fatalf("SQLExec: %v", err)
	}
	if p, ok := decodeBody(t, fake.got)["params"].([]any); !ok || len(p) != 0 {
		t.Fatal("empty params must be sent as []")
	}
}

func TestSQLErrorsKeepBackendTypeAndReason(t *testing.T) {
	reason := `near "SELEC": syntax error in SELEC 1 at offset 0`
	fake := &fakeDoer{status: http.StatusBadRequest, body: `{"error":{"type":"sql_exception","reason":"` + strings.ReplaceAll(reason, `"`, `\"`) + `"},"status":400}`}
	_, err := testClient(fake).SQLQuery(context.Background(), "notes", "SELEC 1", nil, nil)
	if err == nil {
		t.Fatal("want error")
	}
	for _, want := range []string{"status 400", "sql_exception", reason} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q lacks %q", err, want)
		}
	}
	var e *Error
	if !errors.As(err, &e) || e.Unavailable() {
		t.Fatalf("want a request error, got %v", err)
	}
}

func TestSQLMissingDatabaseIsAnError(t *testing.T) {
	fake := &fakeDoer{status: http.StatusNotFound, body: `{"error":{"type":"database_not_found_exception","reason":"no such database [nope]"},"status":404}`}
	_, err := testClient(fake).SQLQuery(context.Background(), "nope", "SELECT 1", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "database_not_found_exception") {
		t.Fatalf("err = %v", err)
	}
}

func TestSQLDatabaseNameIsPathEscaped(t *testing.T) {
	fake := &fakeDoer{status: http.StatusOK, body: `{"rows_affected":0,"last_insert_rowid":0}`}
	if _, err := testClient(fake).SQLExec(context.Background(), "a/b", "SELECT 1", nil); err != nil {
		t.Fatalf("SQLExec: %v", err)
	}
	if fake.got.URL.EscapedPath() != "/_db/a%2Fb/_exec" {
		t.Fatalf("path = %s", fake.got.URL.EscapedPath())
	}
}

func TestUnavailableFailsSQLCalls(t *testing.T) {
	u := NewUnavailable("")
	_, qerr := u.SQLQuery(context.Background(), "d", "SELECT 1", nil, nil)
	_, eerr := u.SQLExec(context.Background(), "d", "SELECT 1", nil)
	for _, err := range []error{qerr, eerr} {
		var e *Error
		if !errors.As(err, &e) || !e.Unavailable() {
			t.Fatalf("want unavailable, got %v", err)
		}
	}
}
