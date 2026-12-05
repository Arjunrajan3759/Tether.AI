package discovery

import "context"

const DefaultLlamaCPPURL = "http://127.0.0.1:8080"

func init() {
	_ = Register(&LlamaCPPProvider{GenericProvider: GenericProvider{ProviderName: "llamacpp", BaseURL: DefaultLlamaCPPURL}})
}

// LlamaCPPProvider uses the shared OpenAI-compatible discovery protocol.
type LlamaCPPProvider struct{ GenericProvider }

func (*LlamaCPPProvider) Name() string { return "llamacpp" }
func (*LlamaCPPProvider) WithEndpoint(baseURL string) Provider {
	return &LlamaCPPProvider{GenericProvider: GenericProvider{ProviderName: "llamacpp", BaseURL: baseURL}}
}
func (p *LlamaCPPProvider) Discover(ctx context.Context) ([]Model, error) {
	provider := GenericProvider{ProviderName: p.Name(), BaseURL: p.BaseURL}
	return provider.Discover(ctx)
}
