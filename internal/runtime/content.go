package runtime

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

const MaxImagesPerRequest = 8
const MaxImageBytes = 512 << 10

type ImageURL struct {
	URL string `json:"url"`
}
type ContentPart struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

// Ordinary messages retain their existing string content on the wire. Only
// explicitly assembled multimodal messages use OpenAI content-part arrays.
func (m Message) MarshalJSON() ([]byte, error) {
	var content any = m.Content
	if len(m.ContentParts) > 0 {
		content = m.ContentParts
	}
	return json.Marshal(struct {
		Role       string     `json:"role"`
		Content    any        `json:"content"`
		ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
		ToolCallID string     `json:"tool_call_id,omitempty"`
	}{m.Role, content, m.ToolCalls, m.ToolCallID})
}

func (m *Message) UnmarshalJSON(data []byte) error {
	var wire struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		ToolCalls  []ToolCall      `json:"tool_calls"`
		ToolCallID string          `json:"tool_call_id"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*m = Message{Role: wire.Role, ToolCalls: wire.ToolCalls, ToolCallID: wire.ToolCallID}
	if len(wire.Content) > 0 && wire.Content[0] == '[' {
		return json.Unmarshal(wire.Content, &m.ContentParts)
	}
	if len(wire.Content) == 0 {
		return nil
	}
	return json.Unmarshal(wire.Content, &m.Content)
}

func validateContent(messages []Message) error {
	images := 0
	for _, message := range messages {
		if len(message.ContentParts) == 0 {
			continue
		}
		if message.Role != "user" || message.Content != "" || len(message.ContentParts) > MaxImagesPerRequest+1 {
			return fmt.Errorf("invalid multimodal message")
		}
		for _, part := range message.ContentParts {
			switch part.Type {
			case "text":
				if part.ImageURL != nil || len(part.Text) > 1<<20 {
					return fmt.Errorf("invalid text content part")
				}
			case "image_url":
				images++
				if images > MaxImagesPerRequest || part.ImageURL == nil || part.Text != "" {
					return fmt.Errorf("image count limit exceeded")
				}
				const prefix = "data:image/jpeg;base64,"
				if !strings.HasPrefix(part.ImageURL.URL, prefix) {
					return fmt.Errorf("image content must be a normalized JPEG data URL")
				}
				data := strings.TrimPrefix(part.ImageURL.URL, prefix)
				if len(data) > base64.StdEncoding.EncodedLen(MaxImageBytes) {
					return fmt.Errorf("image content byte limit exceeded")
				}
				decoded, err := base64.StdEncoding.DecodeString(data)
				if err != nil || len(decoded) < 3 || len(decoded) > MaxImageBytes || decoded[0] != 255 || decoded[1] != 216 || decoded[2] != 255 {
					return fmt.Errorf("invalid image content data")
				}
			default:
				return fmt.Errorf("unsupported content part")
			}
		}
	}
	return nil
}
