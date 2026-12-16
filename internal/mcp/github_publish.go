package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/github"
	"github.com/dlddu/homelab-k3s-mcp/internal/githubpublish"
	"github.com/dlddu/homelab-k3s-mcp/internal/toolscope"
)

// githubPublish is the approved-publish entrypoint: it performs one GitHub
// write for the calling session and hands back no credential.
//
// It exists because github_app_installation_token cannot be the answer for an
// agent session. That tool's result *is* model context, so a session that needs
// the token for `git` has to route it back out through a tool argument — onto
// an approval screen, into a transcript, into a log. This tool keeps the
// credential inside the server: the caller sends the commits it already has as
// a bundle, the server mints a token for that one repository, pushes, and
// revokes.
//
// Three things are deliberately not caller-controlled: the remote (derived from
// the repository), the operation (a closed set), and the session identity
// (read off the context, never from the arguments). The caps that already bound
// github_app_installation_token bound this too — they are applied to the same
// repository-and-permission pair before the broker is asked for anything.
func (h *Handler) githubPublish(ctx context.Context, raw json.RawMessage) (any, *rpcErr) {
	obj, isObject := decodeObject(raw)
	if !isObject {
		return nil, errf(-32602, "arguments must be an object")
	}

	var req githubpublish.Request
	for _, field := range []struct {
		name string
		dest *string
	}{
		{"repository", &req.Repository},
		{"remote_ref", &req.RemoteRef},
		{"base", &req.Base},
		{"head", &req.Head},
		{"pull_base", &req.PullBase},
		{"pull_head", &req.PullHead},
		{"title", &req.Title},
		{"body", &req.Body},
	} {
		value, present := obj[field.name]
		if !present || value == nil {
			continue
		}
		s, ok := value.(string)
		if !ok {
			return nil, errf(-32602, "%s must be a string", field.name)
		}
		*field.dest = s
	}
	op, ok := obj["operation"].(string)
	if !ok || op == "" {
		return nil, errf(-32602, "operation must be push_ref or create_pull_request")
	}
	req.Operation = githubpublish.Operation(op)

	// The bundle arrives base64 because JSON has no bytes. It is decoded here
	// rather than in the broker so a malformed argument is a protocol error
	// and never reaches the publish path.
	if bv, present := obj["bundle_base64"]; present && bv != nil {
		s, ok := bv.(string)
		if !ok {
			return nil, errf(-32602, "bundle_base64 must be a string")
		}
		decoded, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
		if derr != nil {
			return nil, errf(-32602, "bundle_base64 is not base64")
		}
		if len(decoded) > githubpublish.MaxBundleBytes {
			return nil, errf(-32602, "the bundle is over the %d byte cap",
				githubpublish.MaxBundleBytes)
		}
		req.Bundle = decoded
	}

	// The same caps and self-repository guard github_app_installation_token
	// runs, applied to the pair this publish would mint. A repository the
	// caller could not get a token for is refused here, before the broker
	// exists in the picture.
	perms, permsKnown := githubpublish.PermissionsFor(req.Operation)
	if !permsKnown {
		return toolError(ctx, githubpublish.ErrUnsupportedOperation), nil
	}
	repoName := req.Repository
	if _, name, found := strings.Cut(req.Repository, "/"); found {
		repoName = name
	}
	cappedRepos, cappedPerms, capErr := applyTokenCaps(
		toolscope.TokenCapsFrom(ctx), []string{repoName}, perms)
	if capErr != nil {
		return nil, capErr
	}
	if guardErr := guardSelfWorkflows(toolscope.SelfRepository(ctx), cappedRepos, cappedPerms); guardErr != nil {
		return nil, guardErr
	}

	if h.publisher == nil {
		return toolError(ctx, githubpublish.ErrIssuerUnavailable), nil
	}
	out, err := h.publisher.Publish(ctx, sessionIDFrom(ctx), req)
	if err != nil {
		// A partial outcome still carries facts worth having — a pull request
		// that was opened at the wrong head, for instance — so the result is
		// returned alongside the refusal rather than discarded.
		if out.PullRequestNumber != 0 || out.Pushed {
			return toolText(err.Error()+"\n"+prettyJSON(publishPayload(out)), true), nil
		}
		return toolError(ctx, err), nil
	}
	return successResult(publishPayload(out)), nil
}

