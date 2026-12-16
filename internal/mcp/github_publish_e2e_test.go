package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/githubpublish"
	"github.com/dlddu/homelab-k3s-mcp/internal/toolscope"
)

// End to end through the real tools/call dispatch: the real broker, a mock
// issuer, an isolated git remote and a mock pull request API. Nothing here
// reaches GitHub and no real credential exists — the token is a fixture string
// the isolated remote is told to expect.
//
// What these tests are for is the seam the unit tests cannot see: that the
// declared tool, the dispatcher, the caps and the broker agree, and that a
// payload the size of the artefacts actually waiting to be published survives
// the whole path.

const e2eToken = "e2e-fixture-not-a-real-token"

// e2eRemote is an isolated authenticated git remote plus the pull request API,
// standing in for GitHub.
type e2eRemote struct {
	gitBase string
	apiBase string
	bare    string
	base    string
	prs     int
	openPR  map[string]map[string]any
	refSHA  map[string]string
}

func newE2ERemote(t *testing.T) *e2eRemote {
	t.Helper()
	backend := gitHTTPBackend(t)
	root := t.TempDir()
	seed := filepath.Join(root, "seed")
	mustMkdir(t, seed)
	runGit(t, seed, "init", "--quiet", "--initial-branch=main", ".")
	mustWrite(t, filepath.Join(seed, "README.md"), "base\n")
	runGit(t, seed, "add", "README.md")
	runGit(t, seed, "commit", "--quiet", "-m", "base")
	base := runGit(t, seed, "rev-parse", "HEAD")

	bare := filepath.Join(root, "dlddu", "pocket-aide.git")
	mustMkdir(t, filepath.Dir(bare))
	runGit(t, root, "clone", "--quiet", "--bare", seed, bare)
	// git-http-backend refuses receive-pack unless the repository opts in.
	runGit(t, bare, "config", "http.receivepack", "true")

	r := &e2eRemote{bare: bare, base: base,
		openPR: map[string]map[string]any{}, refSHA: map[string]string{}}

	gitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		user, pass, ok := req.BasicAuth()
		if !ok || user != "x-access-token" || pass != e2eToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		serveGitHTTP(backend, filepath.Dir(filepath.Dir(bare))).ServeHTTP(w, req)
	}))
	t.Cleanup(gitSrv.Close)
	r.gitBase = gitSrv.URL + "/"

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer "+e2eToken {
			http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
			return
		}
		switch {
		case strings.Contains(req.URL.Path, "/git/ref/heads/"):
			branch := req.URL.Path[strings.Index(req.URL.Path, "/heads/")+len("/heads/"):]
			// The refs API answers from the real bare repo, so the pull request
			// is bound to what the push actually did.
			sha, err := gitQuiet(r.bare, "rev-parse", "refs/heads/"+branch)
			if err != nil {
				http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"object": map[string]any{"sha": strings.TrimSpace(sha)}})
		case req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/pulls"):
			head := req.URL.Query().Get("head")
			if pr, ok := r.openPR[head]; ok {
				_ = json.NewEncoder(w).Encode([]map[string]any{pr})
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/pulls"):
			var body map[string]any
			_ = json.NewDecoder(req.Body).Decode(&body)
			branch, _ := body["head"].(string)
			sha, _ := gitQuiet(r.bare, "rev-parse", "refs/heads/"+branch)
			r.prs++
			pr := map[string]any{
				"number":   1000 + r.prs,
				"html_url": fmt.Sprintf("https://example.invalid/pr/%d", 1000+r.prs),
				"base":     map[string]any{"ref": body["base"]},
				"head":     map[string]any{"ref": branch, "sha": strings.TrimSpace(sha)},
			}
			r.openPR["dlddu:"+branch] = pr
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(pr)
		default:
			http.Error(w, `{"message":"unexpected"}`, http.StatusTeapot)
		}
	}))
	t.Cleanup(apiSrv.Close)
	r.apiBase = apiSrv.URL
	return r
}

// e2eIssuer is the mock issuer: it records what it was asked for and hands back
// the fixture token the isolated remote expects.
type e2eIssuer struct {
	calls []map[string]any
	fail  bool
}

func (i *e2eIssuer) IssueInstallationToken(_ context.Context, repos []string, perms map[string]any) (githubpublish.Token, error) {
	i.calls = append(i.calls, map[string]any{"repos": repos, "perms": perms})
	if i.fail {
		return githubpublish.Token{}, fmt.Errorf("no app configured")
	}
	return githubpublish.Token{Value: e2eToken, ExpiresAt: e2eNow().Add(time.Hour)}, nil
}

