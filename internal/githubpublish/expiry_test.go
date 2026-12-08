package githubpublish

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// This tool publishes only with a credential whose lifetime it can see.
//
// The three bad cases — already expired, expiring exactly now, and no expiry
// stated at all — are one rule, and each is checked for the same three things:
// the publish is refused, **nothing reached the remote**, and the credential is
// still revoked and its workspace removed. A refusal that leaves a live token
// behind would be worse than the push it prevented.
func TestATokenWithoutAUsableLifetimeNeverReachesTheRemote(t *testing.T) {
	cases := []struct {
		name      string
		expiresAt time.Time
		noExpiry  bool
	}{
		{name: "already past its expiry", expiresAt: fixtureNow.Add(-time.Second)},
		{name: "expiring exactly now", expiresAt: fixtureNow},
		{name: "stating no expiry at all", noExpiry: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := newOrigin(t)
			bundle, head := bundleFor(t, o, 1)
			runDir := t.TempDir()
			iss := &fakeIssuer{expiresAt: c.expiresAt, noExpiry: c.noExpiry}
			rev := &fakeRevoker{}
			b, err := New(iss, allowAll{},
				WithEndpoints(o.url, "http://127.0.0.1:1"), WithRunDir(runDir),
				WithRevoker(rev), WithClock(fixtureClock()))
			if err != nil {
				t.Fatal(err)
			}

			out, perr := b.Publish(context.Background(), "sess-1", Request{
				Repository: "owner/repo", Operation: OpPushRef,
				RemoteRef: "refs/heads/feat/x", Base: o.base, Head: head, Bundle: bundle,
			})
			if !errors.Is(perr, ErrTokenExpired) {
				t.Fatalf("err = %v, want ErrTokenExpired", perr)
			}
			if out.Pushed {
				t.Fatal("result claims a push")
			}
			// Nothing on the remote, and the remote was never even asked for
			// credentials: the refusal happens before any network write.
			if _, lsErr := b.git(context.Background(), o.dir, nil, "rev-parse", "refs/heads/feat/x"); lsErr == nil {
				t.Fatal("the ref exists on the remote")
			}
			if *o.authSeen != 0 {
				t.Fatalf("the remote was contacted %d times; the refusal should precede it", *o.authSeen)
			}
			// Disposal happened anyway.
			if rev.count() != 1 || !out.TokenRevoked {
				t.Fatalf("revocations = %d, result = %+v, want it revoked regardless", rev.count(), out)
			}
			if !out.WorkspaceCleaned {
				t.Fatalf("result = %+v, want the workspace reported clean", out)
			}
			entries, rerr := os.ReadDir(runDir)
			if rerr != nil {
				t.Fatal(rerr)
			}
			if len(entries) != 0 {
				t.Fatalf("run dir holds %d entries, want none", len(entries))
			}
		})
	}
}

// The matching good case: a token with time left on it publishes. Without this
// the rule above could be satisfied by refusing everything.
func TestATokenWithTimeLeftPublishes(t *testing.T) {
	o := newOrigin(t)
	bundle, head := bundleFor(t, o, 1)
	iss := &fakeIssuer{expiresAt: fixtureNow.Add(time.Second)}
	b := newBroker(t, o, "http://127.0.0.1:1", iss, &fakeRevoker{}, allowAll{})

	out, err := b.Publish(context.Background(), "sess-1", Request{
		Repository: "owner/repo", Operation: OpPushRef,
		RemoteRef: "refs/heads/feat/x", Base: o.base, Head: head, Bundle: bundle,
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if !out.Pushed {
		t.Fatalf("result = %+v, want a push", out)
	}
	if got := git(t, o.dir, "rev-parse", "refs/heads/feat/x"); got != head {
		t.Fatalf("remote ref = %s, want %s", got, head)
	}
	if !out.TokenExpiresAt.Equal(fixtureNow.Add(time.Second)) {
		t.Fatalf("reported expiry = %v, want the issuer's", out.TokenExpiresAt)
	}
}

// A pull request is held to the same rule, and it too is refused before the
// first API call rather than after.
func TestThePullRequestPathAlsoRefusesALifetimelessToken(t *testing.T) {
	o := newOrigin(t)
	iss := &fakeIssuer{noExpiry: true}
	rev := &fakeRevoker{}
	b := newBroker(t, o, "http://127.0.0.1:1", iss, rev, allowAll{})

	out, err := b.Publish(context.Background(), "sess-1", Request{
		Repository: "owner/repo", Operation: OpCreatePullRequest,
		PullBase: "main", PullHead: "feat/x", Head: "0123456789abcdef0123456789abcdef01234567",
		Title: "t",
	})
	if !errors.Is(err, ErrTokenExpired) {
		t.Fatalf("err = %v, want ErrTokenExpired", err)
	}
	if out.PullRequestNumber != 0 {
		t.Fatal("a pull request was opened with a lifetimeless token")
	}
	if rev.count() != 1 || !out.TokenRevoked {
		t.Fatalf("revocations = %d, result = %+v, want it revoked", rev.count(), out)
	}
}
