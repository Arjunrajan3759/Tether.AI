package discovery

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

type fakeProvider struct {
	name string
	run  func(context.Context) ([]Model, error)
}

func (p *fakeProvider) Name() string                                  { return p.name }
func (p *fakeProvider) Discover(ctx context.Context) ([]Model, error) { return p.run(ctx) }
func fakeModel(name string) Model                                     { return Model{ID: name + "/echo", Name: "echo", Provider: name} }
func mustRegister(t *testing.T, r *Registry, p Provider) {
	t.Helper()
	if err := r.Register(p); err != nil {
		t.Fatal(err)
	}
}

// TESTS.MD 2.1: barrier proves probes run concurrently, without timing guesses.
func TestRegistryConcurrentPartialResults(t *testing.T) {
	r := NewRegistry()
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	defer close(release)
	for _, name := range []string{"good", "bad"} {
		name := name
		mustRegister(t, r, &fakeProvider{name: name, run: func(ctx context.Context) ([]Model, error) {
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			if name == "bad" {
				return []Model{fakeModel(name)}, errors.New("unreachable")
			}
			return []Model{fakeModel(name)}, nil
		}})
	}
	type answer struct {
		models   []Model
		statuses []ProviderStatus
	}
	done := make(chan answer, 1)
	go func() {
		models, statuses := r.Discover(context.Background(), time.Second)
		done <- answer{models, statuses}
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("probes did not run concurrently")
		}
	}
	// A broadcast is unnecessary here: two independent permits release both probes.
	release <- struct{}{}
	release <- struct{}{}
	got := <-done
	if len(got.models) != 1 || got.models[0].Provider != "good" || !got.statuses[0].OK || got.statuses[1].OK || got.statuses[1].Error != "unreachable" {
		t.Fatalf("partial results: %+v", got)
	}
	if err := r.Register(&GenericProvider{ProviderName: "late"}); err == nil {
		t.Fatal("registration allowed after discovery")
	}
}

// TESTS.MD 2.2: even an implementation ignoring cancellation cannot hold up results.
func TestRegistryHardDeadline(t *testing.T) {
	r := NewRegistry()
	release := make(chan struct{})
	defer close(release)
	mustRegister(t, r, &fakeProvider{name: "stalled", run: func(context.Context) ([]Model, error) { <-release; return nil, nil }})
	mustRegister(t, r, &fakeProvider{name: "fast", run: func(context.Context) ([]Model, error) { return []Model{fakeModel("fast")}, nil }})
	start := time.Now()
	models, statuses := r.Discover(context.Background(), 80*time.Millisecond)
	elapsed := time.Since(start)
	if elapsed < 60*time.Millisecond || elapsed > 400*time.Millisecond {
		t.Fatalf("deadline not enforced: %v", elapsed)
	}
	if len(models) != 1 || statuses[0].OK || statuses[0].Error != context.DeadlineExceeded.Error() || !statuses[1].OK {
		t.Fatalf("models=%+v status=%+v", models, statuses)
	}
}

func TestRegistryProbeBoundAcrossCalls(t *testing.T) {
	r := NewRegistry()
	release := make(chan struct{})
	defer close(release)
	var active, maximum atomic.Int32
	for i := 0; i < MaxConcurrentProbes*2; i++ {
		mustRegister(t, r, &fakeProvider{name: fmt.Sprintf("stalled-%d", i), run: func(context.Context) ([]Model, error) {
			count := active.Add(1)
			defer active.Add(-1)
			for old := maximum.Load(); count > old; old = maximum.Load() {
				if maximum.CompareAndSwap(old, count) {
					break
				}
			}
			<-release
			return nil, nil
		}})
	}
	for i := 0; i < 2; i++ {
		_, statuses := r.Discover(context.Background(), 80*time.Millisecond)
		for _, s := range statuses {
			if s.OK {
				t.Fatal("stalled probe marked successful")
			}
		}
	}
	if maximum.Load() != MaxConcurrentProbes {
		t.Fatalf("in-flight probes=%d, want %d", maximum.Load(), MaxConcurrentProbes)
	}
}

