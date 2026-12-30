package piwire

import (
	"context"
	"sync"
	"time"

	"github.com/bydlak-ai/bydlak/internal/modelcatalog"
	"github.com/bydlak-ai/bydlak/internal/setmodel"
)

func cachedCatalog(fetch setmodel.Catalog) setmodel.Catalog {
	var mu sync.Mutex
	var models []modelcatalog.Model
	var lastErr error
	var expires time.Time
	var pending chan struct{}
	return func(ctx context.Context) ([]modelcatalog.Model, error) {
		for {
			mu.Lock()
			if time.Now().Before(expires) {
				list, err := models, lastErr
				mu.Unlock()
				return list, err
			}
			if pending != nil {
				done := pending
				mu.Unlock()
				select {
				case <-done:
					continue
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if ctx.Err() != nil {
				mu.Unlock()
				return nil, ctx.Err()
			}
			pending = make(chan struct{})
			mu.Unlock()

			list, err := fetch(ctx)
			mu.Lock()
			if err == nil {
				models, lastErr = list, nil
				expires = time.Now().Add(time.Minute)
			} else if ctx.Err() == nil {
				if models == nil {
					models, lastErr = list, err
				}
				expires = time.Now().Add(10 * time.Second)
			}
			close(pending)
			pending = nil
			if err == nil || ctx.Err() == nil {
				list, err = models, lastErr
			}
			mu.Unlock()
			return list, err
		}
	}
}

func (c Config) contextWindow(catalog setmodel.Catalog) func(context.Context, string) int {
	overrides := c.ContextLimits[modelcatalog.EndpointID(c.BaseURL)]
	return func(ctx context.Context, model string) int {
		if limit := overrides[model]; limit > 0 {
			return limit
		}
		if catalog != nil {
			models, _ := catalog(ctx)
			for _, m := range models {
				if m.ID == model {
					return m.ContextLength
				}
			}
		}
		return 0
	}
}
