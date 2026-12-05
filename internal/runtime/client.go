package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type Client interface {
	ChatCompletion(context.Context, ChatRequest) (<-chan Chunk, error)
}
type OpenAIClient struct{ HTTPClient *http.Client }

var _ Client = (*OpenAIClient)(nil)

func (c *OpenAIClient) ChatCompletion(ctx context.Context, req ChatRequest) (<-chan Chunk, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(req.Endpoint)
	if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.Host == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, fmt.Errorf("invalid inference endpoint")
	}
	if req.Model == "" {
		return nil, fmt.Errorf("model is required")
	}
	if err := validateContent(req.Messages); err != nil {
		return nil, err
	}
	definitions, allowed, err := prepareTools(req.Tools)
	if err != nil {
		return nil, err
	}
	payload := struct {
		Model       string     `json:"model"`
		Messages    []Message  `json:"messages"`
		Stream      bool       `json:"stream"`
		Temperature *float64   `json:"temperature,omitempty"`
		Tools       []wireTool `json:"tools,omitempty"`
	}{req.Model, req.Messages, true, req.Temperature, definitions}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint.String(), "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	upstream.Header.Set("Content-Type", "application/json")
	upstream.Header.Set("Accept", "text/event-stream")
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	response, err := client.Do(upstream)
	if err != nil {
		return nil, fmt.Errorf("provider request failed: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, fmt.Errorf("provider returned HTTP %d", response.StatusCode)
	}
	if !strings.HasPrefix(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		_ = response.Body.Close()
		return nil, fmt.Errorf("provider did not return an SSE stream")
	}
	chunks := make(chan Chunk)
	go func() {
		defer close(chunks)
		defer response.Body.Close()
		emit := func(chunk Chunk) bool {
			select {
			case chunks <- chunk:
				return true
			case <-ctx.Done():
				return false
			}
		}
		scanner := bufio.NewScanner(response.Body)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		data := []string{}
		finished := false
		var tools toolAccumulator
		finish := func() bool {
			if err := tools.validate(allowed); err != nil {
				_ = emit(Chunk{Err: err})
				return false
			}
			_ = emit(Chunk{Done: true})
			return false
		}
		dispatch := func() bool {
			if len(data) == 0 {
				return true
			}
			event := strings.Join(data, "\n")
			data = data[:0]
			if strings.TrimSpace(event) == "[DONE]" {
				return finish()
			}
			var packet struct {
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
				Choices []struct {
					Delta struct {
						Content   string      `json:"content"`
						ToolCalls []toolDelta `json:"tool_calls"`
					} `json:"delta"`
					FinishReason *string `json:"finish_reason"`
				} `json:"choices"`
			}
			if err := json.Unmarshal([]byte(event), &packet); err != nil {
				_ = emit(Chunk{Err: fmt.Errorf("invalid provider stream JSON: %w", err)})
				return false
			}
			if packet.Error != nil {
				_ = emit(Chunk{Err: fmt.Errorf("provider stream error: %s", packet.Error.Message)})
				return false
			}
			if len(packet.Choices) == 0 {
				return true
			}
			choice := packet.Choices[0]
			if len(choice.Delta.ToolCalls) > 0 {
				if len(allowed) == 0 {
					_ = emit(Chunk{Err: fmt.Errorf("provider requested tools that were not offered")})
					return false
				}
				calls, err := tools.merge(choice.Delta.ToolCalls)
				if err != nil {
					_ = emit(Chunk{Err: err})
					return false
				}
				if !emit(Chunk{ToolCalls: calls}) {
					return false
				}
			}
			if choice.Delta.Content != "" && !emit(Chunk{Content: choice.Delta.Content}) {
				return false
			}
			if choice.FinishReason != nil {
				finished = true
			}
			return true
		}
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" {
				if !dispatch() {
					return
				}
				continue
			}
			if strings.HasPrefix(line, "data:") {
				value := strings.TrimPrefix(line, "data:")
				value = strings.TrimPrefix(value, " ")
				data = append(data, value)
			}
		}
		if ctx.Err() != nil {
			return
		}
		if err := scanner.Err(); err != nil {
			_ = emit(Chunk{Err: fmt.Errorf("read provider stream: %w", err)})
			return
		}
		if !dispatch() {
			return
		}
		if finished {
			_ = finish()
		} else {
			_ = emit(Chunk{Err: io.ErrUnexpectedEOF})
		}
	}()
	return chunks, nil
}
