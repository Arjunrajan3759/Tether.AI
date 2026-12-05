package runtime

import (
	"encoding/json"
	"fmt"
	"sort"
)

type toolDelta struct {
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type toolAccumulator struct {
	calls map[int]ToolCall
	bytes int
}

func (a *toolAccumulator) merge(deltas []toolDelta) ([]ToolCall, error) {
	if a.calls == nil {
		a.calls = map[int]ToolCall{}
	}
	for position, delta := range deltas {
		index := position
		if delta.Index != nil {
			index = *delta.Index
		}
		if index < 0 || index >= 32 {
			return nil, fmt.Errorf("provider tool index exceeds the limit")
		}
		call := a.calls[index]
		if delta.Type != "" && delta.Type != "function" {
			return nil, fmt.Errorf("unsupported tool call type")
		}
		call.Type = "function"
		if delta.ID != "" {
			if call.ID != "" && call.ID != delta.ID {
				return nil, fmt.Errorf("provider changed a tool call ID")
			}
			call.ID = delta.ID
		}
		if len(call.ID) > 256 {
			return nil, fmt.Errorf("provider tool call ID exceeds the limit")
		}
		a.bytes += len(delta.Function.Name) + len(delta.Function.Arguments)
		if a.bytes > 1<<20 {
			return nil, fmt.Errorf("provider tool arguments exceed the limit")
		}
		call.Function.Name += delta.Function.Name
		call.Function.Arguments += delta.Function.Arguments
		a.calls[index] = call
	}
	return a.snapshot(), nil
}

func (a *toolAccumulator) snapshot() []ToolCall {
	indexes := make([]int, 0, len(a.calls))
	for index := range a.calls {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	calls := make([]ToolCall, 0, len(indexes))
	for _, index := range indexes {
		calls = append(calls, a.calls[index])
	}
	return calls
}

func (a *toolAccumulator) validate(allowed map[string]bool) error {
	seen := map[string]bool{}
	for _, call := range a.snapshot() {
		if call.ID == "" || seen[call.ID] || !allowed[call.Function.Name] {
			return fmt.Errorf("provider returned an unknown or invalid tool call")
		}
		var arguments map[string]json.RawMessage
		if err := json.Unmarshal([]byte(call.Function.Arguments), &arguments); err != nil || arguments == nil {
			return fmt.Errorf("provider tool arguments must be a JSON object")
		}
		seen[call.ID] = true
	}
	return nil
}

type wireTool struct {
	Type     string `json:"type"`
	Function Tool   `json:"function"`
}

func prepareTools(tools []Tool) ([]wireTool, map[string]bool, error) {
	definitions := make([]wireTool, 0, len(tools))
	allowed := map[string]bool{}
	for _, tool := range tools {
		if tool.Name == "" || tool.Parameters == nil || allowed[tool.Name] {
			return nil, nil, fmt.Errorf("invalid or duplicate tool definition")
		}
		allowed[tool.Name] = true
		definitions = append(definitions, wireTool{Type: "function", Function: tool})
	}
	return definitions, allowed, nil
}
