package pocketaide

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

const taskPinDiagnosticsPath = "/api/external/task-pin-diagnostics"

// TaskPinEvent is one step in the life of a phone's task pins (dlddu/pocket-aide,
// the task-pin-diagnostics caller route). Task and session ids are digests the
// phone computed. Decoding into a fixed struct drops any field PocketAide grows
// later instead of relaying it unread.
//
// A missing list means the step said nothing about it, an empty one means
// "none"; omitzero keeps the two apart on the way out.
type TaskPinEvent struct {
	Install string `json:"install"`
	Seq     int64  `json:"seq"`
	At      int64  `json:"at"`
	Process string `json:"process"`
	VM      string `json:"vm"`
	Kind    string `json:"kind"`

	Source          string `json:"source,omitempty"`
	Action          string `json:"action,omitempty"`
	Target          string `json:"target,omitempty"`
	Session         string `json:"session,omitempty"`
	PreviousSession string `json:"previous_session,omitempty"`

	Before  []string `json:"before,omitzero"`
	After   []string `json:"after,omitzero"`
	Stored  []string `json:"stored,omitzero"`
	Shown   []string `json:"shown,omitzero"`
	Hidden  []string `json:"hidden,omitzero"`
	Absent  []string `json:"absent,omitzero"`
	Carried []string `json:"carried,omitzero"`
	Evicted []string `json:"evicted,omitzero"`

	Ok        *bool  `json:"ok,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// TaskPinFinding is something PocketAide read out of the history. The judgement
// is PocketAide's; this server passes it on.
type TaskPinFinding struct {
	Level           string   `json:"level"`
	Kind            string   `json:"kind"`
	At              int64    `json:"at"`
	LastAt          int64    `json:"last_at"`
	Count           int      `json:"count"`
	Install         string   `json:"install"`
	Seq             int64    `json:"seq"`
	Session         string   `json:"session,omitempty"`
	PreviousSession string   `json:"previous_session,omitempty"`
	Tasks           []string `json:"tasks"`
	Carried         []string `json:"carried,omitempty"`
	VM              string   `json:"vm"`
	OtherVM         string   `json:"other_vm,omitempty"`
	Source          string   `json:"source,omitempty"`
	Reason          string   `json:"reason,omitempty"`
	ResolvedAt      int64    `json:"resolved_at,omitempty"`
}

// TaskPinDiagnostics is one page of the owner's pin history and what the whole
// of it shows. NextBefore is nil on the oldest page.
type TaskPinDiagnostics struct {
	Events           []TaskPinEvent   `json:"events"`
	Count            int              `json:"count"`
	Total            int              `json:"total"`
	NextBefore       *int64           `json:"next_before"`
	Findings         []TaskPinFinding `json:"findings"`
	FindingCounts    map[string]int   `json:"finding_counts"`
	Capacity         int              `json:"capacity"`
	RetentionSeconds int              `json:"retention_seconds"`
}

// TaskPinDiagnosticsPage picks a page. Zero leaves the choice to PocketAide.
type TaskPinDiagnosticsPage struct {
	Limit  int64
	Before int64
}

// TaskPinDiagnostics reads the task pin history of the person who registered
// this server as a caller. It changes nothing, and a page is all there is to
// choose: the subject is that registration.
func (c *Client) TaskPinDiagnostics(ctx context.Context, page TaskPinDiagnosticsPage) (*TaskPinDiagnostics, error) {
	query := url.Values{}
	if page.Limit > 0 {
		query.Set("limit", strconv.FormatInt(page.Limit, 10))
	}
	if page.Before > 0 {
		query.Set("before", strconv.FormatInt(page.Before, 10))
	}
	target := c.baseURL + taskPinDiagnosticsPath
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, apiError(err.Error())
	}
	token, err := readToken(c.tokenFile)
	if err != nil {
		return nil, apiError(err.Error())
	}
	req.Header.Set("authorization", "Bearer "+token)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, apiError("request failed: " + err.Error())
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, apiError("PocketAide did not accept this server's service account (401) — is it registered as a caller in PocketAide?")
	case http.StatusNotFound:
		return nil, apiError("PocketAide has no task pin diagnostics endpoint (404) — deploy a PocketAide that has it (dlddu/pocket-aide, the task-pin-diagnostics caller route)")
	default:
		return nil, apiError(fmt.Sprintf("PocketAide returned %d", resp.StatusCode))
	}

	var out TaskPinDiagnostics
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, apiError("unreadable response: " + err.Error())
	}
	if out.Events == nil || out.Findings == nil {
		// An answer without them is not a history with nothing in it.
		return nil, apiError("unreadable response: no events or findings in it")
	}
	return &out, nil
}

// TaskPinDiagnostics always fails with the configured reason.
func (u *Unavailable) TaskPinDiagnostics(context.Context, TaskPinDiagnosticsPage) (*TaskPinDiagnostics, error) {
	return nil, unavailable(u.reason)
}
