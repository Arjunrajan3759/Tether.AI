package discovery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrModelUnavailable = errors.New("model is not available from its provider")

// Resolve probes only the model's owning provider, avoiding unrelated outages
// on the chat path. The endpoint stays within the backend.
func (r *Registry) Resolve(ctx context.Context, id string, timeout time.Duration) (Model, error) {
	name, raw, ok := strings.Cut(id, "/")
	if !ok || raw == "" {
		return Model{}, ErrModelUnavailable
	}
	r.mu.Lock()
	r.frozen = true
	var owner Provider
	for _, p := range r.providers {
		if p.Name() == name {
			owner = p
			break
		}
	}
	r.mu.Unlock()
	if owner == nil {
		return Model{}, ErrModelUnavailable
	}
	models, status := discoverBounded(ctx, []Provider{owner}, timeout, r.slots)
	if len(status) > 0 && !status[0].OK {
		return Model{}, fmt.Errorf("%w: %s", ErrModelUnavailable, status[0].Error)
	}
	for _, model := range models {
		if model.ID == id && model.endpoint != "" {
			return model, nil
		}
	}
	return Model{}, ErrModelUnavailable
}
func ResolveModel(ctx context.Context, id string, timeout time.Duration) (Model, error) {
	return defaultRegistry.Resolve(ctx, id, timeout)
}
