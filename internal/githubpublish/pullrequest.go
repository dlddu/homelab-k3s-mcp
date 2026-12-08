package githubpublish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// prView is the part of GitHub's pull request shape this package reads.
type prView struct {
	Number  int    `json:"number"`
	HTMLURL string `json:"html_url"`
	Base    struct {
		Ref string `json:"ref"`
	} `json:"base"`
	Head struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
}

// pullRequest opens the pull request, or reports the one already open for the
// same base and head.
//
// The approved head SHA is bound at every step, because a pull request that
// describes a branch which moved after review is the failure this guards:
//
//   - the remote branch must be at exactly the approved head before anything
//     is created;
//   - an existing open pull request is reused only when its own head.sha is
//     that same commit — otherwise it is a different change wearing the same
//     branch name, and reusing it would silently publish something else;
//   - the created pull request's head.sha is checked too, since the branch can
//     move between the read and the create;
//   - a 422 from a concurrent create is resolved by re-reading, and the
//     re-read is held to the same head.sha rule.
//
// created distinguishes the two successful outcomes, so a caller never reports
// a reuse as a new pull request.
func (b *Broker) pullRequest(ctx context.Context, repo string, req Request, tok Token) (number int, htmlURL string, created bool, err error) {
	branch := strings.TrimPrefix(req.PullHead, "refs/heads/")

	remoteSHA, rerr := b.refSHA(ctx, repo, branch, tok)
	if rerr != nil {
		return 0, "", false, rerr
	}
	if remoteSHA != req.Head {
		return 0, "", false, fmt.Errorf("%w: %s is at %s on the remote, not the approved head",
			ErrBundleMismatch, branch, remoteSHA)
	}
	// The base must be a branch of this same repository, so a pull request
	// cannot be aimed at a ref that does not exist or lives elsewhere.
	if _, berr := b.refSHA(ctx, repo, strings.TrimPrefix(req.PullBase, "refs/heads/"), tok); berr != nil {
		return 0, "", false, fmt.Errorf("%w: base %s is not a branch of that repository",
			ErrInvalidRequest, req.PullBase)
	}

	owner, _, _ := strings.Cut(repo, "/")
	qualifiedHead := owner + ":" + branch
	if pr, found, lerr := b.openPullRequest(ctx, repo, qualifiedHead, req.PullBase, tok); lerr != nil {
		return 0, "", false, lerr
	} else if found {
		if pr.Head.SHA != req.Head {
			return 0, "", false, fmt.Errorf(
				"%w: pull request #%d already open for %s is at %s, not the approved head",
				ErrBundleMismatch, pr.Number, branch, pr.Head.SHA)
		}
		return pr.Number, pr.HTMLURL, false, nil
	}

	body, merr := json.Marshal(map[string]any{
		"title": req.Title, "body": req.Body, "base": req.PullBase, "head": branch,
	})
	if merr != nil {
		return 0, "", false, fmt.Errorf("githubpublish: encode pull request: %w", merr)
	}
	var pr prView
	status, aerr := b.api(ctx, http.MethodPost, "/repos/"+repo+"/pulls", body, tok, http.StatusCreated, &pr)
	if aerr != nil {
		// 422 is what GitHub answers when a pull request for this head already
		// exists — the usual cause being a concurrent create. Re-read rather
		// than reporting a failure for work that is in fact done.
		if status == http.StatusUnprocessableEntity {
			if existing, found, lerr := b.openPullRequest(ctx, repo, qualifiedHead, req.PullBase, tok); lerr == nil && found {
				if existing.Head.SHA != req.Head {
					return 0, "", false, fmt.Errorf(
						"%w: pull request #%d is at %s, not the approved head",
						ErrBundleMismatch, existing.Number, existing.Head.SHA)
				}
				return existing.Number, existing.HTMLURL, false, nil
			}
		}
		return 0, "", false, aerr
	}
	if pr.Head.SHA != req.Head {
		// The branch moved between the read and the create. The pull request
		// exists, so it is reported with its real head rather than hidden.
		return pr.Number, pr.HTMLURL, true, fmt.Errorf(
			"%w: pull request #%d was opened but its head is %s, not the approved head",
			ErrBundleMismatch, pr.Number, pr.Head.SHA)
	}
	return pr.Number, pr.HTMLURL, true, nil
}

// refSHA reads what one branch points at on the remote. This is the Git refs
// API, which is why the pull request operation's token carries contents:read.
func (b *Broker) refSHA(ctx context.Context, repo, branch string, tok Token) (string, error) {
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	path := "/repos/" + repo + "/git/ref/heads/" + url.PathEscape(branch)
	if _, err := b.api(ctx, http.MethodGet, path, nil, tok, http.StatusOK, &ref); err != nil {
		return "", fmt.Errorf("%w: %s is not a branch on that repository", ErrBundleMismatch, branch)
	}
	if !shaPattern.MatchString(ref.Object.SHA) {
		return "", fmt.Errorf("%w: the remote gave no commit for %s", ErrBundleMismatch, branch)
	}
	return ref.Object.SHA, nil
}

// openPullRequest finds an open pull request for this head and base.
func (b *Broker) openPullRequest(ctx context.Context, repo, qualifiedHead, base string, tok Token) (prView, bool, error) {
	var list []prView
	q := url.Values{"state": {"open"}, "head": {qualifiedHead}, "base": {base}, "per_page": {"100"}}
	path := "/repos/" + repo + "/pulls?" + q.Encode()
	if _, err := b.api(ctx, http.MethodGet, path, nil, tok, http.StatusOK, &list); err != nil {
		return prView{}, false, err
	}
	want := strings.TrimPrefix(base, "refs/heads/")
	for _, pr := range list {
		if pr.Base.Ref == want {
			return pr, true, nil
		}
	}
	return prView{}, false, nil
}

// api makes one authenticated GitHub call and returns the status it saw, so a
// caller can branch on it without the body.
//
// The token is an Authorization header and is written nowhere. Redirects are
// not followed: a 3xx would move an authenticated request — and its header — to
// somewhere this package did not choose. The remote's response body is never
// relayed; a failure is summarised by its status code, because an error string
// chosen by the far side is not something to hand back to a caller or paste
// into a log.
func (b *Broker) api(ctx context.Context, method, path string, body []byte, tok Token, want int, into any) (int, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.apiBase+path, reader)
	if err != nil {
		return 0, fmt.Errorf("githubpublish: could not build the %s request", method)
	}
	req.Header.Set("Authorization", "Bearer "+tok.Value)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	client := *b.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return fmt.Errorf("githubpublish: refusing to follow a redirect on an authenticated request")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("githubpublish: %s to github failed", method)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != want {
		return resp.StatusCode, fmt.Errorf("githubpublish: github answered %d for this %s", resp.StatusCode, method)
	}
	if into == nil {
		return resp.StatusCode, nil
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return resp.StatusCode, fmt.Errorf("githubpublish: could not read github's answer")
	}
	return resp.StatusCode, nil
}
