package roles

import (
	"context"
	"errors"
	"strings"

	"github.com/dlddu/homelab-k3s-mcp/internal/tenancy"
)

// Caller is who is using the role_* tools.
type Caller struct {
	// Owner is a person signed in through OAuth (or anyone, on a deployment
	// that authenticates nobody).
	Owner bool
	// Session is the calling session's id when Owner is false.
	Session string
	// Identity is the caller's authenticated identity.
	Identity string
}

// CallerOf tells the owner from a session. sessionID is the header the
// session's sidecar sets; it is believed only next to the API key, which the
// sidecar holds and the workload beside it cannot read. Any other caller could
// write whatever session it likes there.
func CallerOf(ctx context.Context, sessionID string) (Caller, error) {
	id := tenancy.IdentityFrom(ctx)
	kind, _, _ := strings.Cut(id.Key, ":")
	switch {
	case kind == "jwt", id == tenancy.Anonymous && sessionID == "":
		return Caller{Owner: true, Identity: id.Key}, nil
	case kind == "api_key" || id == tenancy.Anonymous:
		if sessionID == "" {
			return Caller{}, errors.New("role tools answer the owner or a platform session, and this API key call names no session")
		}
		return Caller{Session: sessionID, Identity: id.Key}, nil
	default:
		return Caller{}, errors.New("role tools answer the owner or a platform session, and this caller is neither")
	}
}
