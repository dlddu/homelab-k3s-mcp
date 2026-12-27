package pocketaide

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

const chatDiagnosticsPath = "/api/external/chat-diagnostics"

// ChatDiagnosticEvent is one thing PocketAide's chat screen noticed about a
// gesture (dlddu/pocket-aide, the chat-diagnostics caller route).
//
// Every field is either a word from PocketAide's own closed vocabulary or a
// bucket, and Target is a digest that screen computed on the phone. There is
// no message text, no address, no clipboard and no credential in here — not
// because this server strips them, but because PocketAide refuses to store
// anything else. Decoding into a fixed struct keeps it that way from this end
// too: a field PocketAide grew later is dropped here rather than relayed
// unread.
type ChatDiagnosticEvent struct {
	At      int64  `json:"at"`
	Kind    string `json:"kind"`
	Surface string `json:"surface"`

	BubbleHeight string `json:"bubble_height,omitempty"`
	Travel       string `json:"travel,omitempty"`
	Duration     string `json:"duration,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Zone         string `json:"zone,omitempty"`

	Streaming *bool `json:"streaming,omitempty"`
	Scrolling *bool `json:"scrolling,omitempty"`
	Ok        *bool `json:"ok,omitempty"`

	Target string `json:"target,omitempty"`
}

// ChatDiagnostics is what PocketAide holds about the owner's recent chat
// gestures. Count is PocketAide's own count of what it returned, and
// RetentionSeconds is how long it keeps them — both come from PocketAide so
// this server neither decides nor caches them.
//
// Dropped and Capacity are PocketAide's report of its own buffer: how many
// events its per-user cap pushed out before anybody read them, and what that
// cap is. Without them a window that overflowed reads as a complete one, and a
// reader draws the chain from events whose beginning is missing.
type ChatDiagnostics struct {
	Events           []ChatDiagnosticEvent `json:"events"`
	Count            int                   `json:"count"`
	Dropped          int                   `json:"dropped"`
	Capacity         int                   `json:"capacity"`
	RetentionSeconds int                   `json:"retention_seconds"`
}

// ChatDiagnostics reads the recent chat-gesture events of the person who
// registered this server as a caller. It reads; nothing is created, sent or
// changed, and the owner is not interrupted.
//
// The subject is that registration, so there is nothing to pass — another
// person's events are not addressable from here, and neither is any other
// log: this is one fixed route that returns one owner's buffer.
func (c *Client) ChatDiagnostics(ctx context.Context) (*ChatDiagnostics, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+chatDiagnosticsPath, nil)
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

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, apiError("PocketAide did not accept this server's service account (401) — is it registered as a caller in PocketAide?")
	case resp.StatusCode == http.StatusNotFound:
		return nil, apiError("PocketAide has no chat diagnostics endpoint (404) — deploy a PocketAide that has it (dlddu/pocket-aide, the chat-diagnostics caller route)")
	default:
		return nil, apiError(fmt.Sprintf("PocketAide returned %d", resp.StatusCode))
	}

	var out ChatDiagnostics
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, apiError("unreadable response: " + err.Error())
	}
	if out.Events == nil {
		out.Events = []ChatDiagnosticEvent{}
	}
	return &out, nil
}

// ChatDiagnostics always fails with the configured reason.
func (u *Unavailable) ChatDiagnostics(context.Context) (*ChatDiagnostics, error) {
	return nil, unavailable(u.reason)
}