func TestRegistryCancellationAndEmptyResults(t *testing.T) {
	r := NewRegistry()
	called := make(chan struct{}, 1)
	mustRegister(t, r, &fakeProvider{name: "cancel", run: func(ctx context.Context) ([]Model, error) { called <- struct{}{}; <-ctx.Done(); return nil, ctx.Err() }})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	models, status := r.Discover(ctx, time.Second)
	if len(models) != 0 || status[0].OK || status[0].Error != context.Canceled.Error() {
		t.Fatalf("cancellation: %+v", status)
	}
	select {
	case <-called:
		t.Fatal("canceled probe was started")
	default:
	}
	models, status = NewRegistry().Discover(context.Background(), 0)
	if models == nil || status == nil || len(models) != 0 || len(status) != 0 {
		t.Fatal("empty registry must return nonnil arrays")
	}
}

func TestRegistryRegistrationAndConfiguration(t *testing.T) {
	r := NewRegistry()
	var typedNil *GenericProvider
	for _, p := range []Provider{nil, typedNil, &GenericProvider{}, &GenericProvider{ProviderName: "bad/name"}, &GenericProvider{ProviderName: "has space"}} {
		if err := r.Register(p); err == nil {
			t.Fatal("invalid provider accepted")
		}
	}
	original := &GenericProvider{ProviderName: "custom", BaseURL: "http://unused.invalid"}
	mustRegister(t, r, original)
	if err := r.Register(original); err == nil {
		t.Fatal("duplicate accepted")
	}
	if err := r.ConfigureEndpoint("custom", "http://replacement.invalid"); err != nil {
		t.Fatal(err)
	}
	if original.BaseURL != "http://unused.invalid" {
		t.Fatal("startup configuration mutated caller-owned provider")
	}
	if err := r.ConfigureEndpoint("missing", "http://unused.invalid"); err == nil {
		t.Fatal("unknown provider configured")
	}
	if err := r.ConfigureEndpoint("custom", ""); err != nil {
		t.Fatal(err)
	}
	r.Freeze()
	if err := r.ConfigureEndpoint("custom", "http://unused.invalid"); err == nil {
		t.Fatal("configuration allowed after freeze")
	}
	if err := r.Register(original); err == nil {
		t.Fatal("registration allowed after freeze")
	}
	models, statuses := r.Discover(context.Background(), 0)
	if len(models) != 0 || len(statuses) != 0 {
		t.Fatal("disabled provider still listed")
	}
}

func TestRegistryInvalidResultsAndPanicIsolation(t *testing.T) {
	r := NewRegistry()
	mustRegister(t, r, &fakeProvider{name: "invalid", run: func(context.Context) ([]Model, error) { return []Model{{ID: "raw", Provider: "invalid"}}, nil }})
	mustRegister(t, r, &fakeProvider{name: "panic", run: func(context.Context) ([]Model, error) { panic("bad plugin") }})
	mustRegister(t, r, &fakeProvider{name: "valid", run: func(context.Context) ([]Model, error) { return []Model{fakeModel("valid")}, nil }})
	models, status := r.Discover(context.Background(), 0)
	if len(models) != 1 || status[0].OK || status[1].OK || !status[2].OK {
		t.Fatalf("failure isolation: %+v", status)
	}
}

// TESTS.MD 2.8: extension_test.go alone registers another provider via init.
func TestGlobalInitRegistration(t *testing.T) {
	// Keep the init-created registry intact for repeated test runs in one process.
	defaultRegistry.mu.Lock()
	savedProviders := append([]Provider(nil), defaultRegistry.providers...)
	savedFrozen := defaultRegistry.frozen
	defaultRegistry.mu.Unlock()
	t.Cleanup(func() {
		defaultRegistry.mu.Lock()
		defer defaultRegistry.mu.Unlock()
		defaultRegistry.providers = savedProviders
		defaultRegistry.frozen = savedFrozen
	})
	if err := ConfigureEndpoint("ollama", ""); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureEndpoint("lmstudio", ""); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"llamacpp", "localai", "textgen", "koboldcpp", "tabbyapi"} {
		if err := ConfigureEndpoint(name, ""); err != nil {
			t.Fatal(err)
		}
	}
	models, statuses := DiscoverAll(context.Background(), DefaultTimeout)
	if len(models) != 1 || models[0].ID != "test-extension/echo" || len(statuses) != 1 || !statuses[0].OK {
		t.Fatalf("init extension missing: %+v %+v", models, statuses)
	}
	if err := Register(&GenericProvider{ProviderName: "late"}); err == nil {
		t.Fatal("global registry did not freeze")
	}
}
