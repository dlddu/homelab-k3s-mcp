// Package sessionplatform talks to the session-platform control plane's
// in-cluster REST API: it creates and deletes sessions, reads the session
// inventory, reads the accumulated workload output of a single session, and
// injects input into one. The control
// plane is only reachable from inside the cluster, so this package is what opens
// it to MCP clients without an ingress or a port-forward.
package sessionplatform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/version"
)

const (
	// sessionsPath is the control plane's list endpoint, including the API
	// version prefix the OpenAPI document declares as its single server
	// (`servers: [{url: /api/v1}]`).
	sessionsPath = "/api/v1/sessions"

	httpClientTimeout = 10 * time.Second
	createTimeout     = 5 * time.Minute
	// A claude-code archive first waits up to 5 minutes for the running turn
	// to finish, then builds and uploads the archive.
	archiveTimeout = 10 * time.Minute
	// A restore waits for a fresh pod (an image pull or a node scale-up),
	// then downloads and applies the archive. The control plane runs it on to
	// its own 15-minute backstop even after this client gives up.
	restoreTimeout = 10 * time.Minute
	// A GitHub credentials install asks the session pod's K3s MCP sidecar for
	// one token and writes a few files. It stays under the public edge's 30s
	// idle timeout, which session_github_credentials_install answers within.
	githubCredentialsTimeout = 25 * time.Second
)

func sessionPath(id string) string { return sessionsPath + "/" + url.PathEscape(id) }

func readPath(id string) string { return sessionsPath + "/" + url.PathEscape(id) + "/read" }

func writePath(id string) string { return sessionsPath + "/" + url.PathEscape(id) + "/write" }

func recoverPath(id string) string { return sessionsPath + "/" + url.PathEscape(id) + "/recover" }

func snapshotPath(id string) string { return sessionsPath + "/" + url.PathEscape(id) + "/snapshot" }

func switchPath(id string) string { return sessionsPath + "/" + url.PathEscape(id) + "/switch" }

func githubCredentialsPath(id string) string {
	return sessionsPath + "/" + url.PathEscape(id) + "/github-credentials"
}

type errKind int

const (
	kindUnavailable errKind = iota
	kindAPI
	kindNotFound
	// kindInvalidArgument is a cursor this package refuses before it reaches
	// the wire. Rejecting locally is what makes "the session is left
	// untouched" structural rather than a promise: no request is issued at all.
	kindInvalidArgument
	// kindBusy is the control plane's 429: the workload's prompt queue is full. It
	// is the one refusal in this package worth retrying unchanged.
	kindBusy
	// kindTooLarge is the control plane's 413: the payload exceeds the
	// per-write limit (1 MiB for claude-code prompts). The limit is
	// workload-type specific and this client would have to look the session up
	// to know the type, so it is enforced there rather than here.
	kindTooLarge
	// kindQuotaExhausted is the control plane's 507: the session's bounded
	// output history is full, so further writes are refused for good while
	// the output already accumulated stays readable.
	kindQuotaExhausted
	kindConflict
	// kindAlreadyExists is a recover's 409: the id is still a live session, so
	// there is nothing to bring back.
	kindAlreadyExists
)

// Error is the error type returned by Service.
type Error struct {
	kind errKind
	msg  string
}

func (e *Error) Error() string {
	switch e.kind {
	case kindUnavailable:
		return "session platform unavailable: " + e.msg
	case kindNotFound:
		return "session platform not found: " + e.msg
	case kindInvalidArgument:
		return "session platform invalid argument: " + e.msg
	case kindBusy:
		return "session platform busy, retry after a queued prompt finishes: " + e.msg
	case kindTooLarge:
		return "session platform payload too large, retrying will not help: " + e.msg
	case kindQuotaExhausted:
		return "session platform output quota exhausted, retrying will not help (existing output is still readable): " + e.msg
	case kindConflict:
		return "session platform conflict, retry after the in-progress lifecycle operation finishes: " + e.msg
	case kindAlreadyExists:
		return "session platform session still exists, nothing to recover: " + e.msg
	default:
		return "session platform api error: " + e.msg
	}
}

