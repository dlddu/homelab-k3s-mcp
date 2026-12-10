package githubpublish

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// workspace is one request's trusted area: a bare repository that the session's
// bundle is imported into, plus the credential files git reads. It is created
// 0700 and removed when the request ends, including on cancellation.
type workspace struct {
	dir     string
	repoDir string
	// credPath and helperPath are empty until a credential is materialised.
	credPath   string
	helperPath string
}

func (b *Broker) newWorkspace() (*workspace, error) {
	dir, err := os.MkdirTemp(b.runDir, "githubpublish-")
	if err != nil {
		return nil, fmt.Errorf("githubpublish: workspace: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("githubpublish: workspace mode: %w", err)
	}
	return &workspace{dir: dir, repoDir: filepath.Join(dir, "trusted.git")}, nil
}

// remove is safe to call more than once and reports whether the directory is
// gone. The caller runs it under a context detached from the request's, so a
// cancelled or timed-out publish still cleans up.
func (w *workspace) remove() bool {
	if w == nil || w.dir == "" {
		return true
	}
	return os.RemoveAll(w.dir) == nil
}

// initTrusted creates the bare repository. It runs before any remote call,
// because reading the remote's default branch already needs a repository to run
// from, and that check must happen before anything is imported.
func (b *Broker) initTrusted(ctx context.Context, w *workspace) error {
	if _, err := b.git(ctx, w.dir, nil, "init", "--bare", "--quiet", w.repoDir); err != nil {
		return fmt.Errorf("githubpublish: init trusted repo: %w", err)
	}
	return nil
}

// git runs one git command in an environment that cannot pick up ambient
// credentials, prompts, configuration or redirects.
//
// The returned error carries git's own stderr, which is why callers that touch
// a remote wrap it rather than surfacing it: a remote's response body is not
// something this package hands back.
func (b *Broker) git(ctx context.Context, dir string, extraConfig []string, args ...string) (string, error) {
	full := make([]string, 0, len(extraConfig)*2+len(args))
	for _, c := range extraConfig {
		full = append(full, "-c", c)
	}
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dir,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=githubpublish",
		"GIT_AUTHOR_EMAIL=githubpublish@invalid",
		"GIT_COMMITTER_NAME=githubpublish",
		"GIT_COMMITTER_EMAIL=githubpublish@invalid",
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("git %s: %w: %s",
			args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// hardenedRemote is the git configuration every authenticated remote call runs
// with: no redirect may move the request to another host or path, and the
// credential helper is told the full path so it can refuse to answer for any
// repository but this one.
func (b *Broker) hardenedRemote(w *workspace) []string {
	return []string{
		"http.followRedirects=false",
		"credential.useHttpPath=true",
		// The leading '!' is git's documented form for "run this as a shell
		// command". Without it a quoted value is read as a helper *name* and
		// git looks for git-credential-<that>, which is not what we wrote.
		"credential.helper=!" + shellQuote(w.helperPath),
	}
}

// seedAndImport prepares the trusted repository and proves the bundle is
// exactly what the call said it is.
//
// Order matters, and each step exists because the next one cannot be trusted
// without it:
//
//  1. fetch the approved base from the fixed remote. A thin bundle carries only
//     base..head, so without the prerequisite object present neither
//     `git bundle verify` nor the import can succeed — and seeding from the
//     real remote is also what proves the base is a commit that repository
//     actually has.
//  2. `git bundle verify`, now that the prerequisite is present, so this is the
//     real check rather than a parse of its failure text.
//  3. import exactly the one approved head, by SHA, into one ref of ours. A
//     second ref in the bundle cannot ride along because nothing else is
//     fetched.
//  4. confirm the approved base is an ancestor of the approved head, so the
//     series really is built on what was reviewed.
func (b *Broker) seedAndImport(ctx context.Context, w *workspace, repo string, req Request) (int, error) {
	bundlePath := filepath.Join(w.dir, "session.bundle")
	if err := os.WriteFile(bundlePath, req.Bundle, 0o600); err != nil {
		return 0, fmt.Errorf("githubpublish: store bundle: %w", err)
	}

	remote := b.remoteURL(repo)
	if _, err := b.git(ctx, w.repoDir, b.hardenedRemote(w),
		"fetch", "--quiet", "--no-tags", remote, req.Base); err != nil {
		// The remote's text is not relayed: a caller learns the base could not
		// be fetched, not whatever the server chose to say.
		return 0, fmt.Errorf("%w: the approved base %s is not fetchable from that repository",
			ErrBundleMismatch, req.Base)
	}
	if _, err := b.git(ctx, w.repoDir, nil, "cat-file", "-e", req.Base+"^{commit}"); err != nil {
		return 0, fmt.Errorf("%w: the approved base is not a commit of that repository", ErrBundleMismatch)
	}

	verify, err := b.git(ctx, w.repoDir, nil, "bundle", "verify", bundlePath)
	if err != nil {
		return 0, fmt.Errorf("%w: bundle does not verify against the approved base", ErrBundleMismatch)
	}
	heads := bundleHeads(verify)
	if len(heads) != 1 {
		return 0, fmt.Errorf("%w: bundle carries %d refs, want exactly one", ErrBundleMismatch, len(heads))
	}
	if heads[0] != req.Head {
		return 0, fmt.Errorf("%w: bundle tip is not the approved head", ErrBundleMismatch)
	}

	if _, err := b.git(ctx, w.repoDir, nil,
		"fetch", "--quiet", "--no-tags", bundlePath, req.Head+":refs/publish/head"); err != nil {
		return 0, fmt.Errorf("githubpublish: import bundle: %w", err)
	}
	tip, err := b.git(ctx, w.repoDir, nil, "rev-parse", "refs/publish/head^{commit}")
	if err != nil || strings.TrimSpace(tip) != req.Head {
		return 0, fmt.Errorf("%w: the imported tip is not the approved head", ErrBundleMismatch)
	}
	if _, err := b.git(ctx, w.repoDir, nil,
		"merge-base", "--is-ancestor", req.Base, req.Head); err != nil {
		return 0, fmt.Errorf("%w: the approved base is not an ancestor of the approved head", ErrBundleMismatch)
	}

	count, cerr := b.git(ctx, w.repoDir, nil, "rev-list", "--count", req.Head, "--not", req.Base)
	commits := 0
	if cerr == nil {
		commits, _ = strconv.Atoi(strings.TrimSpace(count))
	}
	if commits == 0 {
		return 0, fmt.Errorf("%w: the bundle adds no commit over the approved base", ErrBundleMismatch)
	}
	return commits, nil
}

// bundleHeads reads the object names `git bundle verify` reports as contained.
// Its output lists the contained refs after a header line naming each; only
// full object names at the start of a line are taken, and the prerequisite
// section is excluded by `verify` having already succeeded.
func bundleHeads(verify string) []string {
	var heads []string
	inContains := false
	for _, line := range strings.Split(verify, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.Contains(trimmed, "contains this ref"), strings.Contains(trimmed, "contains these refs"):
			inContains = true
			continue
		case strings.Contains(trimmed, "requires th"):
			inContains = false
			continue
		case strings.Contains(trimmed, "hash algorithm"), trimmed == "":
			continue
		}
		if !inContains {
			continue
		}
		if f := strings.Fields(trimmed); len(f) >= 1 && shaPattern.MatchString(f[0]) {
			heads = append(heads, f[0])
		}
	}
	return heads
}

// defaultBranchRef asks the remote which ref HEAD points at, so a publish can
// be refused before it touches it. A push to the default branch would bypass
// review entirely, which is the one thing this tool must never be able to do.
func (b *Broker) defaultBranchRef(ctx context.Context, w *workspace, repo string) (string, error) {
	out, err := b.git(ctx, w.repoDir, b.hardenedRemote(w),
		"ls-remote", "--symref", b.remoteURL(repo), "HEAD")
	if err != nil {
		return "", fmt.Errorf("githubpublish: could not read the remote's default branch")
	}
	for _, line := range strings.Split(out, "\n") {
		// "ref: refs/heads/main\tHEAD"
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "ref:"); ok {
			if f := strings.Fields(rest); len(f) >= 1 {
				return f[0], nil
			}
		}
	}
	return "", fmt.Errorf("githubpublish: the remote named no default branch")
}

func (b *Broker) remoteURL(repo string) string { return b.gitRemoteBase + repo + ".git" }

// shellQuote makes a path safe inside the one-line shell snippet git expands
// for credential.helper. These paths are ours, but a quoting bug in a
// credential path is not one to discover in production.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
