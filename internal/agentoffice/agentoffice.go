// Package agentoffice asks agent-office (github.com/dlddu/agent-office), which
// keeps the agents' roles and decides what a role session may call. This server
// passes the role_* tools on to it and enforces its answers.
package agentoffice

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
)

const (
	// requestTimeout covers a cold start of agent-office and of the docstore
	// behind it: both scale to zero.
	requestTimeout = 90 * time.Second
	// startTimeout covers the whole start of a session, whose pod may wait for
	// a node.
	startTimeout = 6 * time.Minute
)

// Refused is agent-office's no to what was asked, in its words.
type Refused string

func (e Refused) Error() string { return string(e) }

// NotConfigured is returned by every call when there is no agent-office.
type NotConfigured struct{}

func (NotConfigured) Error() string     { return "roles unavailable: AGENT_OFFICE_URL is not set" }
func (NotConfigured) Unavailable() bool { return true }

// Caller is who uses a role tool.
type Caller struct {
	// Owner is a person signed in through OAuth (or anyone, on a deployment
	// that authenticates nobody).
	Owner bool `json:"owner,omitempty"`
	// Session is the calling session's id when Owner is false.
	Session string `json:"session,omitempty"`
	// Identity is the caller's authenticated identity.
	Identity string `json:"identity,omitempty"`
}

// Tool is a tool of this server.
type Tool struct {
	Name     string `json:"name"`
	ReadOnly bool   `json:"readOnly"`
}

// Decision is whether a session may call one tool, and if not why.
type Decision struct {
	Tool    string `json:"tool"`
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

// Access is what agent-office decided for a session. Role is empty when it
// knows no role for the session.
type Access struct {
	Role      string     `json:"role"`
	Decisions []Decision `json:"decisions"`
}

// ReadRequest is role_get.
type ReadRequest struct {
	Caller  Caller `json:"caller"`
	Role    string `json:"role,omitempty"`
	Version int64  `json:"version,omitempty"`
	Tools   []Tool `json:"tools,omitempty"`
}

// StartRequest is role_session_start.
type StartRequest struct {
	Caller           Caller   `json:"caller"`
	WorkType         string   `json:"workType"`
	Name             string   `json:"name"`
	WorkloadType     string   `json:"workloadType"`
	Prompt           string   `json:"prompt,omitempty"`
	Model            string   `json:"model,omitempty"`
	Plugins          []string `json:"plugins,omitempty"`
	MemoryMultiplier int      `json:"memoryMultiplier,omitempty"`
}

// ChangeRequest is role_change_request.
type ChangeRequest struct {
	Caller    Caller         `json:"caller"`
	Role      string         `json:"role"`
	Kind      string         `json:"kind"`
	Content   string         `json:"content,omitempty"`
	Tools     []string       `json:"tools,omitempty"`
	Grades    map[string]int `json:"grades,omitempty"`
	Rationale string         `json:"rationale"`
}

// TaskRequest is role_task_create.
type TaskRequest struct {
	Caller           Caller   `json:"caller"`
	WorkType         string   `json:"workType"`
	Goal             string   `json:"goal"`
	Criteria         []string `json:"criteria"`
	SkipVerification bool     `json:"skipVerification,omitempty"`
	MemoryMultiplier int      `json:"memoryMultiplier,omitempty"`
}

// TaskQuery is role_task_get.
type TaskQuery struct {
	Caller Caller `json:"caller"`
	ID     int64  `json:"id,omitempty"`
}

// Client talks to one agent-office.
type Client struct {
	baseURL, tokenFile string
	http, start        *http.Client
}

// FromEnv builds a Client from AGENT_OFFICE_URL and AGENT_OFFICE_TOKEN_FILE,
// the projected ServiceAccount token agent-office knows this server by. It
// returns (nil, nil) when the URL is unset.
func FromEnv() (*Client, error) {
	base := strings.TrimSpace(os.Getenv("AGENT_OFFICE_URL"))
	if base == "" {
		return nil, nil
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("AGENT_OFFICE_URL must be an absolute http(s) URL, got %q", base)
	}
	return New(base, strings.TrimSpace(os.Getenv("AGENT_OFFICE_TOKEN_FILE"))), nil
}

// New builds a Client. tokenFile is read on every call because the kubelet
// rotates the token in place.
func New(baseURL, tokenFile string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"), tokenFile: tokenFile,
		http: &http.Client{Timeout: requestTimeout}, start: &http.Client{Timeout: startTimeout},
	}
}

func (c *Client) token() (string, error) {
	raw, err := os.ReadFile(c.tokenFile)
	if err != nil {
		return "", fmt.Errorf("agent-office service account token: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}

// Access asks which of tools the session may call right now.
func (c *Client) Access(ctx context.Context, session string, tools []Tool) (Access, error) {
	var out Access
	err := c.call(ctx, c.http, http.MethodPost, "/api/access", map[string]any{"session": session, "tools": tools}, &out)
	return out, err
}

// Read answers role_get.
func (c *Client) Read(ctx context.Context, req ReadRequest) (map[string]any, error) {
	var out map[string]any
	err := c.call(ctx, c.http, http.MethodPost, "/api/roles/read", req, &out)
	return out, err
}

// Start answers role_session_start once the session is there and bound.
func (c *Client) Start(ctx context.Context, req StartRequest) (map[string]any, error) {
	var out map[string]any
	err := c.call(ctx, c.start, http.MethodPost, "/api/roles/sessions", req, &out)
	return out, err
}

// Change answers role_change_request.
func (c *Client) Change(ctx context.Context, req ChangeRequest) (map[string]any, error) {
	var out map[string]any
	err := c.call(ctx, c.http, http.MethodPost, "/api/roles/changes", req, &out)
	return out, err
}

// GiveTask answers role_task_create.
func (c *Client) GiveTask(ctx context.Context, req TaskRequest) (map[string]any, error) {
	var out map[string]any
	err := c.call(ctx, c.http, http.MethodPost, "/api/tasks", req, &out)
	return out, err
}

// Tasks answers role_task_get.
func (c *Client) Tasks(ctx context.Context, req TaskQuery) (map[string]any, error) {
	var out map[string]any
	err := c.call(ctx, c.http, http.MethodPost, "/api/tasks/read", req, &out)
	return out, err
}

// SaveTools tells agent-office which tools a permission can name.
func (c *Client) SaveTools(ctx context.Context, tools []Tool) error {
	var out map[string]any
	return c.call(ctx, c.http, http.MethodPut, "/api/tools", map[string]any{"tools": tools}, &out)
}

func (c *Client) call(ctx context.Context, client *http.Client, method, path string, in, out any) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("agent-office: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("agent-office: %w", err)
	}
	token, err := c.token()
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("agent-office did not answer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("agent-office did not answer: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		message := errorMessage(body)
		switch resp.StatusCode {
		case http.StatusUnprocessableEntity:
			return Refused(message)
		case http.StatusUnauthorized:
			return fmt.Errorf("agent-office does not accept this server's service account (401): %s", message)
		}
		return fmt.Errorf("agent-office answered %s: %s", resp.Status, message)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("agent-office: unreadable answer: %w", err)
	}
	return nil
}

func errorMessage(body []byte) string {
	var parsed struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil && parsed.Error != "" {
		return parsed.Error
	}
	text := []rune(strings.TrimSpace(string(body)))
	if len(text) > 200 {
		text = append(text[:200], '…')
	}
	return string(text)
}