func unavailable(msg string) *Error     { return &Error{kind: kindUnavailable, msg: msg} }
func apiError(msg string) *Error        { return &Error{kind: kindAPI, msg: msg} }
func notFound(msg string) *Error        { return &Error{kind: kindNotFound, msg: msg} }
func invalidArgument(msg string) *Error { return &Error{kind: kindInvalidArgument, msg: msg} }
func busy(msg string) *Error            { return &Error{kind: kindBusy, msg: msg} }
func tooLarge(msg string) *Error        { return &Error{kind: kindTooLarge, msg: msg} }
func quotaExhausted(msg string) *Error  { return &Error{kind: kindQuotaExhausted, msg: msg} }
func conflict(msg string) *Error        { return &Error{kind: kindConflict, msg: msg} }
func alreadyExists(msg string) *Error   { return &Error{kind: kindAlreadyExists, msg: msg} }

// Unavailable reports whether this is the "not configured" kind.
func (e *Error) Unavailable() bool { return e.kind == kindUnavailable }

// Session is one session as the control plane reports it. The fields mirror the
// control plane's `Session` schema; only those the session_list PRD exposes are
// carried, so a field the control plane adds later stays invisible until a PRD
// asks for it. `pod` is absent exactly while a session is snapshotted and its
// pods are reclaimed, hence omitempty.
type Session struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	WorkloadType string `json:"workloadType"`
	State        string `json:"state"`
	Pod          string `json:"pod,omitempty"`
	// Plugins is present only on a session created with its own selection.
	Plugins []string `json:"plugins,omitempty"`
	// MemoryMultiplier is the session's memory tier (session-platform
	// `control-plane/api/openapi.yaml` `memoryMultiplier`), absent at tier 1.
	MemoryMultiplier int    `json:"memoryMultiplier,omitempty"`
	CreatedAt        string `json:"createdAt"`
	LastAccess       string `json:"lastAccess"`
}

// ReadRequest carries the absolute cursor and, for a targeted turn read, the
// opaque ticket returned by the worker's write or the key that write carried.
type ReadRequest struct {
	Offset  int64  `json:"offset"`
	Ticket  string `json:"ticket,omitempty"`
	TurnKey string `json:"turnKey,omitempty"`
}

type TicketTurn struct {
	TurnKey     string `json:"turn_key,omitempty"`
	Ticket      string `json:"ticket,omitempty"`
	Epoch       string `json:"epoch,omitempty"`
	Seq         int    `json:"seq,omitempty"`
	State       string `json:"state,omitempty"`
	Status      string `json:"status,omitempty"`
	EndedAt     string `json:"ended_at,omitempty"`
	FinalAnswer string `json:"final_answer,omitempty"`
}

// ReadResult is one read of a session's accumulated output. Path names the
// state branch the control plane took to serve the read ("active",
// "idle->active->read" or "snapshot->restore->read"), and Session is the
// session as it stands *after* the read.
type ReadResult struct {
	Turn       *TicketTurn  `json:"turn,omitempty"`
	Turns      []TicketTurn `json:"turns,omitempty"`
	Session    Session      `json:"session"`
	Path       string       `json:"path"`
	Payload    string       `json:"payload"`
	NextOffset int64        `json:"nextOffset"`
}

// WriteResult is one accepted write. Unlike ReadResult it carries no output:
// the control plane returns as soon as the payload is accepted — a shell write
// has only been pushed to the PTY, a claude-code write has only been queued —
// so anything the workload produces in response is recovered later through
// ReadSession. That absence is the contract, not an omission. Path names the
// state branch that served the write ("active", "idle->active->write" or
// "snapshot->restore->write") and Session is the session as it stands
// afterwards.
type WriteResult struct {
	Ticket      string  `json:"ticket,omitempty"`
	AcceptedSeq *int    `json:"accepted_seq,omitempty"`
	TurnKey     string  `json:"turn_key,omitempty"`
	Replayed    bool    `json:"replayed,omitempty"`
	Session     Session `json:"session"`
	Path        string  `json:"path"`
}

