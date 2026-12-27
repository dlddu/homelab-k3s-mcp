package opensearch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTenantedClientNeverSendsAnUnscopedCall(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.EscapedPath())
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := &Client{endpoint: srv.URL, http: srv.Client(), tenanted: true}

	if _, err := c.PutDocument(context.Background(), "notes", nil, map[string]any{}); err == nil || !strings.Contains(err.Error(), "no tenant was chosen") {
		t.Errorf("err = %v, want a refusal", err)
	}
	if len(paths) != 0 {
		t.Fatalf("an unscoped call was sent: %v", paths)
	}
	id := "a/b"
	if _, err := c.PutDocument(WithTenant(context.Background(), "team"), "notes", &id, map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if want := "/_tenant/team/notes/_doc/a%2Fb"; len(paths) != 1 || paths[0] != want {
		t.Errorf("paths = %v, want %s", paths, want)
	}
}

func TestTenancyIsOnUnlessTurnedOff(t *testing.T) {
	t.Setenv("OPENSEARCH_ENDPOINT", "http://docstore")
	for raw, want := range map[string]bool{"": true, "on": true, "off": false} {
		t.Setenv("OPENSEARCH_TENANCY", raw)
		c, err := FromEnv(context.Background())
		if err != nil || c.Tenanted() != want {
			t.Errorf("OPENSEARCH_TENANCY=%q: tenanted = %v, err = %v", raw, c.Tenanted(), err)
		}
	}
	t.Setenv("OPENSEARCH_TENANCY", "false")
	if _, err := FromEnv(context.Background()); err == nil {
		t.Error("an unknown value was accepted")
	}
}
