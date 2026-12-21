package hyrule

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func (p *hostCatalogProvider) resolvePoster(ctx context.Context, item pluginsdk.LibraryMediaItem) (string, error) {
	ref := item.ArtworkRef
	if ref == "" {
		ref = item.PosterURL
	}
	if ref == "" {
		return "", nil
	}
	p.mu.Lock()
	cached, ok := p.artwork[ref]
	p.mu.Unlock()
	if ok && time.Now().Add(30*time.Second).Before(cached.expires) {
		return cached.url, nil
	}
	res, err := p.host.ResolveLibraryArtwork(ctx, pluginsdk.ResolveLibraryArtworkRequest{ArtworkRef: ref, Kind: "poster", Width: 185})
	if err != nil {
		return "", fmt.Errorf("解析宿主封面: %w", err)
	}
	if res == nil {
		return "", fmt.Errorf("宿主封面返回空响应")
	}
	if res.ExpiresAt > time.Now().Add(30*time.Second).Unix() {
		p.mu.Lock()
		if len(p.artwork) >= 512 {
			clear(p.artwork)
		}
		p.artwork[ref] = catalogHostArtwork{url: res.URL, expires: time.Unix(res.ExpiresAt, 0)}
		p.mu.Unlock()
	}
	return res.URL, nil
}

func (p *hostCatalogProvider) resolvePosters(ctx context.Context, items []pluginsdk.LibraryMediaItem) ([]string, error) {
	posters := make([]string, len(items))
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	errors := make(chan error, 1)
	const limit = 4
	for worker := 0; worker < min(limit, len(items)); worker++ {
		wg.Add(1)
		go func(start int) {
			defer wg.Done()
			for i := start; i < len(items); i += limit {
				if workCtx.Err() != nil {
					return
				}
				poster, err := p.resolvePoster(workCtx, items[i])
				if err != nil {
					select {
					case errors <- err:
					default:
					}
					cancel()
					return
				}
				posters[i] = poster
			}
		}(worker)
	}
	wg.Wait()
	select {
	case err := <-errors:
		return nil, err
	default:
		return posters, ctx.Err()
	}
}
