package discovery

import (
	"context"
	"strings"
)

type Provider interface {
	Name() string
	Discover(ctx context.Context) ([]Model, error)
}

// EndpointProvider is optional startup configuration for built-in providers.
// WithEndpoint must return a fresh provider with the same Name.
type EndpointProvider interface {
	Provider
	WithEndpoint(baseURL string) Provider
}

type Model struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Provider   string            `json:"provider"`
	SizeBytes  int64             `json:"size_bytes,omitempty"`
	Family     string            `json:"family,omitempty"`
	Quant      string            `json:"quant,omitempty"`
	ContextLen int               `json:"context_length,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
	endpoint   string
}

// Endpoint is internal routing information; methods are never JSON fields.
func (m Model) Endpoint() string    { return m.endpoint }
func (m Model) SupportsTools() bool { return m.Metadata["supports_tools"] == "true" }
func (m Model) RawID() string       { _, raw, _ := strings.Cut(m.ID, "/"); return raw }
