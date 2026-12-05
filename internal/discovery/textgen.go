package discovery

import "context"

const DefaultTextGenURL = "http://127.0.0.1:5000"

func init() {
	_ = Register(&TextGenProvider{GenericProvider: GenericProvider{ProviderName: "textgen", BaseURL: DefaultTextGenURL}})
}

// TextGenProvider uses the shared OpenAI-compatible discovery protocol.
type TextGenProvider struct{ GenericProvider }

func (*TextGenProvider) Name() string { return "textgen" }
func (*TextGenProvider) WithEndpoint(baseURL string) Provider {
	return &TextGenProvider{GenericProvider: GenericProvider{ProviderName: "textgen", BaseURL: baseURL}}
}
func (p *TextGenProvider) Discover(ctx context.Context) ([]Model, error) {
	provider := GenericProvider{ProviderName: p.Name(), BaseURL: p.BaseURL}
	return provider.Discover(ctx)
}
