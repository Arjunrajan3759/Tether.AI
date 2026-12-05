package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClientFunctionToolsAndFragments(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Tools []wireTool `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if len(request.Tools) != 1 || request.Tools[0].Type != "function" || request.Tools[0].Function.Name != "echo_text" || request.Tools[0].Function.Parameters["type"] != "object" {
			t.Errorf("wire tools: %+v", request.Tools)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"echo_","arguments":"{\"text\":"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"text","arguments":"\"hello\"}"}}]},"finish_reason":"tool_calls"}]}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", frame)
			w.(http.Flusher).Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	chunks, err := (&OpenAIClient{}).ChatCompletion(ctx, ChatRequest{Endpoint: fixture.URL, Model: "echo", Tools: []Tool{{Name: "echo_text", Description: "Echo", Parameters: map[string]any{"type": "object"}}}})
	if err != nil {
		t.Fatal(err)
	}
	updates := 0
	done := false
	var last ToolCall
	for chunk := range chunks {
		if chunk.Err != nil {
			t.Fatal(chunk.Err)
		}
		if len(chunk.ToolCalls) > 0 {
			updates++
			last = chunk.ToolCalls[0]
		}
		done = done || chunk.Done
	}
	if updates != 2 || !done || last.ID != "call_1" || last.Function.Name != "echo_text" || last.Function.Arguments != `{"text":"hello"}` {
		t.Fatalf("tool assembly: %+v updates=%d done=%v", last, updates, done)
	}
}

func TestToolAccumulatorValidationAndIsolation(t *testing.T) {
	for _, tc := range []struct{ name, id, tool, args string }{
		{"unknown", "call_1", "not_offered", `{}`},
		{"missing-id", "", "echo", `{}`},
		{"invalid-json", "call_1", "echo", `{"text":`},
		{"non-object", "call_1", "echo", `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var accumulator toolAccumulator
			delta := toolDelta{ID: tc.id}
			delta.Function.Name = tc.tool
			delta.Function.Arguments = tc.args
			if _, err := accumulator.merge([]toolDelta{delta}); err != nil {
				t.Fatal(err)
			}
			if err := accumulator.validate(map[string]bool{"echo": true}); err == nil {
				t.Fatal("invalid call accepted")
			}
		})
	}
	var accumulator toolAccumulator
	first := toolDelta{ID: "first"}
	first.Function.Name = "echo"
	first.Function.Arguments = `{}`
	before, err := accumulator.merge([]toolDelta{first})
	if err != nil {
		t.Fatal(err)
	}
	before[0].Function.Name = "changed"
	if accumulator.snapshot()[0].Function.Name != "echo" {
		t.Fatal("snapshot aliases tool state")
	}
	index := 32
	if _, err := accumulator.merge([]toolDelta{{Index: &index}}); err == nil {
		t.Fatal("unbounded tool index accepted")
	}
}
