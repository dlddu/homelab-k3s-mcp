package githubpublish

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// This package is the reason the runtime image needs more than a static
// binary, so the guard for that lives here rather than next to the Dockerfile.
//
// The push path runs `git`, and the credential reaches git through a helper
// git executes itself — a shell script. A runtime without git, without a
// shell, or with a temp directory mounted noexec would fail at the push with a
// message about the remote, which is the wrong place to learn about it.
func TestTheRuntimeImageProvidesWhatThePushPathNeeds(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Skipf("Dockerfile not readable from here: %v", err)
	}
	text := string(raw)

	runtimeBase := ""
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "AS runtime-base") {
			runtimeBase = strings.TrimSpace(line)
		}
	}
	if runtimeBase == "" {
		t.Fatal("no runtime-base stage found")
	}
	// distroless/static has neither git nor a shell, which is why the runtime
	// moved off it. If someone moves it back, this is where they find out.
	if strings.Contains(runtimeBase, "distroless/static") {
		t.Fatalf("runtime-base is %q, which has no git and no shell", runtimeBase)
	}
	for _, want := range []string{"git", "ca-certificates"} {
		if !strings.Contains(text, want) {
			t.Errorf("the runtime image does not install %s", want)
		}
	}
	// Non-root, at the uid the deploy manifests pin.
	if !strings.Contains(text, "USER nonroot:nonroot") {
		t.Error("the final USER is not nonroot")
	}
	if !strings.Contains(text, "65532") {
		t.Error("the runtime user is not the 65532 the deploy manifests pin")
	}
}

// And the property the image change exists to provide, checked against the
// actual run directory rather than a Dockerfile: a script written where this
// package writes its credential helper can be executed there.
//
// A noexec mount is the failure this catches — the helper would be unreadable
// to git and the push would report a remote problem instead.
func TestTheRunDirectoryCanExecuteAHelperScript(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "helper")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ok\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(script).CombinedOutput()
	if err != nil {
		t.Fatalf("a helper script could not be executed in %s: %v (%s)", dir, err, out)
	}
	if strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("helper output = %q", out)
	}
	// git itself must be on PATH for the same path to work.
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("git is not on PATH: %v", err)
	}
}
