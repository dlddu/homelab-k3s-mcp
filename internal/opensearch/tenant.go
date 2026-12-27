package opensearch

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

type tenantKey struct{}

// WithTenant sends the rest of the request's backend calls to one docstore
// tenant (/_tenant/{name}/...).
func WithTenant(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, tenantKey{}, name)
}

// TenantUsage is what one docstore tenant holds.
type TenantUsage struct {
	Tenant    string   `json:"tenant"`
	Indices   int64    `json:"indices"`
	Docs      int64    `json:"docs"`
	Databases []string `json:"databases"`
}

const tenantsPath = "/_tenant"

// Tenants lists the tenants that hold data, plus the default one.
func (c *Client) Tenants(ctx context.Context) ([]TenantUsage, error) {
	status, data, err := c.do(ctx, http.MethodGet, tenantsPath, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, requestError("list tenants: %s", backendReason(status, data))
	}
	var out []TenantUsage
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, requestError("decode tenants: %v", err)
	}
	return out, nil
}

// Tenanted reports whether every document and SQL call must name a tenant.
func (c *Client) Tenanted() bool { return c.tenanted }

// tenantPath refuses a call nobody chose a tenant for: without the prefix it
// would silently land in docstore's default tenant.
func (c *Client) tenantPath(ctx context.Context, path string) (string, *Error) {
	if !c.tenanted || path == tenantsPath {
		return path, nil
	}
	name, _ := ctx.Value(tenantKey{}).(string)
	if name == "" {
		return "", requestError("no tenant was chosen for %s", path)
	}
	return tenantsPath + "/" + url.PathEscape(name) + path, nil
}

func parseTenancy(raw string) (bool, error) {
	switch raw {
	case "", "on":
		return true, nil
	case "off":
		return false, nil
	default:
		return false, fmt.Errorf(`OPENSEARCH_TENANCY must be "on" or "off", got %q`, raw)
	}
}
