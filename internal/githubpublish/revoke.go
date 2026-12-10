package githubpublish

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

// tokenRevoker discards an installation token through GitHub's fixed
// revocation endpoint.
//
// It exists because github.Service exposes only issuance — revocation is a
// private detail of its Client — so a broker that wants disposal has to make
// the call itself. The endpoint is a constant, the request carries the token
// being discarded as its own bearer (that is how GitHub scopes the call), and
// no other input reaches it: there is nothing here a caller could redirect.
type tokenRevoker struct {
	apiBase string
	http    *http.Client
}

// NewTokenRevoker returns a Revoker for DELETE /installation/token. apiBase is
// the deployment's API root, so a test can point it at a local server; it is
// never caller-supplied.
func NewTokenRevoker(apiBase string, client *http.Client) Revoker {
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return tokenRevoker{apiBase: apiBase, http: client}
}

// RevokeInstallationToken discards the token. A non-2xx is returned as an error
// so the caller records that revocation did not happen and lets the TTL finish
// the job, rather than reporting a disposal that did not occur.
func (r tokenRevoker) RevokeInstallationToken(ctx context.Context, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, r.apiBase+"/installation/token", nil)
	if err != nil {
		return fmt.Errorf("githubpublish: build the revocation request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	client := *r.http
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return fmt.Errorf("githubpublish: refusing to follow a redirect while revoking")
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("githubpublish: the revocation call failed")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("githubpublish: revocation answered %d", resp.StatusCode)
	}
	return nil
}
