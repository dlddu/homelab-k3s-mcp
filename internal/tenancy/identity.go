// Package tenancy decides which docstore tenant a tool call works in, from who
// is calling. The assignments live in a docstore SQL database and are managed
// on the admin page (internal/admin).
package tenancy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
)

// Identity is a caller a tenant can be assigned to.
type Identity struct {
	// Key is what the assignment is stored under.
	Key string
	// Label helps a person recognise the key on the admin page.
	Label string
}

// Anonymous is the identity of a deployment that authenticates nobody.
var Anonymous = Identity{Key: "anonymous", Label: "인증 없음"}

// JWT identifies an OAuth caller by subject.
func JWT(subject string) Identity {
	return Identity{Key: "jwt:" + subject, Label: "OAuth 로그인"}
}

// APIKey identifies a static key by a fingerprint of the key. Its position in
// MCP_API_KEYS would hand one key's tenant to another when the list changes.
func APIKey(key, position string) Identity {
	sum := sha256.Sum256([]byte(key))
	return Identity{Key: "api_key:" + hex.EncodeToString(sum[:8]), Label: "API 키 (기록 당시 " + position + "번)"}
}

// GitHubOIDC identifies a GitHub Actions workflow ("owner/name/<workflow path>").
func GitHubOIDC(caller string) Identity {
	return Identity{Key: "github_oidc:" + caller, Label: "GitHub Actions"}
}

type identityKey struct{}

// WithIdentity stores the authenticated caller for the rest of the request.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, identityKey{}, id)
}

// IdentityFrom reads what WithIdentity stored, or Anonymous when no auth layer ran.
func IdentityFrom(ctx context.Context) Identity {
	if id, ok := ctx.Value(identityKey{}).(Identity); ok {
		return id
	}
	return Anonymous
}
