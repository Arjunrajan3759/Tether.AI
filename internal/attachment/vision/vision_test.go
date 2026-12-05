package vision

import (
	"github.com/tether-ai/tether/internal/discovery"
	"testing"
)

func TestVisionDefaultsOverridesAndKnownFamilies(t *testing.T) {
	for _, tc := range []struct {
		id, family, reported string
		want                 bool
	}{
		{"ollama/llava:latest", "", "", true},
		{"fixture/org/Qwen2.5-VL-7B-Instruct", "", "", true},
		{"ollama/qwen2.5vl:7b", "", "", true},
		{"local/unknown", "internvl", "", true},
		{"local/my-model", "", "true", true},
		{"local/llava:latest", "", "false", false},
		{"local/llama3.2:latest", "", "", false},
		{"local/qwen2.5:7b", "", "", false},
		{"local/visionary-text", "", "", false},
		{"local/not-llava-model", "", "", false},
		{"", "", "", false},
	} {
		model := discovery.Model{ID: tc.id, Family: tc.family, Metadata: map[string]string{"supports_vision": tc.reported}}
		if got := Capable(tc.id, model); got != tc.want {
			t.Errorf("%s family=%s metadata=%s got=%v", tc.id, tc.family, tc.reported, got)
		}
	}
	overrides := map[string]bool{"local/llava": false, "local/custom": true}
	registry := New(overrides)
	overrides["local/llava"] = true
	if registry.Capable("local/llava", discovery.Model{}) {
		t.Fatal("override snapshot changed")
	}
	if !registry.Capable("local/custom", discovery.Model{Metadata: map[string]string{"supports_vision": "false"}}) {
		t.Fatal("explicit override lost precedence")
	}
}
