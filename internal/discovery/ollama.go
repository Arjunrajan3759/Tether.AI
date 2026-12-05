package discovery

import (
	"context"
	"fmt"
	"strings"
)

const DefaultOllamaURL = "http://127.0.0.1:11434"

func init() {
	// Registration cannot fail here: this package owns the built-in name.
	_ = Register(&OllamaProvider{BaseURL: DefaultOllamaURL})
}

// ConfigureOllama supplies startup configuration before the registry is frozen.
// An empty URL disables this optional provider.
func ConfigureOllama(baseURL string) error {
	return ConfigureEndpoint("ollama", baseURL)
}

type OllamaProvider struct{ BaseURL string }

func (*OllamaProvider) WithEndpoint(baseURL string) Provider {
	return &OllamaProvider{BaseURL: baseURL}
}

func (p *OllamaProvider) Name() string { return "ollama" }
func (p *OllamaProvider) Discover(ctx context.Context) ([]Model, error) {
	if err := ctx.Err(); err != nil {
		return []Model{}, err
	}
	if p.BaseURL == "" {
		return []Model{}, nil
	}
	base, err := normalizeBaseURL(p.BaseURL)
	if err != nil {
		return []Model{}, err
	}
	var payload struct {
		Models []struct {
			Name         string   `json:"name"`
			Size         int64    `json:"size"`
			Capabilities []string `json:"capabilities"`
			Details      struct {
				Family     string `json:"family"`
				Quant      string `json:"quantization_level"`
				ContextLen int    `json:"context_length"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := getJSON(ctx, base+"/api/tags", &payload); err != nil {
		return []Model{}, err
	}
	if payload.Models == nil {
		return []Model{}, fmt.Errorf("provider response is missing the models array")
	}
	models := []Model{}
	seen := map[string]bool{}
	for _, item := range payload.Models {
		if strings.TrimSpace(item.Name) == "" {
			return []Model{}, fmt.Errorf("provider returned an empty model name")
		}
		if seen[item.Name] {
			continue
		}
		seen[item.Name] = true
		model := Model{ID: p.Name() + "/" + item.Name, Name: item.Name, Provider: p.Name(), SizeBytes: item.Size, Family: item.Details.Family, Quant: item.Details.Quant, ContextLen: item.Details.ContextLen, endpoint: base + "/v1"}
		if item.Capabilities != nil {
			supported := false
			vision := false
			for _, capability := range item.Capabilities {
				supported = supported || capability == "tools"
				vision = vision || capability == "vision"
			}
			model.Metadata = map[string]string{"supports_tools": fmt.Sprint(supported), "supports_vision": fmt.Sprint(vision)}
		}
		models = append(models, model)
	}
	return models, nil
}
