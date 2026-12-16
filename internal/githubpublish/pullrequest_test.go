package githubpublish

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mockGitHub serves only the three calls the pull request path makes, and
// records the credential it was shown so a test can prove the token travelled
// as a header rather than anywhere else.
type mockGitHub struct {
	branchSHA map[string]string
	open      []prView
	// createStatus overrides the response to a create; 0 means 201.
	createStatus int
	// onCreate, when set, runs before the create is answered — used to model a
	// concurrent create landing first.
	onCreate func()

	creates   int
	authSeen  []string
	nextPR    int
	lastBody  map[string]any
	redirects bool
}

func (m *mockGitHub) handler(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.authSeen = append(m.authSeen, r.Header.Get("Authorization"))
		if m.redirects {
			http.Redirect(w, r, "http://127.0.0.1:1/elsewhere", http.StatusMovedPermanently)
			return
		}
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/git/ref/heads/"):
			branch := r.URL.Path[strings.Index(r.URL.Path, "/heads/")+len("/heads/"):]
			sha, ok := m.branchSHA[branch]
			if !ok {
				http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"object": map[string]any{"sha": sha}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/pulls"):
			_ = json.NewEncoder(w).Encode(m.open)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/pulls"):
			if m.onCreate != nil {
				m.onCreate()
			}
			m.creates++
			_ = json.NewDecoder(r.Body).Decode(&m.lastBody)
			if m.createStatus != 0 {
				http.Error(w, `{"message":"A pull request already exists"}`, m.createStatus)
				return
			}
			m.nextPR++
			pr := prView{Number: 500 + m.nextPR, HTMLURL: "https://example.invalid/pr"}
			pr.Base.Ref = "main"
			pr.Head.Ref = "feat/x"
			pr.Head.SHA = m.branchSHA["feat/x"]
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(pr)
		default:
			http.Error(w, `{"message":"unexpected"}`, http.StatusTeapot)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func prRequest(head string) Request {
	return Request{
		Repository: "owner/repo", Operation: OpCreatePullRequest,
		PullBase: "main", PullHead: "feat/x", Head: head,
		Title: "a title", Body: "a body",
	}
}

// The happy path: one pull request, opened against the approved commit, with
// the token carried as a header and the narrowest permissions for the job.
func TestPullRequestIsOpenedAgainstTheApprovedHead(t *testing.T) {
	head := strings.Repeat("a", 39) + "1"
	gh := &mockGitHub{branchSHA: map[string]string{"feat/x": head, "main": strings.Repeat("c", 40)}}
	srv := gh.handler(t)
	o := newOrigin(t)
	iss, rev := &fakeIssuer{}, &fakeRevoker{}
	b := newBroker(t, o, srv.URL, iss, rev, allowAll{})

	out, err := b.Publish(context.Background(), "sess-1", prRequest(head))
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if !out.PullRequestCreated || out.PullRequestNumber == 0 {
		t.Fatalf("result = %+v, want a created pull request", out)
	}
	if gh.creates != 1 {
		t.Fatalf("creates = %d, want 1", gh.creates)
	}
	if got := gh.lastBody["head"]; got != "feat/x" {
		t.Fatalf("created head = %v, want the branch", got)
	}
	for _, a := range gh.authSeen {
		if a != "Bearer "+fixtureToken {
			t.Fatal("github was shown an unexpected credential")
		}
	}
	// contents:read for the refs API, pull_requests:write to open it. Not
	// contents:write — this operation changes no content.
	perms := iss.calls[0].perms
	if perms["contents"] != "read" || perms["pull_requests"] != "write" || len(perms) != 2 {
		t.Fatalf("permissions = %v, want contents=read + pull_requests=write", perms)
	}
	if !out.TokenRevoked || !out.WorkspaceCleaned {
		t.Fatalf("result = %+v, want disposal", out)
	}
	if blob, _ := json.Marshal(out); strings.Contains(string(blob), fixtureToken) {
		t.Fatal("the result carries the credential")
	}
}

// Asked twice, it reports the pull request that is already open rather than
// opening a second one — and says it did not create it.
func TestAnAlreadyOpenPullRequestIsReusedNotDuplicated(t *testing.T) {
	head := strings.Repeat("a", 39) + "1"
	existing := prView{Number: 777, HTMLURL: "https://example.invalid/777"}
	existing.Base.Ref = "main"
	existing.Head.Ref = "feat/x"
	existing.Head.SHA = head
	gh := &mockGitHub{
		branchSHA: map[string]string{"feat/x": head, "main": strings.Repeat("c", 40)},
		open:      []prView{existing},
	}
	srv := gh.handler(t)
	o := newOrigin(t)
	b := newBroker(t, o, srv.URL, &fakeIssuer{}, &fakeRevoker{}, allowAll{})

	out, err := b.Publish(context.Background(), "sess-1", prRequest(head))
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if out.PullRequestNumber != 777 || out.PullRequestCreated {
		t.Fatalf("result = %+v, want #777 reported as a reuse", out)
	}
	if gh.creates != 0 {
		t.Fatalf("creates = %d, want none — one was already open", gh.creates)
	}
}

// A branch that moved after review is refused at every point it could be
// noticed, and an open pull request at another commit is not reused.
func TestAPullRequestIsNotOpenedForACommitThatWasNotApproved(t *testing.T) {
	approved := strings.Repeat("a", 39) + "1"
	moved := strings.Repeat("d", 40)

	t.Run("the remote branch is at another commit", func(t *testing.T) {
		gh := &mockGitHub{branchSHA: map[string]string{"feat/x": moved, "main": strings.Repeat("c", 40)}}
		srv := gh.handler(t)
		b := newBroker(t, newOrigin(t), srv.URL, &fakeIssuer{}, &fakeRevoker{}, allowAll{})
		_, err := b.Publish(context.Background(), "sess-1", prRequest(approved))
		if !errors.Is(err, ErrBundleMismatch) {
			t.Fatalf("err = %v, want ErrBundleMismatch", err)
		}
		if gh.creates != 0 {
			t.Fatal("a pull request was opened for a branch that moved")
		}
	})

	t.Run("an open pull request sits at another commit", func(t *testing.T) {
		stale := prView{Number: 42, HTMLURL: "https://example.invalid/42"}
		stale.Base.Ref = "main"
		stale.Head.SHA = moved
		gh := &mockGitHub{
			branchSHA: map[string]string{"feat/x": approved, "main": strings.Repeat("c", 40)},
			open:      []prView{stale},
		}
		srv := gh.handler(t)
		b := newBroker(t, newOrigin(t), srv.URL, &fakeIssuer{}, &fakeRevoker{}, allowAll{})
		_, err := b.Publish(context.Background(), "sess-1", prRequest(approved))
		if !errors.Is(err, ErrBundleMismatch) {
			t.Fatalf("err = %v, want ErrBundleMismatch rather than reusing a different change", err)
		}
	})

	t.Run("a head that is not a full sha never reaches github", func(t *testing.T) {
		gh := &mockGitHub{branchSHA: map[string]string{"feat/x": approved}}
		srv := gh.handler(t)
		iss := &fakeIssuer{}
		b := newBroker(t, newOrigin(t), srv.URL, iss, nil, allowAll{})
		req := prRequest(approved)
		req.Head = approved[:7]
		if _, err := b.Publish(context.Background(), "sess-1", req); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("err = %v, want ErrInvalidRequest", err)
		}
		if iss.issued() != 0 {
			t.Fatal("a malformed head caused an issuance")
		}
	})
}

// A 422 from a create that raced another one is resolved by re-reading, and the
// pull request found that way is held to the same approved-head rule.
func TestAConcurrentCreateIsResolvedByRereading(t *testing.T) {
	head := strings.Repeat("a", 39) + "1"
	winner := prView{Number: 900, HTMLURL: "https://example.invalid/900"}
	winner.Base.Ref = "main"
	winner.Head.SHA = head
	gh := &mockGitHub{
		branchSHA:    map[string]string{"feat/x": head, "main": strings.Repeat("c", 40)},
		createStatus: http.StatusUnprocessableEntity,
	}
	// The other create lands between our list and our create.
	gh.onCreate = func() { gh.open = []prView{winner} }
	srv := gh.handler(t)
	b := newBroker(t, newOrigin(t), srv.URL, &fakeIssuer{}, &fakeRevoker{}, allowAll{})

	out, err := b.Publish(context.Background(), "sess-1", prRequest(head))
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if out.PullRequestNumber != 900 || out.PullRequestCreated {
		t.Fatalf("result = %+v, want #900 reported as a reuse after the 422", out)
	}
}

// An authenticated request is never followed to somewhere this package did not
// choose: a redirect takes the Authorization header with it.
func TestNoAuthenticatedCallFollowsARedirect(t *testing.T) {
	head := strings.Repeat("a", 39) + "1"
	gh := &mockGitHub{branchSHA: map[string]string{"feat/x": head}, redirects: true}
	srv := gh.handler(t)
	b := newBroker(t, newOrigin(t), srv.URL, &fakeIssuer{}, &fakeRevoker{}, allowAll{})

	_, err := b.Publish(context.Background(), "sess-1", prRequest(head))
	if err == nil {
		t.Fatal("want a refusal rather than a followed redirect")
	}
	if gh.creates != 0 {
		t.Fatal("a pull request was created through a redirect")
	}
}

// Whatever the far side says in a body, a caller is told the status and not the
// remote's prose.
func TestGitHubsOwnErrorTextIsNotRelayed(t *testing.T) {
	head := strings.Repeat("a", 39) + "1"
	gh := &mockGitHub{
		branchSHA:    map[string]string{"feat/x": head, "main": strings.Repeat("c", 40)},
		createStatus: http.StatusForbidden,
	}
	srv := gh.handler(t)
	b := newBroker(t, newOrigin(t), srv.URL, &fakeIssuer{}, &fakeRevoker{}, allowAll{})

	_, err := b.Publish(context.Background(), "sess-1", prRequest(head))
	if err == nil {
		t.Fatal("want a refusal")
	}
	if strings.Contains(err.Error(), "A pull request already exists") {
		t.Fatalf("the remote's own text was relayed: %v", err)
	}
	if !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v, want the status code summarised", err)
	}
}
