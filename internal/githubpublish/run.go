package githubpublish

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// cleanupGrace is how long disposal gets after the request's own context is
// done. Cleanup runs on a context detached from the caller's, so a cancelled
// or timed-out publish still revokes its token and removes its workspace.
const cleanupGrace = 20 * time.Second

// Publish validates, authorizes, mints, acts, and disposes — in that order.
//
// sessionID is the caller's identity as the server knows it; the dispatcher
// reads it off the context. It is a parameter rather than a Request field so a
// request body cannot claim to be a different session.
//
// The results are named because disposal happens in a deferred function and
// records what it did: a caller learns whether the token was revoked and the
// workspace removed even on the error paths.
func (b *Broker) Publish(ctx context.Context, sessionID string, req Request) (out Result, err error) {
	if strings.TrimSpace(sessionID) == "" {
		return Result{}, fmt.Errorf("%w: the caller's session is unknown", ErrInvalidRequest)
	}
	if verr := validate(req); verr != nil {
		return Result{}, verr
	}
	repo := strings.ToLower(req.Repository)
	allowed, aerr := b.auth.MayPublish(ctx, sessionID, repo, req.Operation)
	if aerr != nil {
		return Result{}, fmt.Errorf("githubpublish: authorize: %w", aerr)
	}
	if !allowed {
		return Result{}, ErrNotAllowed
	}
	perms, ok := PermissionsFor(req.Operation)
	if !ok {
		return Result{}, ErrUnsupportedOperation
	}

	out = Result{Repository: repo, Operation: req.Operation, WorkspaceCleaned: true}

	// Reading the base from the remote needs a credential, so issuance comes
	// before verification here. Everything cheap that can refuse the request —
	// shape, operation, ownership — has already run, so no refusable request
	// reaches this point.
	_, name, _ := strings.Cut(repo, "/")
	tok, ierr := b.issuer.IssueInstallationToken(ctx, []string{name}, perms)
	if ierr != nil {
		return out, fmt.Errorf("githubpublish: issue: %w", ierr)
	}
	if tok.Value == "" {
		return out, ErrIssuerUnavailable
	}
	out.TokenExpiresAt = tok.ExpiresAt
	// This tool exists for short-lived tokens, and the issuance interface it
	// wraps always states expires_at. A token past its expiry — or stating
	// none at all — would fail at the remote as an authentication error, which
	// reads like a permissions problem rather than the lifetime problem it is.
	// Both are refused here, before any remote write, and the credential is
	// still revoked and cleaned up below.
	if tok.ExpiresAt.IsZero() || !tok.ExpiresAt.After(b.now()) {
		defer func() {
			if b.revoker != nil {
				dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupGrace)
				defer cancel()
				if rerr := b.revoker.RevokeInstallationToken(dctx, tok.Value); rerr == nil {
					out.TokenRevoked = true
				}
			}
			tok.Value = ""
		}()
		return out, ErrTokenExpired
	}

	var w *workspace
	defer func() {
		// Detached from ctx on purpose: disposal is not the caller's to cancel.
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupGrace)
		defer cancel()
		if b.revoker != nil {
			if rerr := b.revoker.RevokeInstallationToken(dctx, tok.Value); rerr == nil {
				out.TokenRevoked = true
			}
		}
		tok.Value = ""
		if w != nil {
			out.WorkspaceCleaned = w.remove()
		}
	}()

	if req.Operation == OpCreatePullRequest {
		num, url, created, perr := b.pullRequest(ctx, repo, req, tok)
		if perr != nil {
			return out, perr
		}
		out.PullRequestNumber, out.PullRequestURL, out.PullRequestCreated = num, url, created
		return out, nil
	}

	w, err = b.newWorkspace()
	if err != nil {
		return out, err
	}
	if cerr := b.materialiseCredential(w, repo, tok); cerr != nil {
		return out, cerr
	}
	if ierr := b.initTrusted(ctx, w); ierr != nil {
		return out, ierr
	}

	// The default branch is refused before anything is imported: a push there
	// would bypass review, which this tool must never be able to do.
	def, derr := b.defaultBranchRef(ctx, w, repo)
	if derr != nil {
		return out, derr
	}
	if req.RemoteRef == def {
		return out, fmt.Errorf("%w: %s is the remote's default branch; publish a branch and open a pull request",
			ErrNotAllowed, req.RemoteRef)
	}

	commits, serr := b.seedAndImport(ctx, w, repo, req)
	if serr != nil {
		return out, serr
	}
	out.BundleCommits = commits

	if perr := b.push(ctx, w, repo, req); perr != nil {
		return out, perr
	}
	out.Pushed, out.RemoteRef, out.Head = true, req.RemoteRef, req.Head
	return out, nil
}

