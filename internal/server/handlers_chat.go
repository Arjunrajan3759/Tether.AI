package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/tether-ai/tether/internal/attachment"
	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/runtime"
)

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	if s.options.Store == nil || s.options.Runtime == nil || s.options.Resolver == nil {
		writeError(w, 503, "chat_unavailable", "chat dependencies are unavailable")
		return
	}
	var request struct {
		ConversationID string `json:"conversation_id"`
		Message        string `json:"message"`
	}
	if err := decodeRequest(w, r, &request); err != nil || request.ConversationID == "" || strings.TrimSpace(request.Message) == "" {
		writeError(w, 400, "invalid_request", "conversation_id and a nonempty message are required")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	s.activeMu.Lock()
	if s.active[request.ConversationID] != nil || s.clearing || s.deleting[request.ConversationID] {
		s.activeMu.Unlock()
		writeError(w, 409, "conversation_busy", "a response is already running for this conversation")
		return
	}
	activity := &chatActivity{cancel: cancel, done: make(chan struct{})}
	s.active[request.ConversationID] = activity
	s.activeMu.Unlock()
	defer func() {
		s.activeMu.Lock()
		delete(s.active, request.ConversationID)
		close(activity.done)
		s.activeMu.Unlock()
	}()
	metadata, history, err := s.options.Store.Get(ctx, request.ConversationID)
	if err != nil {
		s.storeError(w, err)
		return
	}
	if _, ok := w.(http.Flusher); !ok {
		writeError(w, 500, "stream_unavailable", "streaming is unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	controller := http.NewResponseController(w)
	if err := controller.Flush(); err != nil {
		return
	}
	event := func(name string, value any) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		_ = controller.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data); err != nil {
			return err
		}
		return controller.Flush()
	}
	streamError := func(code, message string) { _ = event("error", map[string]string{"code": code, "message": message}) }
	model, err := s.options.Resolver.Resolve(ctx, metadata.ModelID, s.options.Timeout)
	if err != nil {
		streamError("provider_error", "the conversation's model is unavailable")
		return
	}
	messages, tools, userContent := skillPlan(s.options.Skills, request.Message)
	supportsTools := model.SupportsTools()
	if configured, ok := s.options.ToolSupport[metadata.ModelID]; ok {
		supportsTools = configured
	}
	if !supportsTools {
		tools = nil
	}
	messages = append(messages, replayHistory(history, supportsTools)...)
	if s.options.Attachments != nil && attachmentLoopback(r) {
		files, err := s.options.Attachments.List(ctx, metadata.ID)
		if err != nil {
			streamError("attachment_storage_error", "could not load conversation attachments")
			return
		}
		budget := s.options.MaxAttachmentPromptBytes
		if budget == 0 {
			budget = attachment.DefaultMaxTextBytes
		}
		contextFiles, images, err := attachment.ImagePlan(files, s.vision.Capable(metadata.ModelID, model))
		if err != nil {
			streamError("attachment_image_error", err.Error())
			return
		}
		block := attachment.Prompt(contextFiles, budget)
		if len(images) > 0 {
			parts := []runtime.ContentPart{{Type: "text", Text: block}}
			for _, part := range images {
				parts = append(parts, runtime.ContentPart{Type: "image_url", ImageURL: &runtime.ImageURL{URL: part.ImageURL}})
			}
			messages = append(messages, runtime.Message{Role: "user", ContentParts: parts})
		} else if block != "" {
			messages = append(messages, runtime.Message{Role: "user", Content: block})
		}
	}
	messages = append(messages, runtime.Message{Role: "user", Content: userContent})
	if err := s.options.Store.Append(ctx, metadata.ID, conversation.Message{Role: "user", Content: request.Message}); err != nil {
		streamError("storage_error", "could not save the user message")
		return
	}
	var content strings.Builder
	toolCalls := []runtime.ToolCall{}
	saved := false
	persist := func(partial bool) error {
		if saved {
			return nil
		}
		saved = true
		// Disconnect cancels inference immediately, but persistence gets its own
		// bounded lifetime so the partial response survives a closed browser tab.
		saveCtx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
		defer stop()
		return s.options.Store.Append(saveCtx, metadata.ID, conversation.Message{Role: "assistant", Content: content.String(), Partial: partial, ToolCalls: toolCalls})
	}
	defer func() {
		if !saved {
			if err := persist(true); err != nil {
				slog.Error("could not save partial response", "conversation", metadata.ID, "error", err)
			}
		}
	}()
	fail := func(message string) {
		cancel()
		if err := persist(true); err != nil {
			streamError("storage_error", "could not save the partial response")
			return
		}
		streamError("provider_error", message)
	}
	chunks, err := s.options.Runtime.ChatCompletion(ctx, runtime.ChatRequest{Endpoint: model.Endpoint(), Model: model.RawID(), Messages: messages, Tools: tools})
	if err != nil {
		fail(err.Error())
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case chunk, ok := <-chunks:
			if !ok {
				fail(io.ErrUnexpectedEOF.Error())
				return
			}
			if chunk.Err != nil {
				fail(chunk.Err.Error())
				return
			}
			if chunk.Content != "" {
				content.WriteString(chunk.Content)
				if err := event("token", map[string]string{"content": chunk.Content}); err != nil {
					cancel()
					return
				}
			}
			for _, call := range chunk.ToolCalls {
				if call.ID == "" {
					continue
				}
				found := false
				for i, existing := range toolCalls {
					if existing.ID == call.ID {
						toolCalls[i] = call
						found = true
						break
					}
				}
				if !found {
					toolCalls = append(toolCalls, call)
				}
				if err := event("tool_call", call); err != nil {
					cancel()
					return
				}
			}
			if chunk.Done {
				if err := persist(false); err != nil {
					streamError("storage_error", "could not save the assistant response")
					return
				}
				// This phase exposes the tool surface only. Every request receives
				// an explicit tool error; no arbitrary script or follow-up loop runs.
				for _, call := range toolCalls {
					result := unavailableToolResult(call)
					saveCtx, stop := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
					err := s.options.Store.Append(saveCtx, metadata.ID, conversation.Message{Role: "tool", ToolCallID: call.ID, Content: result.Content})
					stop()
					if err != nil {
						streamError("storage_error", "could not save the tool result")
						return
					}
					if err := event("tool_result", result); err != nil {
						return
					}
				}
				_ = event("done", map[string]any{})
				return
			}
		}
	}
}