// WriteOptions are a write's optional choices beside its payload.
type WriteOptions struct {
	// ToolApprovals asks for every tool call of the one claude-code turn the
	// write queues that the platform policy allows to wait for the session
	// owner's decision (session-platform AC-E2, 「턴 중 도구 승인」). false
	// sends nothing and the turn's calls are decided by the policy alone. The
	// control plane judges the session's type and refuses the ask on any other
	// workload without writing anything.
	ToolApprovals bool
	// TurnKey names the turn so that a resend finds it (session-platform AC-C3).
	TurnKey string
}

type CreateRequest struct {
	Name         string `json:"name"`
	WorkloadType string `json:"workloadType,omitempty"`
	Model        string `json:"model,omitempty"`
	// Plugins replaces the workload type's default marketplace plugins
	// (session-platform AC-L1). nil leaves the default; an empty list would be
	// dropped by omitempty and silently mean the same, so callers refuse it.
	Plugins []string `json:"plugins,omitempty"`
	// MemoryMultiplier picks the workload container's memory tier
	// (session-platform `control-plane/api/openapi.yaml`
	// `memoryMultiplier`: 1, 2, 4, 8, 16 or 32). 0 is dropped by omitempty and
	// the control plane uses its default tier.
	MemoryMultiplier int `json:"memoryMultiplier,omitempty"`
}

// Service talks to the control plane on behalf of the session tools.
//
// ListSessions is a passive read: it never promotes an idle session, restores a
// snapshot, or refreshes lastAccess. ReadSession and WriteSession are not — the
// control plane activates the target before serving either, which is why their
// results carry the branch they took.
type Service interface {
	CreateSession(ctx context.Context, req CreateRequest) (*Session, error)
	DeleteSession(ctx context.Context, id string) error
	RecoverSession(ctx context.Context, id string, opts RestoreOptions) (*Session, error)
	ArchiveSession(ctx context.Context, id string) (*Session, error)
	RestoreSession(ctx context.Context, id string, opts RestoreOptions) (*Session, error)
	GetSession(ctx context.Context, id string) (*Session, error)
	ListSessions(ctx context.Context) ([]Session, error)
	ReadSession(ctx context.Context, id string, read ReadRequest) (*ReadResult, error)
	WriteSession(ctx context.Context, id, payload string, opts WriteOptions) (*WriteResult, error)
	// ToolApprovals is a passive read like ListSessions; DecideToolApproval is
	// an access like WriteSession (tool_approvals.go).
	ToolApprovals(ctx context.Context, id string) (*ToolApprovalPage, error)
	DecideToolApproval(ctx context.Context, id, approvalID string, decision ToolApprovalDecision) error
	// InstallGitHubCredentials has a claude-code or codex-task session's own
	// pod issue a GitHub token and install it for its git and gh
	// (session-platform AC-E10).
	InstallGitHubCredentials(ctx context.Context, id string, req GitHubCredentialsRequest) (*GitHubCredentialsResult, error)
}

// GitHubCredentialsRequest is what the session's pod asks its K3s MCP
// sidecar's github_app_installation_token for, passed on as given.
type GitHubCredentialsRequest struct {
	Repositories []string          `json:"repositories,omitempty"`
	Permissions  map[string]string `json:"permissions,omitempty"`
}

// GitHubCredentialsResult is what the control plane reports for an install:
// the issued token's metadata and the files written, never the token.
type GitHubCredentialsResult struct {
	Session             Session  `json:"session"`
	Path                string   `json:"path"`
	ExpiresAt           string   `json:"expiresAt"`
	RepositorySelection string   `json:"repositorySelection"`
	Permissions         string   `json:"permissions"`
	Files               []string `json:"files"`
}

// Unavailable is a Service that fails every call with the same reason.
type Unavailable struct {
	reason string
}

// NewUnavailable builds an Unavailable service with the given reason.
func NewUnavailable(reason string) *Unavailable {
	if reason == "" {
		reason = "session platform endpoint is not configured"
	}
	return &Unavailable{reason: reason}
}

// CreateSession always fails with the configured reason.
func (u *Unavailable) CreateSession(context.Context, CreateRequest) (*Session, error) {
	return nil, unavailable(u.reason)
}