// materialiseCredential writes the token where git will read it, and nowhere
// else.
//
// The file is created 0600 by O_EXCL rather than chmod-ed afterwards, so there
// is no instant where it is both readable and populated. The helper answers
// only `get`, and only for this exact host and repository path — git is told
// the full path (credential.useHttpPath=true), so a redirect or a misconfigured
// remote cannot coax the credential out for anything else.
func (b *Broker) materialiseCredential(w *workspace, repo string, tok Token) error {
	w.credPath = filepath.Join(w.dir, "credential")
	f, err := os.OpenFile(w.credPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("githubpublish: credential file: %w", err)
	}
	_, werr := io.WriteString(f, "username=x-access-token\npassword="+tok.Value+"\n")
	cerr := f.Close()
	if werr != nil || cerr != nil {
		return fmt.Errorf("githubpublish: write credential: %w", errors.Join(werr, cerr))
	}

	host, path := remoteHostPath(b.gitRemoteBase, repo)
	w.helperPath = filepath.Join(w.dir, "helper")
	helper := "#!/bin/sh\n" +
		"# Answers only `get`, and only for the one repository this request is for.\n" +
		"# Stores nothing and erases nothing.\n" +
		"[ \"$1\" = get ] || exit 0\n" +
		"host=''; path=''\n" +
		"while IFS= read -r line; do\n" +
		"  [ -z \"$line\" ] && break\n" +
		"  case \"$line\" in\n" +
		"    host=*) host=${line#host=} ;;\n" +
		"    path=*) path=${line#path=} ;;\n" +
		"  esac\n" +
		"done\n" +
		"[ \"$host\" = " + shellQuote(host) + " ] || exit 0\n" +
		"[ \"${path%.git}\" = " + shellQuote(strings.TrimSuffix(path, ".git")) + " ] || exit 0\n" +
		"cat " + shellQuote(w.credPath) + "\n"
	if err := os.WriteFile(w.helperPath, []byte(helper), 0o700); err != nil {
		return fmt.Errorf("githubpublish: credential helper: %w", err)
	}
	return nil
}

// remoteHostPath splits the configured base plus repository into the host and
// path git will ask the helper about.
func remoteHostPath(base, repo string) (host, path string) {
	rest := base
	for _, p := range []string{"https://", "http://"} {
		if trimmed, ok := strings.CutPrefix(rest, p); ok {
			rest = trimmed
			break
		}
	}
	host, prefix, _ := strings.Cut(strings.TrimSuffix(rest, "/"), "/")
	path = strings.TrimPrefix(prefix+"/"+repo, "/")
	return host, path
}

// push sends the verified tip to the fixed remote. Neither --force nor a
// leading '+' appears in the refspec, so this can only create or fast-forward
// the one named ref, and the credential is in no argument and no environment
// variable.
func (b *Broker) push(ctx context.Context, w *workspace, repo string, req Request) error {
	refspec := req.Head + ":" + req.RemoteRef
	if _, err := b.git(ctx, w.repoDir, b.hardenedRemote(w),
		"push", b.remoteURL(repo), refspec); err != nil {
		// The remote's own text is not relayed — a caller learns which ref
		// failed, not whatever the server chose to say.
		return fmt.Errorf("githubpublish: the remote refused the push of %s", req.RemoteRef)
	}
	return nil
}