// publishPayload is the whole of what a caller learns. There is no field a
// credential could occupy, which is the property this tool exists to have.
func publishPayload(out githubpublish.Result) map[string]any {
	payload := map[string]any{
		"repository":        out.Repository,
		"operation":         string(out.Operation),
		"token_expires_at":  out.TokenExpiresAt,
		"token_revoked":     out.TokenRevoked,
		"workspace_cleaned": out.WorkspaceCleaned,
	}
	if out.Pushed {
		payload["pushed"] = true
		payload["remote_ref"] = out.RemoteRef
		payload["head"] = out.Head
		payload["bundle_commits"] = out.BundleCommits
	}
	if out.PullRequestNumber != 0 {
		payload["pull_request_number"] = out.PullRequestNumber
		payload["pull_request_url"] = out.PullRequestURL
		payload["pull_request_created"] = out.PullRequestCreated
	}
	return payload
}

// publisher is the broker as this package needs it — an interface so a test can
// dispatch the tool without a GitHub App or a git remote.
type publisher interface {
	Publish(ctx context.Context, sessionID string, req githubpublish.Request) (githubpublish.Result, error)
}

// WithPublisher wires the approved-publish broker. Absent it, github_publish
// reports that the deployment has no issuer rather than falling back to
// anything.
func WithPublisher(p publisher) Option { return func(h *Handler) { h.publisher = p } }

// IssuerFromService adapts the existing GitHub App issuance to the broker's
// Issuer. Going through github.Service is the point: the caps, permission
// narrowing and installation binding already implemented there are what this
// tool inherits, so there is no second issuance path to keep in step.
func IssuerFromService(svc github.Service) githubpublish.Issuer { return serviceIssuer{svc: svc} }

type serviceIssuer struct{ svc github.Service }

func (p serviceIssuer) IssueInstallationToken(ctx context.Context, repos []string, perms map[string]any) (githubpublish.Token, error) {
	tok, err := p.svc.CreateInstallationToken(ctx, repos, perms)
	if err != nil {
		return githubpublish.Token{}, err
	}
	if tok == nil {
		return githubpublish.Token{}, errors.New("the issuer returned no token")
	}
	// A malformed expiry is not worth failing a publish over; an unparsed one
	// simply reads as a zero time in the result.
	expires, _ := time.Parse(time.RFC3339, tok.ExpiresAt)
	return githubpublish.Token{Value: tok.Token, ExpiresAt: expires}, nil
}

// CapsAuthorizer is the ownership boundary for github_publish: a repository is
// publishable exactly when this caller's existing token caps would let it mint
// a token for that repository with *that operation's* permissions.
//
// Deriving it from the caps rather than from a second allow list is the point.
// There is one answer to "what may this caller write to", and it is the one
// github_app_installation_token already enforces — so the two cannot drift, and
// widening one does not silently widen the other.
type CapsAuthorizer struct{}

// MayPublish reports whether the caps on ctx admit this repository for this
// operation. The repository arrives as owner/name and the caps speak in bare
// names, which is the same narrowing the token tool does.
func (CapsAuthorizer) MayPublish(ctx context.Context, _, repository string, op githubpublish.Operation) (bool, error) {
	perms, known := githubpublish.PermissionsFor(op)
	if !known {
		return false, nil
	}
	caps := toolscope.TokenCapsFrom(ctx)
	if len(caps) == 0 {
		// Absent caps are not a grant. The installation-token tool mints
		// freely in that state because its own answer is the only thing at
		// stake; this tool writes to GitHub, so "nobody narrowed this caller"
		// must not be read as "this caller may push". A deployment that wants
		// github_publish configures caps, or supplies its own Authorizer.
		return false, nil
	}
	name := repository
	if _, after, found := strings.Cut(repository, "/"); found {
		name = after
	}
	// Exactly this operation's permissions, for exactly this repository: a
	// caller admitted to open a pull request is not thereby admitted to push.
	if _, _, err := applyTokenCaps(caps, []string{name}, perms); err != nil {
		return false, nil
	}
	return true, nil
}
