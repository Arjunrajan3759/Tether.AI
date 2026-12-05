package skills

type Tool struct {
	Name        string         `json:"name" yaml:"name"`
	Description string         `json:"description" yaml:"description"`
	Parameters  map[string]any `json:"parameters" yaml:"parameters"`
}
type Skill struct {
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description" yaml:"description"`
	Version     string `json:"version,omitempty" yaml:"version"`
	Trigger     string `json:"trigger,omitempty" yaml:"trigger"`
	System      string `json:"system,omitempty" yaml:"system"`
	Tools       []Tool `json:"tools,omitempty" yaml:"tools"`
	Enabled     bool   `json:"enabled" yaml:"enabled"`
	Runner      string `json:"runner" yaml:"runner"`
}
