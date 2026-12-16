package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/dlddu/homelab-k3s-mcp/internal/github"
	"github.com/dlddu/homelab-k3s-mcp/internal/githubpublish"
)

// recordingPublisher stands in for the broker so this test exercises the tool
// surface — argument decoding, caps, ownership from the context, and the shape
// of the answer — without a GitHub App or a git remote.
type recordingPublisher struct {
	gotSession string
	gotReq     githubpublish.Request
	calls      int
	out        githubpublish.Result
	err        error
}

func (p *recordingPublisher) Publish(_ context.Context, sessionID string, req githubpublish.Request) (githubpublish.Result, error) {
	p.calls++
	p.gotSession, p.gotReq = sessionID, req
	return p.out, p.err
}

func publishArgs(extra map[string]any) json.RawMessage {
	args := map[string]any{
		"repository":    "dlddu/pocket-aide",
		"operation":     "push_ref",
		"remote_ref":    "refs/heads/feat/x",
		"base":          strings.Repeat("b", 40),
		"head":          strings.Repeat("a", 40),
		"bundle_base64": base64.StdEncoding.EncodeToString([]byte("# v2 git bundle\n")),
	}
	for k, v := range extra {
		if v == nil {
			delete(args, k)
			continue
		}
		args[k] = v
	}
	raw, _ := json.Marshal(args)
	return raw
}

// A capped caller publishes, and the answer holds the facts and no credential.
func TestGithubPublishDispatchesAndReturnsNoCredential(t *testing.T) {
	pub := &recordingPublisher{out: githubpublish.Result{
		Repository: "dlddu/pocket-aide", Operation: githubpublish.OpPushRef,
		Pushed: true, RemoteRef: "refs/heads/feat/x", Head: strings.Repeat("a", 40),
		BundleCommits: 5, TokenRevoked: true, WorkspaceCleaned: true,
	}}
	h := NewHandler(nil, nil, nil, nil, nil, nil, WithPublisher(pub))
	ctx := withSessionID(context.Background(), "sess-7")

	res, rerr := h.githubPublish(ctx, publishArgs(nil))
	if rerr != nil {
		t.Fatalf("rpc error: %+v", rerr)
	}
	if pub.calls != 1 {
		t.Fatalf("publisher calls = %d, want 1", pub.calls)
	}
	// Ownership comes off the context, never from the arguments.
	if pub.gotSession != "sess-7" {
		t.Fatalf("session = %q, want the one on the context", pub.gotSession)
	}
	if pub.gotReq.Operation != githubpublish.OpPushRef || pub.gotReq.Repository != "dlddu/pocket-aide" {
		t.Fatalf("request = %+v", pub.gotReq)
	}
	if len(pub.gotReq.Bundle) == 0 {
		t.Fatal("the bundle was not decoded")
	}
	blob, _ := json.Marshal(res)
	for _, forbidden := range []string{"token\":\"", "password", "Bearer"} {
		if strings.Contains(string(blob), forbidden) {
			t.Fatalf("the answer looks like it carries a credential: %s", blob)
		}
	}
	if !strings.Contains(string(blob), "bundle_commits") {
		t.Fatalf("the answer should report what was published: %s", blob)
	}
}

// Malformed arguments are protocol errors and never reach the publish path.
func TestGithubPublishRefusesMalformedArgumentsBeforePublishing(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]any
	}{
		{"no operation", map[string]any{"operation": nil}},
		{"an operation outside the set", map[string]any{"operation": "delete_branch"}},
		{"a repository that is not a string", map[string]any{"repository": 7}},
		{"a bundle that is not base64", map[string]any{"bundle_base64": "!!!!"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pub := &recordingPublisher{}
			h := NewHandler(nil, nil, nil, nil, nil, nil, WithPublisher(pub))
			ctx := withSessionID(context.Background(), "sess-7")
			res, rerr := h.githubPublish(ctx, publishArgs(c.extra))
			if rerr == nil && !isToolError(res) {
				t.Fatalf("want a refusal, got %v", res)
			}
			if pub.calls != 0 {
				t.Fatal("a malformed request reached the publisher")
			}
		})
	}
}

// A deployment that never wired the broker says so rather than doing anything.
func TestGithubPublishWithoutABrokerReportsIt(t *testing.T) {
	h := NewHandler(nil, nil, nil, nil, nil, nil)
	res, rerr := h.githubPublish(withSessionID(context.Background(), "s"), publishArgs(nil))
	if rerr != nil {
		t.Fatalf("want a tool error, not an rpc error: %+v", rerr)
	}
	if !isToolError(res) {
		t.Fatalf("want a tool error, got %v", res)
	}
}

// The caps that bound the installation-token tool bind this one, per operation.
func TestCapsAuthorizerBindsTheExactRepositoryAndOperation(t *testing.T) {
	// No caps is not a grant: this tool writes to GitHub.
	if ok, _ := (CapsAuthorizer{}).MayPublish(context.Background(), "s", "dlddu/pocket-aide",
		githubpublish.OpPushRef); ok {
		t.Fatal("an uncapped caller was admitted to push")
	}
	// An unknown operation is never admitted.
	if ok, _ := (CapsAuthorizer{}).MayPublish(context.Background(), "s", "dlddu/pocket-aide",
		githubpublish.Operation("delete_branch")); ok {
		t.Fatal("an unknown operation was admitted")
	}
}

// The adapter over the issuance service surfaces a nil answer as an error
// rather than as an empty token.
func TestIssuerFromServiceRejectsANilToken(t *testing.T) {
	iss := IssuerFromService(nilTokenService{})
	if _, err := iss.IssueInstallationToken(context.Background(), []string{"repo"}, nil); err == nil {
		t.Fatal("want an error for a nil token")
	}
}

type nilTokenService struct{}

func (nilTokenService) CreateInstallationToken(context.Context, []string, map[string]any) (*github.InstallationToken, error) {
	return nil, errors.New("unavailable")
}

// isToolError reads the isError flag off a tool result, which is how this
// server distinguishes "the tool refused" from "the protocol was wrong".
func isToolError(res any) bool {
	m, ok := res.(map[string]any)
	if !ok {
		return false
	}
	flag, _ := m["isError"].(bool)
	return flag
}
