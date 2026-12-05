package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type GenericProvider struct {
	ProviderName string
	BaseURL      string
}

func (p *GenericProvider) Name() string { return p.ProviderName }
func (p *GenericProvider) WithEndpoint(baseURL string) Provider {
	return &GenericProvider{ProviderName: p.ProviderName, BaseURL: baseURL}
}
func (p *GenericProvider) Discover(ctx context.Context) ([]Model, error) {
	if err := ctx.Err(); err != nil {
		return []Model{}, err
	}
	base, err := normalizeBaseURL(p.BaseURL)
	if err != nil {
		return []Model{}, err
	}
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	var payload struct {
		Data []struct {
			ID             string          `json:"id"`
			Capabilities   json.RawMessage `json:"capabilities"`
			SupportsVision json.RawMessage `json:"supports_vision"`
		} `json:"data"`
	}
	if err := getJSON(ctx, base+"/models", &payload); err != nil {
		return []Model{}, err
	}
	if payload.Data == nil {
		return []Model{}, fmt.Errorf("provider response is missing the data array")
	}
	models := []Model{}
	seen := map[string]bool{}
	for _, item := range payload.Data {
		if strings.TrimSpace(item.ID) == "" {
			return []Model{}, fmt.Errorf("provider returned an empty model ID")
		}
		if seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		model := Model{ID: p.Name() + "/" + item.ID, Name: item.ID, Provider: p.Name(), endpoint: base}
		if len(item.Capabilities) > 0 {
			supported := false
			var capabilities []string
			if json.Unmarshal(item.Capabilities, &capabilities) == nil {
				for _, capability := range capabilities {
					supported = supported || capability == "vision"
				}
			}
			model.Metadata = map[string]string{"supports_vision": fmt.Sprint(supported)}
		}
		if len(item.SupportsVision) > 0 {
			if model.Metadata == nil {
				model.Metadata = map[string]string{}
			}
			var supported bool
			_ = json.Unmarshal(item.SupportsVision, &supported)
			model.Metadata["supports_vision"] = fmt.Sprint(supported)
		}
		models = append(models, model)
	}
	return models, nil
}

const maxDiscoveryResponseBytes = 4 << 20

var discoveryHTTPClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func normalizeBaseURL(baseURL string) (string, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("provider URL must be an absolute HTTP(S) URL without credentials, query or fragment")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func getJSON(ctx context.Context, endpoint string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := discoveryHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("provider returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDiscoveryResponseBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxDiscoveryResponseBytes {
		return fmt.Errorf("provider response exceeds %d bytes", maxDiscoveryResponseBytes)
	}
	return json.Unmarshal(data, target)
}
