package server

import (
	"fmt"
	"strings"

	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/runtime"
	"github.com/tether-ai/tether/internal/skills"
)

func skillPlan(library skills.Registry, line string) ([]runtime.Message, []runtime.Tool, string) {
	prompts := []runtime.Message{}
	tools := []runtime.Tool{}
	if library == nil {
		return prompts, tools, line
	}
	snapshot := library.Snapshot()
	matched, args, invoked := skills.MatchSlash(snapshot, line)
	seen := map[string]bool{}
	for _, skill := range snapshot {
		if !skill.Enabled {
			continue
		}
		// A command's instructions apply only to its invocation. Triggerless
		// fragments remain explicitly always-on; /echo must not steer normal chat.
		if strings.TrimSpace(skill.System) != "" && (skill.Trigger == "" || invoked && skill.Name == matched.Name) {
			prompts = append(prompts, runtime.Message{Role: "system", Content: skill.System})
		}
		for _, tool := range skill.Tools {
			if !seen[tool.Name] {
				seen[tool.Name] = true
				tools = append(tools, runtime.Tool{Name: tool.Name, Description: tool.Description, Parameters: tool.Parameters})
			}
		}
	}
	if invoked {
		prompts = append(prompts, runtime.Message{Role: "system", Content: fmt.Sprintf("The user invoked skill %q with command %s. %s Apply its instructions to the next user message, which contains only the command arguments.", matched.Name, matched.Trigger, matched.Description)})
		return prompts, tools, args
	}
	return prompts, tools, line
}

// Incomplete tool calls or conversations whose capability was disabled still
// retain their visible history, but never send dangling tool protocol messages.
func replayHistory(history []conversation.Message, supportsTools bool) []runtime.Message {
	replayAssistant := map[int]bool{}
	replayResult := map[int]bool{}
	if supportsTools {
		for i, message := range history {
			if message.Role != "assistant" || message.Partial || len(message.ToolCalls) == 0 {
				continue
			}
			available := map[string]int{}
			for j := i + 1; j < len(history) && history[j].Role == "tool"; j++ {
				available[history[j].ToolCallID] = j
			}
			complete := true
			for _, call := range message.ToolCalls {
				_, exists := available[call.ID]
				complete = complete && exists && call.ID != ""
			}
			if complete {
				replayAssistant[i] = true
				for _, call := range message.ToolCalls {
					replayResult[available[call.ID]] = true
				}
			}
		}
	}
	messages := make([]runtime.Message, 0, len(history))
	for i, message := range history {
		wire := runtime.Message{Role: message.Role, Content: message.Content}
		if len(message.ToolCalls) > 0 {
			if replayAssistant[i] {
				wire.ToolCalls = message.ToolCalls
			} else {
				for _, call := range message.ToolCalls {
					wire.Content += fmt.Sprintf("\nTool request %s: %s", call.Function.Name, call.Function.Arguments)
				}
			}
		}
		if message.Role == "tool" {
			if replayResult[i] {
				wire.ToolCallID = message.ToolCallID
			} else {
				wire.Role = "assistant"
				wire.Content = "Tool result: " + message.Content
			}
		}
		messages = append(messages, wire)
	}
	return messages
}

type toolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	IsError    bool   `json:"is_error"`
}

func unavailableToolResult(call runtime.ToolCall) toolResult {
	return toolResult{ToolCallID: call.ID, Name: call.Function.Name, Content: `{"error":{"code":"runner_unavailable","message":"Tool execution is not enabled in this version."}}`, IsError: true}
}
