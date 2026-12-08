// Package githubpublish brokers the two GitHub writes a work session needs in
// order to publish a branch it already holds: creating the remote ref, and
// opening the pull request for it.
//
// Why a broker rather than handing the session a token.
//
// github_app_installation_token returns the secret as the body of its own
// answer. For an agent session that answer *is* model context, so every route
// from there to `git` runs back out through a tool argument — which puts the
// credential on an approval screen, in a transcript and in a log. The manual
// "merge it yourself" step exists for exactly that reason.
//
// So the credential never travels as data. One approved call names a
// repository, a base, an immutable head SHA and a target ref, and carries the
// session's own commits as a size-capped git bundle. This package verifies the
// bundle really is those commits, mints a token for that one repository with
// the one permission the operation needs, pushes, and revokes. Nothing secret
// goes back to the caller.
//
// What this deliberately is not: it runs no caller-supplied command, accepts no
// caller-supplied URL or remote, and writes to no repository the caller's own
// token caps did not already allow. Operation is a closed set, the remote is
// derived from the repository, and ownership comes from the session identity on
// the context — never from a request field.
package githubpublish

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// MaxBundleBytes caps the decoded bundle. It bounds what one approved call can
// move onto a trusted disk, and it is small enough that a bundle has to be the
// session's own narrow range rather than a repository.
const MaxBundleBytes = 8 << 20

// Operation is the closed set of writes this broker performs. Anything outside
// it is refused before a token is minted, so an unknown operation cannot even
// cause an issuance.
type Operation string

const (
	// OpPushRef creates or fast-forwards one remote ref at the approved head.
	// It never force-updates and never deletes.
	OpPushRef Operation = "push_ref"
	// OpCreatePullRequest opens one pull request for a ref already on the
	// remote. It is a pure API call: no bundle, and nothing written to disk.
	OpCreatePullRequest Operation = "create_pull_request"
)

// PermissionsFor is the narrowest GitHub permission each operation needs. A
// token is minted with exactly this and nothing else. It is exported so the
// caller that applies the deployment's token caps can apply them to the very
// pair this package would mint, rather than to a guess at it.
func PermissionsFor(op Operation) (map[string]any, bool) {
	switch op {
	case OpPushRef:
		return map[string]any{"contents": "write"}, true
	case OpCreatePullRequest:
		// contents:read is needed as well as pull_requests:write — the Git
		// refs API is what binds the approved head to the branch, and on a
		// private repository reading a ref requires it. It is read, not write:
		// this operation changes no content.
		return map[string]any{"contents": "read", "pull_requests": "write"}, true
	default:
		return nil, false
	}
}

var (
	// ErrUnsupportedOperation is an operation outside the closed set above.
	ErrUnsupportedOperation = errors.New("githubpublish: unsupported operation")
	// ErrInvalidRequest is a request this broker will not act on: a malformed
	// repository or ref, a head that is not a full object name, a pull request
	// with no title, a bundle that is missing, oversized or unreadable.
	ErrInvalidRequest = errors.New("githubpublish: invalid request")
	// ErrBundleMismatch is a bundle that does not hold exactly what the call
	// said it holds — a different tip, or a different prerequisite. Refusing
	// here is what keeps the approved SHA the published SHA.
	ErrBundleMismatch = errors.New("githubpublish: the bundle does not match the approved base and head")
	// ErrNotAllowed is a repository this caller may not write to. It reads the
	// same whether the repository is unknown or merely not granted, so the
	// allow list cannot be probed by the shape of the refusal.
	ErrNotAllowed = errors.New("githubpublish: this session may not publish to that repository")
	// ErrIssuerUnavailable is a deployment with no GitHub App configured.
	ErrIssuerUnavailable = errors.New("githubpublish: no installation token issuer is configured")
	// ErrTokenExpired is a token past its expiry, or one that states no expiry
	// at all. Both are refused: this tool publishes only with a credential
	// whose lifetime it can see.
	ErrTokenExpired = errors.New("githubpublish: the issued token has no usable lifetime")
)