func e2eHandler(t *testing.T, r *e2eRemote, iss githubpublish.Issuer) *Handler {
	t.Helper()
	broker, err := githubpublish.New(iss, CapsAuthorizer{},
		githubpublish.WithEndpoints(r.gitBase, r.apiBase),
		githubpublish.WithRunDir(t.TempDir()),
		githubpublish.WithClock(e2eNow))
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(nil, nil, nil, nil, nil, nil, WithPublisher(broker))
}

// e2eCtx is a caller the deployment has capped to this one repository — the
// same cap that bounds github_app_installation_token.
func e2eCtx(repo string, perms map[string]string) context.Context {
	ctx := withSessionID(context.Background(), "sess-e2e")
	cap := &toolscope.TokenCap{}
	setTokenCap(cap, repo, perms)
	return toolscope.WithTokenCaps(ctx, []*toolscope.TokenCap{cap})
}

// A push and then its pull request, both through tools/call, then the same
// pull request request again — which must report the one already open.
func TestToolsCallPushesThenOpensThePullRequestAndThenReusesIt(t *testing.T) {
	r := newE2ERemote(t)
	iss := &e2eIssuer{}
	h := e2eHandler(t, r, iss)
	ctx := e2eCtx("pocket-aide", map[string]string{"contents": "write", "pull_requests": "write"})

	bundle, head := e2eBundle(t, r, 2)
	pushArgs := map[string]any{
		"repository": "dlddu/pocket-aide", "operation": "push_ref",
		"remote_ref": "refs/heads/feat/published", "base": r.base, "head": head,
		"bundle_base64": base64.StdEncoding.EncodeToString(bundle),
	}
	out := callPublish(t, h, ctx, pushArgs)
	if out["pushed"] != true || out["head"] != head {
		t.Fatalf("push result = %v", out)
	}
	// Read the remote with git rather than trusting the answer.
	if got := runGit(t, r.bare, "rev-parse", "refs/heads/feat/published"); got != head {
		t.Fatalf("remote ref = %s, want %s", got, head)
	}

	prArgs := map[string]any{
		"repository": "dlddu/pocket-aide", "operation": "create_pull_request",
		"pull_base": "main", "pull_head": "feat/published", "head": head,
		"title": "published through the broker", "body": "no credential left the server",
	}
	first := callPublish(t, h, ctx, prArgs)
	if first["pull_request_created"] != true {
		t.Fatalf("first pull request should be a creation: %v", first)
	}
	second := callPublish(t, h, ctx, prArgs)
	if second["pull_request_created"] == true {
		t.Fatalf("the second call opened a duplicate: %v", second)
	}
	if first["pull_request_number"] != second["pull_request_number"] {
		t.Fatalf("reuse reported a different pull request: %v vs %v", first, second)
	}
	if r.prs != 1 {
		t.Fatalf("pull requests created on the remote = %d, want 1", r.prs)
	}

	// Three issuances, each for this one repository with only what the
	// operation needs — and never contents:write for the pull request.
	if len(iss.calls) != 3 {
		t.Fatalf("issuances = %d, want 3", len(iss.calls))
	}
	for n, c := range iss.calls {
		repos := c["repos"].([]string)
		if len(repos) != 1 || repos[0] != "pocket-aide" {
			t.Fatalf("issuance %d scoped to %v", n, repos)
		}
	}
	if iss.calls[1]["perms"].(map[string]any)["contents"] != "read" {
		t.Fatalf("the pull request minted %v, want contents=read", iss.calls[1]["perms"])
	}
	// Nothing credential-shaped came back.
	blob, _ := json.Marshal([]any{out, first, second})
	if strings.Contains(string(blob), e2eToken) {
		t.Fatal("a result carried the token")
	}
}

