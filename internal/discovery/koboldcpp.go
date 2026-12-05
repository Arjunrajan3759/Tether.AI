package discovery

import "context"

const DefaultKoboldCPPURL = "http://127.0.0.1:5001"

func init() {
	_ = Register(&KoboldCPPProvider{GenericProvider: GenericProvider{ProviderName: "koboldcpp", BaseURL: DefaultKoboldCPPURL}})
}

// KoboldCPPProvider uses the shared OpenAI-compatible discovery protocol.
type KoboldCPPProvider struct{ GenericProvider }

func (*KoboldCPPProvider) Name() string { return "koboldcpp" }
func (*KoboldCPPProvider) WithEndpoint(baseURL string) Provider {
	return &KoboldCPPProvider{GenericProvider: GenericProvider{ProviderName: "koboldcpp", BaseURL: baseURL}}
}
func (p *KoboldCPPProvider) Discover(ctx context.Context) ([]Model, error) {
	provider := GenericProvider{ProviderName: p.Name(), BaseURL: p.BaseURL}
	return provider.Discover(ctx)
}