// Token is the issuer's answer, narrowed to what this package uses. It is never
// placed in a Result and never logged.
type Token struct {
	Value     string
	ExpiresAt time.Time
}

// Issuer mints a short-lived installation token. The signature mirrors the
// existing github.Service.CreateInstallationToken, so a deployment wires the
// live issuer in and this package grows no issuance of its own — the caps that
// already apply to that issuer therefore apply here unchanged.
type Issuer interface {
	IssueInstallationToken(ctx context.Context, repositories []string, permissions map[string]any) (Token, error)
}

// Revoker discards a token before its natural expiry. Optional: an issuer that
// cannot revoke lets the short TTL do the work, which is why Result reports
// whether revocation happened instead of this being required.
type Revoker interface {
	RevokeInstallationToken(ctx context.Context, token string) error
}

// Authorizer answers whether the session on the context may perform one
// operation on one repository — the caller/tenant/session ownership boundary.
//
// The operation is part of the question on purpose: a caller admitted to open a
// pull request is not thereby admitted to push a ref, and the two need
// different permissions. It lives outside this package so the broker cannot
// widen it.
type Authorizer interface {
	MayPublish(ctx context.Context, sessionID, repository string, op Operation) (bool, error)
}

// Request is one approved publish. It holds no credential and no remote URL:
// the remote is derived from Repository, so an approval screen showing these
// fields shows the whole effect.
//
// SessionID is absent on purpose. Ownership is read from the context by the
// caller of Publish, so a request cannot claim to be another session.
type Request struct {
	Repository string // owner/name
	Operation  Operation

	// Push.
	RemoteRef string // refs/heads/<name>
	Base      string // full 40-hex: the commit the bundle is built on
	Head      string // full 40-hex: the commit the ref must end at
	// Bundle is the decoded git bundle carrying base..head and nothing else.
	Bundle []byte

	// Pull request. PullHead is the remote branch; Head above is the commit it
	// must be at, and it is required here too — a pull request that describes a
	// branch which moved after review is exactly what that binding prevents.
	PullBase string
	PullHead string
	Title    string
	Body     string
}

// Result is what a caller is told. Every field is safe to print, store and show
// to a human; there is deliberately no field a token could occupy.
type Result struct {
	Repository string    `json:"repository"`
	Operation  Operation `json:"operation"`

	Pushed    bool   `json:"pushed,omitempty"`
	RemoteRef string `json:"remote_ref,omitempty"`
	Head      string `json:"head,omitempty"`
	// BundleCommits is how many commits the verified bundle carried over the
	// approved base — the number a reviewer can compare against the PR.
	BundleCommits int `json:"bundle_commits,omitempty"`

	PullRequestNumber int    `json:"pull_request_number,omitempty"`
	PullRequestURL    string `json:"pull_request_url,omitempty"`
	// PullRequestCreated separates "this call opened it" from "one was already
	// open for the same base and head". Both are successes; reporting a reuse
	// as a creation would claim work this call did not do.
	PullRequestCreated bool `json:"pull_request_created,omitempty"`

	// TokenExpiresAt and TokenRevoked describe the credential's life without
	// describing the credential.
	TokenExpiresAt time.Time `json:"token_expires_at"`
	TokenRevoked   bool      `json:"token_revoked"`
	// WorkspaceCleaned reports that the request-scoped directory — the trusted
	// bare repo and the credential file — is gone. A false here is the one
	// condition worth alerting on.
	WorkspaceCleaned bool `json:"workspace_cleaned"`
}

