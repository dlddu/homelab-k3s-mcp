package pocketaide

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const debugSessionsPath = "/api/external/debug-sessions"

func invalidDebugSession(msg string) *Error { return &Error{kind: kindInvalidDebugSession, msg: msg} }

// The ttl range PocketAide itself accepts, mirrored so one outside it is
// refused here rather than spending a request to be told.
//
// Aspect names are deliberately not mirrored: PocketAide owns that list, and a
// deployment of it that grew an aspect must not be unreachable until this
// server is rebuilt. An unknown aspect comes back as PocketAide's own 400.
const (
	DebugSessionMinTTL = 60
	DebugSessionMaxTTL = 7200
)

// DebugObservation is one thing PocketAide saw while debugging mode was on.
//
// Value is a version string, a model name, a number or a bucket and nothing
// else: PocketAide refuses anything outside a short character set, and Item
// must be one of its own known items, so there is no field here that message
// text, an address or a credential could have been written into. Aspect is
// PocketAide's own classification of Item, not something the phone chose.
type DebugObservation struct {
	At     int64  `json:"at"`
	Aspect string `json:"aspect"`
	Item   string `json:"item"`
	Value  string `json:"value"`
}

// DebugSession is a debugging session on the owner's PocketAide app: what was
// asked for, whether the app has picked it up, and what it has written.
//
// Status is pending until the app finds it on its own poll, active once the app
// has turned debugging mode on, and expired past ExpiresAt. PolledAt tells "the
// app has not run since I asked" from "the app is running and has not got to
// collecting yet" — the two look identical in an empty Observations list and
// are different problems.
type DebugSession struct {
	ID        string `json:"id"`
	Requester string `json:"requester"`
	Status    string `json:"status"`

	Aspects   []string `json:"aspects"`
	CreatedAt string   `json:"created_at"`
	ExpiresAt string   `json:"expires_at"`

	PolledAt    *string `json:"polled_at,omitempty"`
	ActivatedAt *string `json:"activated_at,omitempty"`

	Observations []DebugObservation `json:"observations"`

	// Dropped counts what the app offered and PocketAide refused — an unknown
	// item, one outside the asked-for aspects, or a value that does not fit. A
	// non-zero count beside a short list means the app and PocketAide disagree
	// about the vocabulary, which is worth seeing rather than guessing at.
	Dropped int `json:"dropped"`
}

// DebugSessionRequest is what an agent asks for when it opens one.
type DebugSessionRequest struct {
	Requester  string
	Aspects    []string
	TTLSeconds int
}

type debugSessionBody struct {
	Requester  string   `json:"requester"`
	Aspects    []string `json:"aspects,omitempty"`
	TTLSeconds int      `json:"ttl_seconds,omitempty"`
}

// ValidateDebugSessionRequest applies PocketAide's own rules before a request
// is spent, so a mistake is told the same way whether or not PocketAide is
// configured.
func ValidateDebugSessionRequest(in DebugSessionRequest) error {
	if err := ValidateRequester(in.Requester); err != nil {
		return invalidDebugSession(strings.TrimPrefix(err.Error(), "invalid notification: "))
	}
	for _, a := range in.Aspects {
		if strings.TrimSpace(a) == "" {
			return invalidDebugSession("aspects must not contain an empty string")
		}
	}
	if in.TTLSeconds != 0 && (in.TTLSeconds < DebugSessionMinTTL || in.TTLSeconds > DebugSessionMaxTTL) {
		return invalidDebugSession(fmt.Sprintf("ttl_seconds must be between %d and %d", DebugSessionMinTTL, DebugSessionMaxTTL))
	}
	return nil
}

// ValidateDebugSessionID requires an id that could be one PocketAide issued, so
// a caller cannot aim this read at an arbitrary path.
func ValidateDebugSessionID(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return invalidDebugSession("id is required")
	}
	if len(id) > 64 {
		return invalidDebugSession("id is not a debug session id")
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return invalidDebugSession("id is not a debug session id")
		}
	}
	return nil
}

// OpenDebugSession asks the owner's PocketAide app to collect what it can see.
//
// It does not reach the phone and does not interrupt anybody: it leaves a
// session the app finds on its own next poll. So a successful return means the
// session exists, not that debugging mode is on — read it back with
// DebugSession to learn that.
func (c *Client) OpenDebugSession(ctx context.Context, in DebugSessionRequest) (*DebugSession, error) {
	if err := ValidateDebugSessionRequest(in); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(debugSessionBody{
		Requester:  strings.TrimSpace(in.Requester),
		Aspects:    in.Aspects,
		TTLSeconds: in.TTLSeconds,
	})
	if err != nil {
		return nil, apiError(err.Error())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+debugSessionsPath, bytes.NewReader(raw))
	if err != nil {
		return nil, apiError(err.Error())
	}
	req.Header.Set("content-type", "application/json")
	return c.debugSessionCall(req, http.StatusCreated)
}

// DebugSession reads one debugging session back: whether the app has found it,
// and what it has written in.
func (c *Client) DebugSession(ctx context.Context, id string) (*DebugSession, error) {
	if err := ValidateDebugSessionID(id); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+debugSessionsPath+"/"+strings.TrimSpace(id), nil)
	if err != nil {
		return nil, apiError(err.Error())
	}
	return c.debugSessionCall(req, http.StatusOK)
}

// debugSessionCall authenticates, sends, and turns each of PocketAide's
// refusals into its own sentence — none of them may arrive disguised as an
// empty session, which is what an agent would otherwise read them as.
func (c *Client) debugSessionCall(req *http.Request, wantStatus int) (*DebugSession, error) {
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

	switch {
	case resp.StatusCode == wantStatus:
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, apiError("PocketAide did not accept this server's service account (401) — is it registered as a caller in PocketAide?")
	case resp.StatusCode == http.StatusNotFound:
		return nil, apiError("no such debug session, or the PocketAide deployed has no debug session endpoint (404) — check the id, or deploy a PocketAide that has it (dlddu/pocket-aide, the debug-sessions caller route)")
	case resp.StatusCode == http.StatusGone:
		return nil, apiError("that debug session has expired (410) — open a new one")
	case resp.StatusCode == http.StatusBadRequest:
		return nil, apiError("PocketAide rejected the debug session (400): " + serverMessage(resp.Body))
	default:
		return nil, apiError(fmt.Sprintf("PocketAide returned %d", resp.StatusCode))
	}

	var out DebugSession
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, apiError("unreadable response: " + err.Error())
	}
	if out.Aspects == nil {
		out.Aspects = []string{}
	}
	if out.Observations == nil {
		out.Observations = []DebugObservation{}
	}
	return &out, nil
}

// OpenDebugSession always fails with the configured reason.
func (u *Unavailable) OpenDebugSession(context.Context, DebugSessionRequest) (*DebugSession, error) {
	return nil, unavailable(u.reason)
}

// DebugSession always fails with the configured reason.
func (u *Unavailable) DebugSession(context.Context, string) (*DebugSession, error) {
	return nil, unavailable(u.reason)
}
