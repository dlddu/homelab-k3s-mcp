package githubpublish

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The token in these tests is a fixture string. Nothing here reaches GitHub:
// the remote is a local git HTTP server and the API is a local mock, so what is
// exercised is this package's own behaviour at the boundary it owns.
const fixtureToken = "fixture-not-a-real-token-0000"

// fixtureNow is the clock every test runs against, so expiry behaviour is
// decided by the fixture rather than by the day the suite runs.
var fixtureNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func fixtureClock() func() time.Time { return func() time.Time { return fixtureNow } }

// ---- doubles ---------------------------------------------------------------

type fakeIssuer struct {
	mu    sync.Mutex
	calls []struct {
		repos []string
		perms map[string]any
	}
	token string
	err   error
	// expiresAt, when set, is the expiry the fixture reports. Left zero it is
	// fixtureNow plus an hour, so the suite never depends on the date it runs.
	expiresAt time.Time
	// noExpiry makes the fixture report no expiry at all — distinct from
	// leaving expiresAt zero, which means "use the default".
	noExpiry bool
}

func (f *fakeIssuer) IssueInstallationToken(_ context.Context, repos []string, perms map[string]any) (Token, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, struct {
		repos []string
		perms map[string]any
	}{repos, perms})
	if f.err != nil {
		return Token{}, f.err
	}
	tok := f.token
	if tok == "" {
		tok = fixtureToken
	}
	if f.noExpiry {
		return Token{Value: tok}, nil
	}
	if !f.expiresAt.IsZero() {
		return Token{Value: tok, ExpiresAt: f.expiresAt}, nil
	}
	return Token{Value: tok, ExpiresAt: fixtureNow.Add(time.Hour)}, nil
}

func (f *fakeIssuer) issued() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeRevoker struct {
	mu sync.Mutex
	n  int
}

func (f *fakeRevoker) RevokeInstallationToken(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	return nil
}

func (f *fakeRevoker) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

type allowAll struct{}

func (allowAll) MayPublish(context.Context, string, string, Operation) (bool, error) {
	return true, nil
}

type denyAll struct{}

func (denyAll) MayPublish(context.Context, string, string, Operation) (bool, error) {
	return false, nil
}

// ---- helpers ---------------------------------------------------------------

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@invalid",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// origin builds a bare repository with one commit on the default branch, served
// over authenticated HTTP by git-http-backend. It stands in for the GitHub
// remote, so the push path exercises a real credential exchange rather than a
// file copy.
type origin struct {
	url        string
	base       string // the commit on the default branch
	defaultRef string
	dir        string
	authSeen   *int32
	authTokens *[]string
}

