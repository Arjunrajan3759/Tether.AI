package discovery

import "context"

const DefaultLMStudioURL = "http://127.0.0.1:1234"

func init() {
	_ = Register(&LMStudioProvider{GenericProvider: GenericProvider{ProviderName: "lmstudio", BaseURL: DefaultLMStudioURL}})
}

// LMStudioProvider is independently registered and shares the OpenAI listing protocol.
type LMStudioProvider struct{ GenericProvider }

func (*LMStudioProvider) Name() string { return "lmstudio" }
func (*LMStudioProvider) WithEndpoint(baseURL string) Provider {
	return &LMStudioProvider{GenericProvider: GenericProvider{ProviderName: "lmstudio", BaseURL: baseURL}}
}
func (p *LMStudioProvider) Discover(ctx context.Context) ([]Model, error) {
	provider := GenericProvider{ProviderName: p.Name(), BaseURL: p.BaseURL}
	return provider.Discover(ctx)
}
