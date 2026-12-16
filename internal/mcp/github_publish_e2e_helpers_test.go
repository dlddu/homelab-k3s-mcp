package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dlddu/homelab-k3s-mcp/internal/toolscope"
)

// e2eNow is the clock the end-to-end broker runs against, so token lifetime
// behaviour is decided by the fixture rather than by the day the suite runs.
func e2eNow() time.Time { return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC) }

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// runGit runs git in a fixture repository and fails the test on error.
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitQuiet(dir, args...)
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(out)
}

// gitQuiet is runGit without the assertion, for the cases where a non-zero exit
// is the expected answer.
func gitQuiet(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@invalid",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0")
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return buf.String(), err
}

// gitHTTPBackend finds git's CGI backend, which is what makes the fixture
// remote a real authenticated git server rather than a file copy.
func gitHTTPBackend(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("git-http-backend"); err == nil {
		return p
	}
	for _, c := range []string{
		"/usr/lib/git-core/git-http-backend",
		"/usr/libexec/git-core/git-http-backend",
	} {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	t.Skip("git-http-backend not available; the authenticated push path needs it")
	return ""
}

func serveGitHTTP(backend, projectRoot string) http.Handler {
	return &cgi.Handler{
		Path: backend,
		Env:  []string{"GIT_PROJECT_ROOT=" + projectRoot, "GIT_HTTP_EXPORT_ALL=1"},
	}
}

// e2eBundle produces a thin bundle of base..head over the fixture remote,
// exactly as a session would: `git bundle create b.bundle <base>..<branch>`.
func e2eBundle(t *testing.T, r *e2eRemote, commits int) ([]byte, string) {
	t.Helper()
	return e2eBundleWith(t, r, commits, 0)
}

// e2eBundleAtLeast grows the content until the bundle is at least want bytes,
// so a test can exercise the size of a real artefact on the success path.
func e2eBundleAtLeast(t *testing.T, r *e2eRemote, want int) ([]byte, string) {
	t.Helper()
	for _, filler := range []int{0, 64 << 10, 256 << 10, 1 << 20} {
		raw, head := e2eBundleWith(t, r, 2, filler)
		if len(raw) >= want {
			return raw, head
		}
	}
	t.Fatalf("could not build a bundle of at least %d bytes", want)
	return nil, ""
}

func e2eBundleWith(t *testing.T, r *e2eRemote, commits, fillerBytes int) ([]byte, string) {
	t.Helper()
	work := t.TempDir()
	runGit(t, work, "clone", "--quiet", r.bare, "w")
	wd := filepath.Join(work, "w")
	branch := fmt.Sprintf("feat/src-%d-%d", commits, fillerBytes)
	runGit(t, wd, "checkout", "--quiet", "-b", branch)
	for i := 0; i < commits; i++ {
		// Incompressible content, so the bundle's size tracks what is asked for
		// rather than collapsing under zlib.
		body := fmt.Sprintf("change %d\n", i)
		if fillerBytes > 0 {
			body += randomish(fillerBytes, i)
		}
		mustWrite(t, filepath.Join(wd, fmt.Sprintf("f%d", i)), body)
		runGit(t, wd, "add", ".")
		runGit(t, wd, "commit", "--quiet", "-m", "change")
	}
	head := runGit(t, wd, "rev-parse", "HEAD")
	out := filepath.Join(work, "b.bundle")
	runGit(t, wd, "bundle", "create", out, r.base+".."+branch)
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return raw, head
}

// randomish is deterministic but does not compress, which is what the size
// assertions need. No crypto, no randomness: the same input gives the same
// bytes every run.
func randomish(n, seed int) string {
	var b strings.Builder
	b.Grow(n)
	x := uint32(seed*2654435761 + 1)
	for b.Len() < n {
		x = x*1664525 + 1013904223
		b.WriteByte(byte('a' + (x>>16)%26))
		b.WriteByte(byte('0' + (x>>8)%10))
	}
	return b.String()
}

// setTokenCap fills a cap the way a deployment would: this repository, these
// permissions, nothing else.
func setTokenCap(cap *toolscope.TokenCap, repo string, perms map[string]string) {
	cap.Repositories = []string{repo}
	cap.Permissions = perms
}

func toolsCallParams(name string, args map[string]any) json.RawMessage {
	raw, _ := json.Marshal(args)
	params, _ := json.Marshal(map[string]any{"name": name, "arguments": json.RawMessage(raw)})
	return params
}

// callPublish drives the real tools/call dispatch and returns the structured
// payload, failing the test on any refusal.
func callPublish(t *testing.T, h *Handler, ctx context.Context, args map[string]any) map[string]any {
	t.Helper()
	res, rerr := h.toolsCall(ctx, toolsCallParams("github_publish", args))
	if rerr != nil {
		t.Fatalf("rpc error: %+v", rerr)
	}
	if isToolError(res) {
		t.Fatalf("tool refused: %s", toolErrorText(res))
	}
	m, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("unexpected result shape %T", res)
	}
	payload, ok := m["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("no structuredContent in %v", m)
	}
	return payload
}

// toolErrorText pulls the human-readable text out of a tool error, so a test
// can assert *why* something was refused.
func toolErrorText(res any) string {
	m, ok := res.(map[string]any)
	if !ok {
		return ""
	}
	content, ok := m["content"].([]any)
	if !ok || len(content) == 0 {
		return ""
	}
	first, ok := content[0].(map[string]any)
	if !ok {
		return ""
	}
	text, _ := first["text"].(string)
	return text
}
