package opensearch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

const (
	// DefaultSQLMaxRows and MaxSQLMaxRows mirror docstore's own limits, so a
	// bad max_rows is refused here with the same numbers it would be there.
	DefaultSQLMaxRows int64 = 1000
	MaxSQLMaxRows     int64 = 10000
)

// SQLQueryResult is the outcome of SQLQuery.
type SQLQueryResult struct {
	Columns   []string            `json:"columns"`
	Rows      [][]json.RawMessage `json:"rows"`
	RowCount  int64               `json:"row_count"`
	Truncated bool                `json:"truncated"`
}

// SQLExecResult is the outcome of SQLExec.
type SQLExecResult struct {
	RowsAffected    int64 `json:"rows_affected"`
	LastInsertRowID int64 `json:"last_insert_rowid"`
}

// SQLService runs SQL on the backend's named databases (docstore /_db). An
// OpenSearch backend has no such API; there the calls fail with its 4xx.
type SQLService interface {
	// SQLQuery runs one read-only statement. A nil maxRows uses the backend
	// default.
	SQLQuery(ctx context.Context, database, statement string, params []any, maxRows *int64) (*SQLQueryResult, error)
	// SQLExec runs one statement with params, or — when params is nil — the
	// whole text as a batch. The database is created on first use.
	SQLExec(ctx context.Context, database, statement string, params []any) (*SQLExecResult, error)
}

// SQLQuery always fails with the configured reason.
func (u *Unavailable) SQLQuery(context.Context, string, string, []any, *int64) (*SQLQueryResult, error) {
	return nil, unavailable(u.reason)
}

// SQLExec always fails with the configured reason.
func (u *Unavailable) SQLExec(context.Context, string, string, []any) (*SQLExecResult, error) {
	return nil, unavailable(u.reason)
}

// SQLQuery runs POST /_db/{database}/_query.
func (c *Client) SQLQuery(ctx context.Context, database, statement string, params []any, maxRows *int64) (*SQLQueryResult, error) {
	body := map[string]any{"sql": statement}
	if params != nil {
		body["params"] = params
	}
	if maxRows != nil {
		if *maxRows < 1 || *maxRows > MaxSQLMaxRows {
			return nil, requestError("max_rows must be between 1 and %d, got %d", MaxSQLMaxRows, *maxRows)
		}
		body["max_rows"] = *maxRows
	}
	var out SQLQueryResult
	if err := c.sql(ctx, database, "_query", body, &out); err != nil {
		return nil, err
	}
	if out.Columns == nil {
		out.Columns = []string{}
	}
	if out.Rows == nil {
		out.Rows = [][]json.RawMessage{}
	}
	return &out, nil
}

// SQLExec runs POST /_db/{database}/_exec.
func (c *Client) SQLExec(ctx context.Context, database, statement string, params []any) (*SQLExecResult, error) {
	body := map[string]any{"sql": statement}
	if params != nil {
		body["params"] = params
	}
	var out SQLExecResult
	if err := c.sql(ctx, database, "_exec", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) sql(ctx context.Context, database, op string, body map[string]any, out any) *Error {
	encoded, err := json.Marshal(body)
	if err != nil {
		return requestError("encode sql body: %v", err)
	}
	path := "/_db/" + url.PathEscape(database) + "/" + op
	status, data, rerr := c.do(ctx, http.MethodPost, path, encoded)
	if rerr != nil {
		return rerr
	}
	if status != http.StatusOK {
		err := requestError("%s %s: %s", op, database, backendReason(status, data))
		err.backendType = backendType(data)
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return requestError("decode %s response: %v", op, err)
	}
	return nil
}

// backendReason keeps the backend's error type and its full reason (an SQL
// error is only useful whole) and falls back to a body snippet.
func backendReason(status int, data []byte) string {
	if parsed := parseBackendError(data); parsed.Error.Type != "" {
		return fmt.Sprintf("status %d: %s: %s", status, parsed.Error.Type, parsed.Error.Reason)
	}
	return fmt.Sprintf("status %d: %s", status, snippet(data))
}

type backendError struct {
	Error struct {
		Type   string `json:"type"`
		Reason string `json:"reason"`
	} `json:"error"`
}

func parseBackendError(data []byte) backendError {
	var parsed backendError
	if json.Unmarshal(data, &parsed) != nil {
		return backendError{}
	}
	return parsed
}

func backendType(data []byte) string { return parseBackendError(data).Error.Type }