// DeleteSession always fails with the configured reason.
func (u *Unavailable) DeleteSession(context.Context, string) error {
	return unavailable(u.reason)
}

// RecoverSession always fails with the configured reason.
func (u *Unavailable) RecoverSession(context.Context, string, RestoreOptions) (*Session, error) {
	return nil, unavailable(u.reason)
}

// ArchiveSession always fails with the configured reason.
func (u *Unavailable) ArchiveSession(context.Context, string) (*Session, error) {
	return nil, unavailable(u.reason)
}

// RestoreSession always fails with the configured reason.
func (u *Unavailable) RestoreSession(context.Context, string, RestoreOptions) (*Session, error) {
	return nil, unavailable(u.reason)
}

// GetSession always fails with the configured reason.
func (u *Unavailable) GetSession(context.Context, string) (*Session, error) {
	return nil, unavailable(u.reason)
}

// InstallGitHubCredentials always fails with the configured reason.
func (u *Unavailable) InstallGitHubCredentials(context.Context, string, GitHubCredentialsRequest) (*GitHubCredentialsResult, error) {
	return nil, unavailable(u.reason)
}

// ListSessions always fails with the configured reason.
func (u *Unavailable) ListSessions(context.Context) ([]Session, error) {
	return nil, unavailable(u.reason)
}

// ReadSession always fails with the configured reason.
func (u *Unavailable) ReadSession(context.Context, string, ReadRequest) (*ReadResult, error) {
	return nil, unavailable(u.reason)
}

// WriteSession always fails with the configured reason.
func (u *Unavailable) ToolApprovals(context.Context, string) (*ToolApprovalPage, error) {
	return nil, unavailable(u.reason)
}

func (u *Unavailable) DecideToolApproval(context.Context, string, string, ToolApprovalDecision) error {
	return unavailable(u.reason)
}

func (u *Unavailable) WriteSession(context.Context, string, string, WriteOptions) (*WriteResult, error) {
	return nil, unavailable(u.reason)
}

// Client is the live control plane implementation of Service.
type Client struct {
	endpoint  string
	userAgent string
	tokenFile string
	http      *http.Client
	create    *http.Client
	archive   *http.Client
	restore   *http.Client
	github    *http.Client
}

// FromEnv builds a Client from SESSION_PLATFORM_ENDPOINT, the control plane's
// base URL (in production the cluster-internal
// http://control-plane.session-platform.svc.cluster.local), and
// SESSION_PLATFORM_TOKEN_FILE, the projected token that makes the control plane
// answer as this server's tenant rather than as the operator.
func FromEnv() (*Client, error) {
	endpoint := strings.TrimSpace(os.Getenv("SESSION_PLATFORM_ENDPOINT"))
	if endpoint == "" {
		return nil, nil
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		return nil, fmt.Errorf("SESSION_PLATFORM_ENDPOINT must be an absolute http(s) URL, got %q", endpoint)
	}

	tokenFile := strings.TrimSpace(os.Getenv("SESSION_PLATFORM_TOKEN_FILE"))
	if tokenFile != "" {
		if _, err := readToken(tokenFile); err != nil {
			return nil, err
		}
	}

	return &Client{
		endpoint:  strings.TrimRight(endpoint, "/"),
		userAgent: version.Name + "/" + version.Version,
		tokenFile: tokenFile,
		http:      &http.Client{Timeout: httpClientTimeout},
		create:    &http.Client{Timeout: createTimeout},
		archive:   &http.Client{Timeout: archiveTimeout},
		restore:   &http.Client{Timeout: restoreTimeout},
		github:    &http.Client{Timeout: githubCredentialsTimeout},
	}, nil
}

