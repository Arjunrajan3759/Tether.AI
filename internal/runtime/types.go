package runtime

import shared "github.com/tether-ai/tether/internal/types"

type Message struct {
	Role         string        `json:"role"`
	Content      string        `json:"content"`
	ContentParts []ContentPart `json:"-"`
	ToolCalls    []ToolCall    `json:"tool_calls,omitempty"`
	ToolCallID   string        `json:"tool_call_id,omitempty"`
}
type Tool struct {
	Name        string         `json:"name" yaml:"name"`
	Description string         `json:"description" yaml:"description"`
	Parameters  map[string]any `json:"parameters" yaml:"parameters"`
}
type ToolCall = shared.ToolCall
type ChatRequest struct {
	Endpoint    string
	Model       string
	Messages    []Message
	Tools       []Tool
	Temperature *float64
}
type Chunk struct {
	Content   string
	ToolCalls []ToolCall
	Err       error
	Done      bool
}
