package githubpublish

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

// A repository this session may not write to is refused, and — the part that
// matters — no token is minted for it. A refused request that still caused an
// issuance would leave a live credential behind for nothing.
func TestADeniedRepositoryMintsNoToken(t *testing.T) {
	o := newOrigin(t)
	bundle, head := bundleFor(t, o, 1)
	iss := &fakeIssuer{}
	b := newBroker(t, o, "http://127.0.0.1:1", iss, nil, denyAll{})

	_, err := b.Publish(context.Background(), "sess-1", Request{
		Repository: "owner/repo", Operation: OpPushRef,
		RemoteRef: "refs/heads/feat/x", Base: o.base, Head: head, Bundle: bundle,
	})
	if !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("err = %v, want ErrNotAllowed", err)
	}
	if iss.issued() != 0 {
		t.Fatalf("issuances = %d, want none for a refused repository", iss.issued())
	}
}

// Everything cheap that can refuse a request runs before issuance, so these
// cost no credential either.
func TestRefusalsThatCostNoIssuance(t *testing.T) {
	o := newOrigin(t)
	bundle, head := bundleFor(t, o, 1)
	good := Request{
		Repository: "owner/repo", Operation: OpPushRef,
		RemoteRef: "refs/heads/feat/x", Base: o.base, Head: head, Bundle: bundle,
	}
	cases := []struct {
		name string
		want error
		edit func(*Request)
	}{
		{"an operation outside the closed set", ErrUnsupportedOperation,
			func(r *Request) { r.Operation = "delete_everything" }},
		{"a repository that is not owner/name", ErrInvalidRequest,
			func(r *Request) { r.Repository = "../../etc/passwd" }},
		{"a ref outside refs/heads", ErrInvalidRequest,
			func(r *Request) { r.RemoteRef = "refs/tags/v1" }},
		{"a short head", ErrInvalidRequest,
			func(r *Request) { r.Head = head[:7] }},
		{"a short base", ErrInvalidRequest,
			func(r *Request) { r.Base = o.base[:7] }},
		{"no bundle at all", ErrInvalidRequest,
			func(r *Request) { r.Bundle = nil }},
		{"a bundle over the cap", ErrInvalidRequest,
			func(r *Request) { r.Bundle = make([]byte, MaxBundleBytes+1) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			iss := &fakeIssuer{}
			b := newBroker(t, o, "http://127.0.0.1:1", iss, nil, allowAll{})
			req := good
			c.edit(&req)
			if _, err := b.Publish(context.Background(), "sess-1", req); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if iss.issued() != 0 {
				t.Fatalf("issuances = %d, want none", iss.issued())
			}
		})
	}
	// A caller with no session identity is refused for the same reason: there
	// is nobody to authorize.
	iss := &fakeIssuer{}
	b := newBroker(t, o, "http://127.0.0.1:1", iss, nil, allowAll{})
	if _, err := b.Publish(context.Background(), "   ", good); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("err = %v, want ErrInvalidRequest for an unknown session", err)
	}
	if iss.issued() != 0 {
		t.Fatal("an unidentified caller caused an issuance")
	}
}

// The approved head is what gets published, or nothing does.
func TestABundleThatIsNotWhatWasApprovedIsRefused(t *testing.T) {
	o := newOrigin(t)
	bundle, head := bundleFor(t, o, 2)
	other, _ := bundleFor(t, o, 1) // a different series over the same base

	cases := []struct {
		name  string
		edit  func(*Request)
		check func(*testing.T, Result, error)
	}{
		{
			"a head the bundle does not carry",
			func(r *Request) { r.Head = strings.Repeat("a", 40) },
			nil,
		},
		{
			"a bundle that is some other series",
			func(r *Request) { r.Bundle = other },
			nil,
		},
		{
			"a base the repository does not have",
			func(r *Request) { r.Base = strings.Repeat("b", 40) },
			nil,
		},
		{
			"a bundle that is not a bundle",
			func(r *Request) { r.Bundle = []byte("# v2 git bundle\nnot really\n") },
			nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			iss, rev := &fakeIssuer{}, &fakeRevoker{}
			b := newBroker(t, o, "http://127.0.0.1:1", iss, rev, allowAll{})
			req := Request{
				Repository: "owner/repo", Operation: OpPushRef,
				RemoteRef: "refs/heads/feat/x", Base: o.base, Head: head, Bundle: bundle,
			}
			c.edit(&req)
			out, err := b.Publish(context.Background(), "sess-1", req)
			if err == nil {
				t.Fatal("want a refusal")
			}
			if out.Pushed {
				t.Fatal("a refused request reported a push")
			}
			// Nothing reached the remote.
			if _, lsErr := b.git(context.Background(), o.dir, nil, "rev-parse", "refs/heads/feat/x"); lsErr == nil {
				t.Fatal("the ref exists on the remote after a refusal")
			}
			// And the credential it had to mint to read the base is disposed of.
			if !out.TokenRevoked || !out.WorkspaceCleaned {
				t.Fatalf("result = %+v, want the token revoked and the workspace cleaned", out)
			}
			if rev.count() != 1 {
				t.Fatalf("revocations = %d, want 1", rev.count())
			}
		})
	}
}