func (c *Client) CreateSession(ctx context.Context, req CreateRequest) (*Session, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, invalidArgument("name must contain a non-whitespace character")
	}
	if err := c.checkWorkloadType(ctx, req.WorkloadType); err != nil {
		return nil, err
	}

	endpoint := c.endpoint + sessionsPath
	body, err := json.Marshal(req)
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.send(c.create, httpReq)
	if err != nil {
		return nil, sendError("post", endpoint, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	message := controlPlaneMessage(respBody, resp.Status)
	switch {
	case resp.StatusCode == http.StatusBadRequest:
		return nil, invalidArgument(message)
	case resp.StatusCode == http.StatusRequestEntityTooLarge:
		return nil, tooLarge(message)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, apiError(fmt.Sprintf("%s returned %s: %s", endpoint, resp.Status, string(respBody)))
	}

	var created Session
	if err := json.Unmarshal(respBody, &created); err != nil {
		return nil, apiError(fmt.Sprintf("parse created session: %v", err))
	}
	return &created, nil
}

func (c *Client) DeleteSession(ctx context.Context, id string) error {
	if id == "" {
		return invalidArgument("session id is required")
	}

	endpoint := c.endpoint + sessionPath(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return apiError(fmt.Sprintf("build request: %v", err))
	}

	resp, err := c.send(c.http, req)
	if err != nil {
		return sendError("delete", endpoint, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	message := controlPlaneMessage(respBody, resp.Status)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return notFound(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode == http.StatusConflict:
		return conflict(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return apiError(fmt.Sprintf("%s returned %s: %s", endpoint, resp.Status, string(respBody)))
	}
	return nil
}

// RestoreOptions is what a restore from snapshot may change (session-platform
// `control-plane/api/openapi.yaml` `RestoreRequest`). A nil field is left out
// of the request, so the session keeps what it has.
type RestoreOptions struct {
	// MemoryMultiplier sets the memory tier of the restored pod. Unlike
	// create, 1 is sent too: it lowers a session back to the default.
	MemoryMultiplier *int
}

// restoreRequest builds a restore or recover POST: no body when opts asks
// for nothing, exactly as before RestoreOptions existed.
func restoreRequest(ctx context.Context, endpoint string, opts RestoreOptions) (*http.Request, error) {
	if opts.MemoryMultiplier == nil {
		return http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	}
	body, err := json.Marshal(map[string]int{"memoryMultiplier": *opts.MemoryMultiplier})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// RecoverSession brings a deleted session back from its last snapshot
// (session-platform AC-B4). It provisions a pod like a create, so it gets the
// create client's timeout.
func (c *Client) RecoverSession(ctx context.Context, id string, opts RestoreOptions) (*Session, error) {
	if id == "" {
		return nil, invalidArgument("session id is required")
	}

	endpoint := c.endpoint + recoverPath(id)
	req, err := restoreRequest(ctx, endpoint, opts)
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}

	resp, err := c.send(c.create, req)
	if err != nil {
		return nil, sendError("post", endpoint, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	message := controlPlaneMessage(respBody, resp.Status)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, notFound(fmt.Sprintf("no recoverable snapshot for session %q: %s", id, message))
	case resp.StatusCode == http.StatusConflict:
		return nil, alreadyExists(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode == http.StatusServiceUnavailable:
		return nil, unavailable(message)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, apiError(fmt.Sprintf("%s returned %s: %s", endpoint, resp.Status, string(respBody)))
	}

	var recovered Session
	if err := json.Unmarshal(respBody, &recovered); err != nil {
		return nil, apiError(fmt.Sprintf("parse recovered session: %v", err))
	}
	return &recovered, nil
}

// InstallGitHubCredentials asks the control plane to have the session's own
// pod issue a GitHub token through its K3s MCP sidecar and write it into the
// session's git and gh files (session-platform AC-E10). The token stays in
// that pod; the answer is its metadata.
func (c *Client) InstallGitHubCredentials(ctx context.Context, id string, in GitHubCredentialsRequest) (*GitHubCredentialsResult, error) {
	if id == "" {
		return nil, invalidArgument("session id is required")
	}
	endpoint := c.endpoint + githubCredentialsPath(id)
	body, err := json.Marshal(in)
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.send(c.github, req)
	if err != nil {
		return nil, sendError("post", endpoint, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	message := controlPlaneMessage(respBody, resp.Status)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, notFound(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode == http.StatusBadRequest, resp.StatusCode == http.StatusUnprocessableEntity:
		return nil, invalidArgument(message)
	case resp.StatusCode == http.StatusConflict:
		return nil, conflict(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		// 502 (the K3s MCP issued nothing) and 503 (the session's sidecar
		// holds no K3s MCP token) are about that session, not about this
		// server's configuration, so they are not the unavailable kind.
		return nil, apiError(fmt.Sprintf("%s returned %s: %s", endpoint, resp.Status, message))
	}

	var parsed GitHubCredentialsResult
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, apiError(fmt.Sprintf("parse GitHub credentials result: %v", err))
	}
	return &parsed, nil
}

// ArchiveSession freezes a session now instead of waiting for the 60-minute
// idle freeze (session-platform AC-B1 · AC-A3): the control plane archives it
// and reclaims its pods. An already-frozen session comes back unchanged.
func (c *Client) ArchiveSession(ctx context.Context, id string) (*Session, error) {
	if id == "" {
		return nil, invalidArgument("session id is required")
	}

	endpoint := c.endpoint + snapshotPath(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}

	resp, err := c.send(c.archive, req)
	if err != nil {
		return nil, sendError("post", endpoint, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	message := controlPlaneMessage(respBody, resp.Status)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, notFound(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode == http.StatusConflict:
		return nil, conflict(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode == http.StatusServiceUnavailable:
		return nil, unavailable(message)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, apiError(fmt.Sprintf("%s returned %s: %s", endpoint, resp.Status, string(respBody)))
	}

	var archived Session
	if err := json.Unmarshal(respBody, &archived); err != nil {
		return nil, apiError(fmt.Sprintf("parse archived session: %v", err))
	}
	return &archived, nil
}

// RestoreSession brings a snapshotted session back into a fresh pod and
// returns it active; an idle session is promoted and an active one comes back
// unchanged (session-platform AC-C4's switch).
func (c *Client) RestoreSession(ctx context.Context, id string, opts RestoreOptions) (*Session, error) {
	if id == "" {
		return nil, invalidArgument("session id is required")
	}

	endpoint := c.endpoint + switchPath(id)
	req, err := restoreRequest(ctx, endpoint, opts)
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}

	resp, err := c.send(c.restore, req)
	if err != nil {
		return nil, sendError("post", endpoint, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	message := controlPlaneMessage(respBody, resp.Status)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, notFound(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode == http.StatusConflict:
		return nil, conflict(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode == http.StatusUnprocessableEntity:
		// A live session asked for the other memory tier: nothing changed.
		return nil, invalidArgument(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode == http.StatusServiceUnavailable:
		return nil, unavailable(message)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, apiError(fmt.Sprintf("%s returned %s: %s", endpoint, resp.Status, string(respBody)))
	}

	var restored Session
	if err := json.Unmarshal(respBody, &restored); err != nil {
		return nil, apiError(fmt.Sprintf("parse restored session: %v", err))
	}
	return &restored, nil
}

// GetSession reads one session's record. It is passive: the control plane
// neither promotes nor restores the session to answer it.
func (c *Client) GetSession(ctx context.Context, id string) (*Session, error) {
	if id == "" {
		return nil, invalidArgument("session id is required")
	}

	endpoint := c.endpoint + sessionPath(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}

	resp, err := c.send(c.http, req)
	if err != nil {
		return nil, sendError("get", endpoint, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, notFound(fmt.Sprintf("session %q: %s", id, controlPlaneMessage(respBody, resp.Status)))
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, apiError(fmt.Sprintf("%s returned %s: %s", endpoint, resp.Status, string(respBody)))
	}

	var got Session
	if err := json.Unmarshal(respBody, &got); err != nil {
		return nil, apiError(fmt.Sprintf("parse session: %v", err))
	}
	return &got, nil
}

// ListSessions returns every session the control plane holds. It issues exactly
// one GET and no other request, so a listing cannot change session state; an
// empty inventory is an empty slice, not an error.
func (c *Client) ListSessions(ctx context.Context) ([]Session, error) {
	endpoint := c.endpoint + sessionsPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}

	resp, err := c.send(c.http, req)
	if err != nil {
		return nil, sendError("get", endpoint, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, apiError(fmt.Sprintf("%s returned %s: %s", endpoint, resp.Status, string(body)))
	}

	var parsed struct {
		Sessions []Session `json:"sessions"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, apiError(fmt.Sprintf("parse sessions: %v", err))
	}
	if parsed.Sessions == nil {
		parsed.Sessions = []Session{}
	}
	return parsed.Sessions, nil
}

// ReadSession returns the output this session accumulated after offset, plus
// the cursor to pass on the next call.
func (c *Client) ReadSession(ctx context.Context, id string, read ReadRequest) (*ReadResult, error) {
	if id == "" {
		return nil, invalidArgument("session id is required")
	}
	if read.Offset < 0 {
		return nil, invalidArgument(fmt.Sprintf("offset must be >= 0, got %d", read.Offset))
	}

	endpoint := c.endpoint + readPath(id)
	body, err := json.Marshal(read)
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.send(c.http, req)
	if err != nil {
		return nil, sendError("post", endpoint, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, notFound(fmt.Sprintf("session %q: %s", id, controlPlaneMessage(respBody, resp.Status)))
	case resp.StatusCode == http.StatusBadRequest:
		return nil, invalidArgument(controlPlaneMessage(respBody, resp.Status))
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, apiError(fmt.Sprintf("%s returned %s: %s", endpoint, resp.Status, string(respBody)))
	}

	var parsed ReadResult
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, apiError(fmt.Sprintf("parse read result: %v", err))
	}
	return &parsed, nil
}

// WriteSession injects payload into the session's workload and reports the
// branch that served it.
func (c *Client) WriteSession(ctx context.Context, id, payload string, opts WriteOptions) (*WriteResult, error) {
	if id == "" {
		return nil, invalidArgument("session id is required")
	}

	endpoint := c.endpoint + writePath(id)
	body, err := json.Marshal(struct {
		Payload       string `json:"payload"`
		ToolApprovals bool   `json:"toolApprovals,omitempty"`
		TurnKey       string `json:"turnKey,omitempty"`
	}{Payload: payload, ToolApprovals: opts.ToolApprovals, TurnKey: opts.TurnKey})
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, apiError(fmt.Sprintf("build request: %v", err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.send(c.http, req)
	if err != nil {
		return nil, sendError("post", endpoint, err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	message := controlPlaneMessage(respBody, resp.Status)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, notFound(fmt.Sprintf("session %q: %s", id, message))
	case resp.StatusCode == http.StatusBadRequest:
		return nil, invalidArgument(message)
	case resp.StatusCode == http.StatusRequestEntityTooLarge:
		return nil, tooLarge(message)
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, busy(message)
	case resp.StatusCode == http.StatusInsufficientStorage:
		return nil, quotaExhausted(message)
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, apiError(fmt.Sprintf("%s returned %s: %s", endpoint, resp.Status, string(respBody)))
	}

	var parsed WriteResult
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, apiError(fmt.Sprintf("parse write result: %v", err))
	}
	return &parsed, nil
}

// send stamps the common headers and, when a token file is configured, the
// tenant token. A token that cannot be read fails the call instead of going out
// without one: an unauthenticated request is the operator, who sees every
// tenant's sessions.
func (c *Client) send(client *http.Client, req *http.Request) (*http.Response, error) {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if c.tokenFile != "" {
		token, err := readToken(c.tokenFile)
		if err != nil {
			return nil, unavailable(err.Error())
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, apiError(fmt.Sprintf("control plane refused this server's tenant identity (SESSION_PLATFORM_TOKEN_FILE): %s",
			controlPlaneMessage(body, resp.Status)))
	}
	return resp, nil
}

func sendError(verb, endpoint string, err error) *Error {
	if e, ok := err.(*Error); ok {
		return e
	}
	return apiError(fmt.Sprintf("%s %s: %v", verb, endpoint, err))
}

// readToken is called per request because the kubelet rotates the projected
// token in place.
func readToken(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("session platform tenant token: %w", err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", fmt.Errorf("session platform tenant token %s is empty", path)
	}
	return token, nil
}

func controlPlaneMessage(body []byte, status string) string {
	var parsed struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil && parsed.Error != "" {
		return parsed.Error
	}
	if len(body) > 0 {
		return status + ": " + string(body)
	}
	return status
}
