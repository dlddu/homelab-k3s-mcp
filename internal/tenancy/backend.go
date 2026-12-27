package tenancy

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/dlddu/homelab-k3s-mcp/internal/opensearch"
)

// Store is the backend the opensearch_* and db_* tools use.
type Store interface {
	opensearch.Service
	opensearch.SQLService
}

// Backend runs each call in its caller's tenant and refuses a caller that has
// none. No assignment is cached, so a change on the admin page holds from the
// next call.
type Backend struct {
	store    Store
	registry *Registry
}

// NewBackend scopes store by the registry's assignments.
func NewBackend(store Store, registry *Registry) *Backend {
	return &Backend{store: store, registry: registry}
}

func (b *Backend) refuse(ctx context.Context, id Identity) error {
	if err := b.registry.RecordRefusal(ctx, id); err != nil {
		slog.Warn("could not record the refused identity", "identity", id.Key, "error", err)
	}
	return fmt.Errorf("docstore tenant not assigned: caller %s has no tenant, so nothing was read or written; assign one on the homelab-k3s-mcp admin page", id.Key)
}

func lookupFailed(err error) error {
	return fmt.Errorf("docstore tenant lookup failed, nothing was read or written: %w", err)
}

func (b *Backend) scope(ctx context.Context) (context.Context, error) {
	id := IdentityFrom(ctx)
	tenant, err := b.registry.TenantOf(ctx, id.Key)
	if err != nil {
		return nil, lookupFailed(err)
	}
	if tenant == "" {
		return nil, b.refuse(ctx, id)
	}
	return opensearch.WithTenant(ctx, tenant), nil
}

func (b *Backend) scopeDatabase(ctx context.Context, name string, need Access) (context.Context, error) {
	id := IdentityFrom(ctx)
	place, err := b.registry.PlacementOf(ctx, id.Key, name)
	if err != nil {
		return nil, lookupFailed(err)
	}
	if place.Tenant == "" {
		return nil, b.refuse(ctx, id)
	}
	if need == ReadWrite && place.Access != ReadWrite {
		return nil, fmt.Errorf("database %s belongs to tenant %s and is shared with tenant %s read-only, so nothing was written; use db_query to read it", name, place.Owner, place.Tenant)
	}
	return opensearch.WithTenant(ctx, place.Owner), nil
}

func (b *Backend) Search(ctx context.Context, query string, index *string, size *int64) (*opensearch.SearchResult, error) {
	ctx, err := b.scope(ctx)
	if err != nil {
		return nil, err
	}
	return b.store.Search(ctx, query, index, size)
}

func (b *Backend) PutDocument(ctx context.Context, index string, id *string, document map[string]any) (*opensearch.PutResult, error) {
	ctx, err := b.scope(ctx)
	if err != nil {
		return nil, err
	}
	return b.store.PutDocument(ctx, index, id, document)
}

func (b *Backend) DeleteDocument(ctx context.Context, index, id string) (*opensearch.DeleteResult, error) {
	ctx, err := b.scope(ctx)
	if err != nil {
		return nil, err
	}
	return b.store.DeleteDocument(ctx, index, id)
}

func (b *Backend) SQLQuery(ctx context.Context, database, statement string, params []any, maxRows *int64) (*opensearch.SQLQueryResult, error) {
	ctx, err := b.scopeDatabase(ctx, database, ReadOnly)
	if err != nil {
		return nil, err
	}
	return b.store.SQLQuery(ctx, database, statement, params, maxRows)
}

func (b *Backend) SQLExec(ctx context.Context, database, statement string, params []any) (*opensearch.SQLExecResult, error) {
	ctx, err := b.scopeDatabase(ctx, database, ReadWrite)
	if err != nil {
		return nil, err
	}
	return b.store.SQLExec(ctx, database, statement, params)
}