// A caller whose caps do not admit the repository is refused, and the issuer is
// never called — so github_publish cannot be a way around not being allowed to
// mint a token for that repository.
func TestARefusedToolsCallNeverReachesTheIssuer(t *testing.T) {
	r := newE2ERemote(t)
	bundle, head := e2eBundle(t, r, 1)
	args := map[string]any{
		"repository": "dlddu/pocket-aide", "operation": "push_ref",
		"remote_ref": "refs/heads/feat/nope", "base": r.base, "head": head,
		"bundle_base64": base64.StdEncoding.EncodeToString(bundle),
	}

	for _, c := range []struct {
		name string
		ctx  context.Context
	}{
		{"a caller with no caps at all", withSessionID(context.Background(), "sess-e2e")},
		{"a caller capped to another repository", e2eCtx("some-other-repo", map[string]string{"contents": "write"})},
		{"a caller capped to read only", e2eCtx("pocket-aide", map[string]string{"contents": "read"})},
	} {
		t.Run(c.name, func(t *testing.T) {
			iss := &e2eIssuer{}
			h := e2eHandler(t, r, iss)
			res, rerr := h.toolsCall(c.ctx, toolsCallParams("github_publish", args))
			if rerr == nil && !isToolError(res) {
				t.Fatalf("want a refusal, got %v", res)
			}
			if len(iss.calls) != 0 {
				t.Fatalf("issuances = %d, want none for a refused caller", len(iss.calls))
			}
			if _, err := gitQuiet(r.bare, "rev-parse", "refs/heads/feat/nope"); err == nil {
				t.Fatal("the ref exists on the remote after a refusal")
			}
		})
	}
}

// The two artefacts actually waiting to be published are ~36 KB; base64 makes
// them ~48 KB of argument. This drives the real dispatcher with those exact
// bytes to show the transport and the approval boundary carry them.
//
// They are built on their own repositories' real bases, which this isolated
// remote does not have — so the expected outcome is a refusal at bundle
// verification, *after* transport, base64 decoding, the size cap and the caps
// check have all accepted them. A same-sized bundle that does match this remote
// is published in the same test, so "the size works" is not inferred from the
// refusal alone.
func TestTheRealPreservedBundlesCrossTheTransportAndApprovalBoundary(t *testing.T) {
	paths := map[string]string{
		"pocket-aide": "/session/state/workspace/patches/publication/pocket-aide-ac12-on-main.bundle",
		"k3s-mcp":     "/session/state/workspace/patches/publication/homelab-k3s-mcp-github-publish.bundle",
	}
	r := newE2ERemote(t)
	ctx := e2eCtx("pocket-aide", map[string]string{"contents": "write"})

	biggest := 0
	for name, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Skipf("preserved bundle %s is not present: %v", name, err)
		}
		if len(raw) > biggest {
			biggest = len(raw)
		}
		encoded := base64.StdEncoding.EncodeToString(raw)
		t.Logf("%s: %d bundle bytes, %d base64 bytes of argument", name, len(raw), len(encoded))

		iss := &e2eIssuer{}
		h := e2eHandler(t, r, iss)
		args := map[string]any{
			"repository": "dlddu/pocket-aide", "operation": "push_ref",
			"remote_ref": "refs/heads/feat/real", "base": strings.Repeat("0", 40),
			"head": strings.Repeat("1", 40), "bundle_base64": encoded,
		}
		res, rerr := h.toolsCall(ctx, toolsCallParams("github_publish", args))
		if rerr != nil {
			// A protocol error here would mean the payload itself was rejected —
			// exactly what this test exists to rule out.
			t.Fatalf("%s was rejected by the transport: %+v", name, rerr)
		}
		if !isToolError(res) {
			t.Fatalf("%s should be refused: its base is not in this remote", name)
		}
		if msg := toolErrorText(res); !strings.Contains(msg, "base") && !strings.Contains(msg, "bundle") {
			t.Fatalf("%s was refused for the wrong reason: %s", name, msg)
		}
		// The payload got far enough to need a credential, which is the proof
		// that transport, decoding, the cap and authorization all accepted it.
		if len(iss.calls) != 1 {
			t.Fatalf("%s: issuances = %d, want 1 — it did not reach the publish path", name, len(iss.calls))
		}
	}

	if biggest < 30<<10 {
		t.Fatalf("the preserved bundles are only %d bytes; this test is meant to cover the real ~36 KB ones", biggest)
	}

	// And a bundle of at least that size that *does* match this remote publishes
	// for real, so the size is shown to work on the success path too.
	bundle, head := e2eBundleAtLeast(t, r, biggest)
	iss := &e2eIssuer{}
	h := e2eHandler(t, r, iss)
	out := callPublish(t, h, ctx, map[string]any{
		"repository": "dlddu/pocket-aide", "operation": "push_ref",
		"remote_ref": "refs/heads/feat/bigenough", "base": r.base, "head": head,
		"bundle_base64": base64.StdEncoding.EncodeToString(bundle),
	})
	t.Logf("same-size matching bundle: %d bytes -> published", len(bundle))
	if out["pushed"] != true {
		t.Fatalf("a bundle of the real size did not publish: %v", out)
	}
	if got := runGit(t, r.bare, "rev-parse", "refs/heads/feat/bigenough"); got != head {
		t.Fatalf("remote ref = %s, want %s", got, head)
	}
}
