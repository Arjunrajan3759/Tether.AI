// Package vision owns model capability decisions, independently of provider
// routing and the streaming client. Unknown capability is always false.
package vision

import (
	"strings"

	"github.com/tether-ai/tether/internal/discovery"
)

type Registry struct{ overrides map[string]bool }

func New(overrides map[string]bool) *Registry {
	r := &Registry{overrides: make(map[string]bool, len(overrides))}
	for id, value := range overrides {
		r.overrides[id] = value
	}
	return r
}

func (r *Registry) Capable(modelID string, meta discovery.Model) bool {
	if value, ok := r.overrides[modelID]; ok {
		return value
	}
	return Capable(modelID, meta)
}

func Capable(modelID string, meta discovery.Model) bool {
	// Explicit negative metadata is a safety veto over name heuristics.
	if meta.Metadata["supports_vision"] == "false" {
		return false
	}
	if meta.Metadata["supports_vision"] == "true" {
		return true
	}
	_, raw, ok := strings.Cut(modelID, "/")
	if !ok || strings.TrimSpace(raw) == "" {
		return false
	}
	raw = strings.ToLower(raw)
	if index := strings.LastIndex(raw, "/"); index >= 0 {
		raw = raw[index+1:]
	}
	// Match complete family prefixes/tokens, never broad substrings such as
	// "vision" or "vl" that can appear in unrelated text-only model names.
	for _, name := range []string{raw, strings.ToLower(meta.Family)} {
		for _, family := range []string{"llava", "bakllava", "moondream", "moondream2", "internvl", "internvl2", "internvl2_5", "internvl3", "minicpm-v", "minicpm-o", "mllama", "llama3.2-vision", "qwen-vl", "qwen2-vl", "qwen2vl", "qwen2.5-vl", "qwen2.5vl", "qwen3-vl", "qwen3vl"} {
			if name == family || strings.HasPrefix(name, family+":") || strings.HasPrefix(name, family+"-") || strings.HasPrefix(name, family+".") {
				return true
			}
		}
	}
	return false
}
