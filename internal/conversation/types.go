package conversation

import (
	"time"

	shared "github.com/tether-ai/tether/internal/types"
)

type Conversation struct {
	ID        string    `json:"id"`
	ModelID   string    `json:"model_id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
type Message struct {
	ToolCalls  []shared.ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string            `json:"tool_call_id,omitempty"`
	ID         string            `json:"id"`
	Role       string            `json:"role"`
	Content    string            `json:"content"`
	Partial    bool              `json:"partial,omitempty"`
	CreatedAt  time.Time         `json:"created_at"`
}
