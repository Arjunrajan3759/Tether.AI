package discovery

import "context"

const DefaultTabbyAPIURL = "http://127.0.0.1:5000"

func init() {
	_ = Register(&TabbyAPIProvider{GenericProvider: GenericProvider{ProviderName: "tabbyapi", BaseURL: DefaultTabbyAPIURL}})
}

// TabbyAPIProvider uses the shared OpenAI-compatible discovery protocol.
type TabbyAPIProvider struct{ GenericProvider }

func (*TabbyAPIProvider) Name() string { return "tabbyapi" }
func (*TabbyAPIProvider) WithEndpoint(baseURL string) Provider {
	return &TabbyAPIProvider{GenericProvider: GenericProvider{ProviderName: "tabbyapi", BaseURL: baseURL}}
}
func (p *TabbyAPIProvider) Discover(ctx context.Context) ([]Model, error) {
	provider := GenericProvider{ProviderName: p.Name(), BaseURL: p.BaseURL}
	return provider.Discover(ctx)
}
