package githubpublish

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Revocation goes to GitHub's one fixed endpoint, authenticating with the token
// being discarded — that is how GitHub scopes the call.
func TestRevocationCallsTheFixedEndpointWithTheTokenItDiscards(t *testing.T) {
	var method, path, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path, auth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	if err := NewTokenRevoker(srv.URL, nil).RevokeInstallationToken(context.Background(), fixtureToken); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if method != http.MethodDelete || path != "/installation/token" {
		t.Fatalf("called %s %s, want DELETE /installation/token", method, path)
	}
	if auth != "Bearer "+fixtureToken {
		t.Fatal("the revocation did not authenticate with the token being discarded")
	}
}

// A refusal is reported, so Result records that disposal did not happen and the
// TTL is left to finish the job — rather than claiming a revocation that failed.
func TestARefusedRevocationIsReportedNotSwallowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()

	err := NewTokenRevoker(srv.URL, nil).RevokeInstallationToken(context.Background(), fixtureToken)
	if err == nil {
		t.Fatal("want the refusal to surface")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v, want the status summarised", err)
	}
	if strings.Contains(err.Error(), "Bad credentials") {
		t.Fatalf("the remote's own text was relayed: %v", err)
	}
}

// An authenticated revocation is not followed to another host.
func TestRevocationDoesNotFollowRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/elsewhere", http.StatusMovedPermanently)
	}))
	defer srv.Close()

	if err := NewTokenRevoker(srv.URL, nil).RevokeInstallationToken(context.Background(), fixtureToken); err == nil {
		t.Fatal("want a refusal rather than a followed redirect")
	}
}

// The broker's disposal path uses it: a real revoker, a real endpoint, and the
// result says the token was revoked.
func TestTheBrokerRevokesThroughTheEndpointAfterAPublish(t *testing.T) {
	var revoked int
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/installation/token" {
			revoked++
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Error(w, `{"message":"unexpected"}`, http.StatusTeapot)
	}))
	defer api.Close()

	o := newOrigin(t)
	bundle, head := bundleFor(t, o, 1)
	b, err := New(&fakeIssuer{}, allowAll{},
		WithEndpoints(o.url, api.URL), WithRunDir(t.TempDir()),
		WithRevoker(NewTokenRevoker(api.URL, nil)), WithClock(fixtureClock()))
	if err != nil {
		t.Fatal(err)
	}
	out, perr := b.Publish(context.Background(), "sess-1", Request{
		Repository: "owner/repo", Operation: OpPushRef,
		RemoteRef: "refs/heads/feat/x", Base: o.base, Head: head, Bundle: bundle,
	})
	if perr != nil {
		t.Fatalf("publish: %v", perr)
	}
	if revoked != 1 {
		t.Fatalf("revocation calls = %d, want 1", revoked)
	}
	if !out.TokenRevoked {
		t.Fatal("result did not report the revocation")
	}
}
