package discovery

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"
)

const DefaultTimeout = 1500 * time.Millisecond
const MaxConcurrentProbes = 8

var providerNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)
var defaultRegistry = NewRegistry()

// Registry freezes its provider list before discovery. The probe limit is
// shared across calls, so repeated requests cannot accumulate stalled probes.
type Registry struct {
	mu        sync.Mutex
	providers []Provider
	frozen    bool
	slots     chan struct{}
}

func NewRegistry() *Registry { return &Registry{slots: make(chan struct{}, MaxConcurrentProbes)} }

func (r *Registry) Register(p Provider) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frozen {
		return fmt.Errorf("provider registry is frozen")
	}
	if p == nil {
		return fmt.Errorf("provider is nil")
	}
	value := reflect.ValueOf(p)
	if value.Kind() == reflect.Pointer && value.IsNil() {
		return fmt.Errorf("provider is nil")
	}
	name := p.Name()
	if !providerNamePattern.MatchString(name) {
		return fmt.Errorf("invalid provider name %q", name)
	}
	for _, existing := range r.providers {
		if existing.Name() == name {
			return fmt.Errorf("duplicate provider %q", name)
		}
	}
	r.providers = append(r.providers, p)
	return nil
}

// ConfigureEndpoint replaces a configurable provider with a fresh copy at
// startup. An empty URL removes the optional provider from discovery entirely.
func (r *Registry) ConfigureEndpoint(name, baseURL string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frozen {
		return fmt.Errorf("provider registry is frozen")
	}
	for i, p := range r.providers {
		if p.Name() != name {
			continue
		}
		if baseURL == "" {
			r.providers = append(r.providers[:i], r.providers[i+1:]...)
			return nil
		}
		configurable, ok := p.(EndpointProvider)
		if !ok {
			return fmt.Errorf("provider %q does not support endpoint configuration", name)
		}
		replacement := configurable.WithEndpoint(baseURL)
		if replacement == nil || replacement.Name() != name {
			return fmt.Errorf("provider %q returned invalid endpoint configuration", name)
		}
		r.providers[i] = replacement
		return nil
	}
	return fmt.Errorf("unknown provider %q", name)
}

func (r *Registry) Freeze() { r.mu.Lock(); defer r.mu.Unlock(); r.frozen = true }

func (r *Registry) Discover(ctx context.Context, timeout time.Duration) ([]Model, []ProviderStatus) {
	r.mu.Lock()
	r.frozen = true
	providers := append([]Provider(nil), r.providers...)
	r.mu.Unlock()
	return discoverBounded(ctx, providers, timeout, r.slots)
}

func Register(p Provider) error { return defaultRegistry.Register(p) }
func ConfigureEndpoint(name, baseURL string) error {
	return defaultRegistry.ConfigureEndpoint(name, baseURL)
}
func Freeze() { defaultRegistry.Freeze() }
func DiscoverAll(ctx context.Context, timeout time.Duration) ([]Model, []ProviderStatus) {
	return defaultRegistry.Discover(ctx, timeout)
}

func discover(ctx context.Context, providers []Provider, timeout time.Duration) ([]Model, []ProviderStatus) {
	return discoverBounded(ctx, providers, timeout, make(chan struct{}, MaxConcurrentProbes))
}

func discoverBounded(ctx context.Context, providers []Provider, timeout time.Duration, slots chan struct{}) ([]Model, []ProviderStatus) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	// The deadline includes waiting for a probe slot; the whole batch is bounded.
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type result struct {
		index   int
		models  []Model
		err     error
		latency int64
	}
	completed := make(chan result, len(providers))
	statuses := make([]ProviderStatus, len(providers))
	lists := make([][]Model, len(providers))
	pending := make([]bool, len(providers))
	start := time.Now()
	for i, p := range providers {
		statuses[i].Name = p.Name()
		pending[i] = true
		go func(i int, p Provider) {
			select {
			case slots <- struct{}{}:
			case <-probeCtx.Done():
				return
			}
			defer func() { <-slots }()
			if probeCtx.Err() != nil {
				return
			}
			models, err := probe(probeCtx, p)
			if err == nil {
				err = validateModels(p.Name(), models)
			}
			completed <- result{index: i, models: models, err: err, latency: time.Since(start).Milliseconds()}
		}(i, p)
	}
	accept := func(item result) {
		pending[item.index] = false
		statuses[item.index].Latency = item.latency
		statuses[item.index].OK = item.err == nil
		if item.err != nil {
			statuses[item.index].Error = item.err.Error()
		} else {
			lists[item.index] = item.models
		}
	}
	remaining := len(providers)
	for remaining > 0 {
		select {
		case item := <-completed:
			accept(item)
			remaining--
		case <-probeCtx.Done():
			// Preserve results that completed before the deadline but were not yet read.
			draining := true
			for draining {
				select {
				case item := <-completed:
					accept(item)
				default:
					draining = false
				}
			}
			for i, waiting := range pending {
				if waiting {
					statuses[i].Error = probeCtx.Err().Error()
					statuses[i].Latency = time.Since(start).Milliseconds()
				}
			}
			remaining = 0
		}
	}
	models := []Model{}
	for _, list := range lists {
		models = append(models, list...)
	}
	return models, statuses
}

func probe(ctx context.Context, p Provider) (models []Model, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			models = nil
			err = fmt.Errorf("provider panicked")
		}
	}()
	models, err = p.Discover(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return models, err
}

func validateModels(provider string, models []Model) error {
	prefix := provider + "/"
	for _, model := range models {
		if model.Provider != provider || !strings.HasPrefix(model.ID, prefix) || len(model.ID) == len(prefix) {
			return fmt.Errorf("provider returned an invalid namespaced model ID")
		}
	}
	return nil
}