func newOrigin(t *testing.T) *origin {
	t.Helper()
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	if err := os.MkdirAll(seed, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, seed, "init", "--quiet", "--initial-branch=main", ".")
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, seed, "add", "README.md")
	git(t, seed, "commit", "--quiet", "-m", "base")
	base := git(t, seed, "rev-parse", "HEAD")

	bare := filepath.Join(root, "owner", "repo.git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, root, "clone", "--quiet", "--bare", seed, bare)
	// Pushing into a non-bare-checked-out ref needs this; the remote is bare so
	// it is only belt and braces.
	git(t, bare, "config", "http.receivepack", "true")

	var tokens []string
	var seen int32
	o := &origin{base: base, defaultRef: "refs/heads/main", dir: bare, authSeen: &seen, authTokens: &tokens}

	backend, err := exec.LookPath("git-http-backend")
	if err != nil {
		for _, c := range []string{
			"/usr/lib/git-core/git-http-backend",
			"/usr/libexec/git-core/git-http-backend",
		} {
			if _, serr := os.Stat(c); serr == nil {
				backend, err = c, nil
				break
			}
		}
	}
	if err != nil || backend == "" {
		t.Skip("git-http-backend not available; the authenticated push path needs it")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "x-access-token" || pass != fixtureToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		seen++
		tokens = append(tokens, pass)
		(&cgi.Handler{
			Path: backend,
			Env: []string{
				"GIT_PROJECT_ROOT=" + filepath.Dir(filepath.Dir(bare)),
				"GIT_HTTP_EXPORT_ALL=1",
			},
		}).ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	o.url = srv.URL + "/"
	return o
}

// bundleFor makes a thin bundle carrying base..head and returns it with the
// head SHA, exactly as a session would produce it.
func bundleFor(t *testing.T, o *origin, commits int) ([]byte, string) {
	t.Helper()
	work := t.TempDir()
	git(t, work, "clone", "--quiet", o.dir, "w")
	wd := filepath.Join(work, "w")
	git(t, wd, "checkout", "--quiet", "-b", "feat/x")
	for i := 0; i < commits; i++ {
		name := filepath.Join(wd, "f"+string(rune('a'+i)))
		if err := os.WriteFile(name, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git(t, wd, "add", ".")
		git(t, wd, "commit", "--quiet", "-m", "change")
	}
	head := git(t, wd, "rev-parse", "HEAD")
	out := filepath.Join(work, "b.bundle")
	git(t, wd, "bundle", "create", out, o.base+"..feat/x")
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return raw, head
}

func newBroker(t *testing.T, o *origin, apiBase string, iss Issuer, rev Revoker, auth Authorizer) *Broker {
	t.Helper()
	opts := []Option{WithEndpoints(o.url, apiBase), WithRunDir(t.TempDir()), WithClock(fixtureClock())}
	if rev != nil {
		opts = append(opts, WithRevoker(rev))
	}
	b, err := New(iss, auth, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ---- the success path ------------------------------------------------------

// A push lands the approved commit on the approved ref, and nothing else moves.
func TestPushPublishesTheApprovedHeadAndNothingElse(t *testing.T) {
	o := newOrigin(t)
	bundle, head := bundleFor(t, o, 2)
	iss, rev := &fakeIssuer{}, &fakeRevoker{}
	b := newBroker(t, o, "http://127.0.0.1:1", iss, rev, allowAll{})

	out, err := b.Publish(context.Background(), "sess-1", Request{
		Repository: "owner/repo", Operation: OpPushRef,
		RemoteRef: "refs/heads/feat/x", Base: o.base, Head: head, Bundle: bundle,
	})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}

	// The real remote now has that ref at exactly that commit — read with git,
	// not from the broker's own answer.
	got := git(t, o.dir, "rev-parse", "refs/heads/feat/x")
	if got != head {
		t.Fatalf("remote ref = %s, want the approved head %s", got, head)
	}
	if o.base != git(t, o.dir, "rev-parse", o.defaultRef) {
		t.Fatal("the default branch moved; a publish must never touch it")
	}
	if !out.Pushed || out.Head != head || out.BundleCommits != 2 {
		t.Fatalf("result = %+v, want pushed with 2 commits at the approved head", out)
	}
	if *o.authSeen == 0 {
		t.Fatal("the remote was never asked for credentials; the push did not authenticate")
	}
	for _, tok := range *o.authTokens {
		if tok != fixtureToken {
			t.Fatalf("the remote saw an unexpected credential")
		}
	}

	// Minimal permission, one repository, one issuance.
	if iss.issued() != 1 {
		t.Fatalf("issuances = %d, want exactly 1", iss.issued())
	}
	if got := iss.calls[0].repos; len(got) != 1 || got[0] != "repo" {
		t.Fatalf("token repositories = %v, want just the one repository", got)
	}
	if got := iss.calls[0].perms; len(got) != 1 || got["contents"] != "write" {
		t.Fatalf("token permissions = %v, want only contents=write", got)
	}

	// Disposal.
	if rev.count() != 1 {
		t.Fatalf("revocations = %d, want 1", rev.count())
	}
	if !out.TokenRevoked || !out.WorkspaceCleaned {
		t.Fatalf("result = %+v, want the token revoked and the workspace cleaned", out)
	}
	if blob, _ := json.Marshal(out); strings.Contains(string(blob), fixtureToken) {
		t.Fatal("the result carries the credential")
	}
}

// Nothing of the credential survives the call, and no temporary directory is
// left behind.
func TestTheCredentialLeavesNoTraceOnDisk(t *testing.T) {
	o := newOrigin(t)
	bundle, head := bundleFor(t, o, 1)
	runDir := t.TempDir()
	iss := &fakeIssuer{}
	b, err := New(iss, allowAll{}, WithEndpoints(o.url, "http://127.0.0.1:1"),
		WithRunDir(runDir), WithClock(fixtureClock()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Publish(context.Background(), "sess-1", Request{
		Repository: "owner/repo", Operation: OpPushRef,
		RemoteRef: "refs/heads/feat/x", Base: o.base, Head: head, Bundle: bundle,
	}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	entries, err := os.ReadDir(runDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("run dir still holds %d entries, want none", len(entries))
	}
}