// A push to the remote's default branch would bypass review entirely. It is
// refused before the bundle is even imported.
func TestTheDefaultBranchCannotBePublished(t *testing.T) {
	o := newOrigin(t)
	bundle, head := bundleFor(t, o, 1)
	iss, rev := &fakeIssuer{}, &fakeRevoker{}
	b := newBroker(t, o, "http://127.0.0.1:1", iss, rev, allowAll{})

	out, err := b.Publish(context.Background(), "sess-1", Request{
		Repository: "owner/repo", Operation: OpPushRef,
		RemoteRef: o.defaultRef, Base: o.base, Head: head, Bundle: bundle,
	})
	if !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("err = %v, want ErrNotAllowed", err)
	}
	if got := git(t, o.dir, "rev-parse", o.defaultRef); got != o.base {
		t.Fatal("the default branch moved")
	}
	if !out.TokenRevoked || !out.WorkspaceCleaned {
		t.Fatalf("result = %+v, want disposal to have happened", out)
	}
}

// Disposal is not the caller's to cancel: a cancelled request still revokes its
// token and removes its workspace.
func TestDisposalSurvivesCancellation(t *testing.T) {
	o := newOrigin(t)
	bundle, head := bundleFor(t, o, 1)
	runDir := t.TempDir()
	iss, rev := &fakeIssuer{}, &fakeRevoker{}
	b, err := New(iss, allowAll{},
		WithEndpoints(o.url, "http://127.0.0.1:1"), WithRunDir(runDir), WithRevoker(rev),
		WithClock(fixtureClock()))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already done before the first remote call

	out, perr := b.Publish(ctx, "sess-1", Request{
		Repository: "owner/repo", Operation: OpPushRef,
		RemoteRef: "refs/heads/feat/x", Base: o.base, Head: head, Bundle: bundle,
	})
	if perr == nil {
		t.Fatal("want a failure on a cancelled context")
	}
	if rev.count() != 1 {
		t.Fatalf("revocations = %d, want 1 even though the request was cancelled", rev.count())
	}
	if !out.TokenRevoked || !out.WorkspaceCleaned {
		t.Fatalf("result = %+v, want the token revoked and the workspace cleaned", out)
	}
	entries, rerr := os.ReadDir(runDir)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if len(entries) != 0 {
		t.Fatalf("run dir still holds %d entries after cancellation", len(entries))
	}
}

// An issuer that cannot mint is reported as such, and nothing is left behind.
func TestAnUnavailableIssuerIsReportedNotRetried(t *testing.T) {
	o := newOrigin(t)
	bundle, head := bundleFor(t, o, 1)
	iss := &fakeIssuer{token: " "} // whitespace is not a token
	iss.token = ""
	iss.err = errors.New("no GitHub App configured")
	b := newBroker(t, o, "http://127.0.0.1:1", iss, nil, allowAll{})

	if _, err := b.Publish(context.Background(), "sess-1", Request{
		Repository: "owner/repo", Operation: OpPushRef,
		RemoteRef: "refs/heads/feat/x", Base: o.base, Head: head, Bundle: bundle,
	}); err == nil {
		t.Fatal("want the issuer's failure to surface")
	}
	if iss.issued() != 1 {
		t.Fatalf("issuance attempts = %d, want exactly 1 — a failed mint is not retried", iss.issued())
	}
}