var (
	repoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9][A-Za-z0-9._-]*$`)
	refPattern  = regexp.MustCompile(`^refs/heads/[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	shaPattern  = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Broker performs approved publishes. Zero values are not usable; use New.
type Broker struct {
	issuer  Issuer
	auth    Authorizer
	revoker Revoker // optional

	// gitRemoteBase and apiBase are the only indirection a test needs, and the
	// only way a non-GitHub endpoint could be reached. The deployment sets
	// them; a request never can, so a caller cannot redirect a push.
	gitRemoteBase string
	apiBase       string

	// runDir is the parent of the per-request workspaces.
	runDir string

	http *http.Client
	// now is injectable so the expiry guard is testable without sleeping.
	now func() time.Time
}

// Option configures a Broker. The defaults are github.com.
type Option func(*Broker)

// WithEndpoints overrides the git remote and API bases — for tests, and for a
// deployment pointed at GitHub Enterprise. A request can never set these.
func WithEndpoints(gitRemoteBase, apiBase string) Option {
	return func(b *Broker) { b.gitRemoteBase, b.apiBase = gitRemoteBase, apiBase }
}

// WithRunDir sets the parent of the per-request workspaces.
func WithRunDir(dir string) Option { return func(b *Broker) { b.runDir = dir } }

// WithRevoker wires token revocation.
func WithRevoker(r Revoker) Option { return func(b *Broker) { b.revoker = r } }

// WithHTTPClient overrides the client used for the API call.
func WithHTTPClient(c *http.Client) Option { return func(b *Broker) { b.http = c } }

// WithClock overrides the clock the expiry guard reads. For tests.
func WithClock(now func() time.Time) Option { return func(b *Broker) { b.now = now } }

// New builds a Broker. A nil issuer or authorizer is a programming error rather
// than a refusal at request time, so a misconfigured deployment fails loudly.
func New(issuer Issuer, auth Authorizer, opts ...Option) (*Broker, error) {
	if issuer == nil || auth == nil {
		return nil, fmt.Errorf("githubpublish: an issuer and an authorizer are required")
	}
	b := &Broker{
		issuer:        issuer,
		auth:          auth,
		gitRemoteBase: "https://github.com/",
		apiBase:       "https://api.github.com",
		runDir:        os.TempDir(),
		http:          &http.Client{Timeout: 60 * time.Second},
		now:           time.Now,
	}
	for _, o := range opts {
		o(b)
	}
	return b, nil
}

func validate(req Request) error {
	if !repoPattern.MatchString(req.Repository) {
		return fmt.Errorf("%w: repository must be owner/name", ErrInvalidRequest)
	}
	switch req.Operation {
	case OpPushRef:
		if !refPattern.MatchString(req.RemoteRef) {
			return fmt.Errorf("%w: remote ref must be refs/heads/<name>", ErrInvalidRequest)
		}
		// A short SHA or a branch name would let the ref land on whatever that
		// name resolves to later, which is not what was approved.
		if !shaPattern.MatchString(req.Head) {
			return fmt.Errorf("%w: head must be a full 40-hex object name", ErrInvalidRequest)
		}
		if !shaPattern.MatchString(req.Base) {
			return fmt.Errorf("%w: base must be a full 40-hex object name", ErrInvalidRequest)
		}
		if len(req.Bundle) == 0 {
			return fmt.Errorf("%w: a bundle carrying base..head is required", ErrInvalidRequest)
		}
		if len(req.Bundle) > MaxBundleBytes {
			return fmt.Errorf("%w: bundle is %d bytes, over the %d cap",
				ErrInvalidRequest, len(req.Bundle), MaxBundleBytes)
		}
	case OpCreatePullRequest:
		if strings.TrimSpace(req.PullBase) == "" || strings.TrimSpace(req.PullHead) == "" {
			return fmt.Errorf("%w: base and head branches are required", ErrInvalidRequest)
		}
		if !shaPattern.MatchString(req.Head) {
			// Without this the pull request would be opened against whatever
			// the branch happens to point at, which is not what was approved.
			return fmt.Errorf("%w: head must be a full 40-hex object name", ErrInvalidRequest)
		}
		if strings.TrimSpace(req.Title) == "" {
			return fmt.Errorf("%w: a pull request needs a title", ErrInvalidRequest)
		}
	default:
		return ErrUnsupportedOperation
	}
	return nil
}
