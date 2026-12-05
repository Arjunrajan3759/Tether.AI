package discovery

import "context"

const DefaultLocalAIURL = "http://127.0.0.1:8080"

func init() {
	_ = Register(&LocalAIProvider{GenericProvider: GenericProvider{ProviderName: "localai", BaseURL: DefaultLocalAIURL}})
}

// LocalAIProvider uses the shared OpenAI-compatible discovery protocol.
type LocalAIProvider struct{ GenericProvider }

func (*LocalAIProvider) Name() string { return "localai" }
func (*LocalAIProvider) WithEndpoint(baseURL string) Provider {
	return &LocalAIProvider{GenericProvider: GenericProvider{ProviderName: "localai", BaseURL: baseURL}}
}
func (p *LocalAIProvider) Discover(ctx context.Context) ([]Model, error) {
	provider := GenericProvider{ProviderName: p.Name(), BaseURL: p.BaseURL}
	return provider.Discover(ctx)
}
