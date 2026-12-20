package hyrule

import (
	"context"
	"net/url"
)

// CatalogProvider is the single source used by catalog HTTP routes and actions.
// Once upstream 4Nest/moviepilot-neo-go#161 lands, inject its SDK adapter here.
// Select the provider at construction; provider errors never select another index.
type CatalogProvider interface {
	List(context.Context, url.Values) (CatalogPage, error)
	Targets(context.Context, string) (CatalogTargets, bool, error)
	Refresh(context.Context) (CatalogStatus, error)
}

type localCatalogProvider struct {
	index *mediaCatalog
}

// Local validation errors retain their existing HTTP 400 response.
type catalogQueryError struct{ error }

func (p *localCatalogProvider) List(ctx context.Context, query url.Values) (CatalogPage, error) {
	if err := ctx.Err(); err != nil {
		return CatalogPage{}, err
	}
	page, err := p.index.list(query)
	if err != nil {
		return CatalogPage{}, catalogQueryError{err}
	}
	return page, nil
}

func (p *localCatalogProvider) Targets(ctx context.Context, id string) (CatalogTargets, bool, error) {
	if err := ctx.Err(); err != nil {
		return CatalogTargets{}, false, err
	}
	targets, found := p.index.targets(id)
	return targets, found, nil
}

func (p *localCatalogProvider) Refresh(ctx context.Context) (CatalogStatus, error) {
	if err := ctx.Err(); err != nil {
		return CatalogStatus{}, err
	}
	// Refresh is durably enqueued; its lifetime belongs to the service.
	return p.index.refresh(), nil
}
