package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/discovery"
)

func TestDeleteCancelsStreamAndRemovesContext(t *testing.T) {
	cancelled := make(chan struct{})
	started := make(chan struct{})
	api, store := chatFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(cancelled)
	})
	conv := createChat(t, api.URL, "fixture/echo")
	stream := streamChat(t, api.URL, conv.ID)
	defer stream.Body.Close()
	// The SSE handler flushes headers before resolving/calling the provider.
	// Wait for actual inference so deletion cannot win before the fixture starts.
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("inference did not start")
	}
	// The actual DELETE endpoint is exercised with curl before UI integration.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "curl", "--silent", "--show-error", "--fail", "--max-time", "8", "-X", "DELETE", api.URL+"/api/conversations/"+conv.ID).CombinedOutput()
	if err != nil {
		t.Fatalf("curl delete: %v %s", err, output)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("inference not cancelled")
	}
	io.Copy(io.Discard, stream.Body)
	if _, _, err := store.Get(context.Background(), conv.ID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatal("deleted history still exists")
	}
	response, err := http.Get(api.URL + "/api/conversations/" + conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 404 {
		t.Fatal("deleted API still accessible")
	}
	createChat(t, api.URL, "fixture/echo")
	request, _ := http.NewRequest(http.MethodDelete, api.URL+"/api/conversations", nil)
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal("clear failed")
	}
	list, err := store.List(context.Background())
	if err != nil || len(list) != 0 {
		t.Fatal("clear did not remove all chats")
	}
}

type delayedResolver struct {
	entered chan struct{}
	release chan struct{}
}

func (d delayedResolver) Resolve(ctx context.Context, id string, timeout time.Duration) (discovery.Model, error) {
	close(d.entered)
	select {
	case <-d.release:
		return discovery.Model{ID: id}, nil
	case <-ctx.Done():
		return discovery.Model{}, ctx.Err()
	}
}

func TestClearRejectsCreationThatStartedBeforeDeletion(t *testing.T) {
	store, err := conversation.Open(context.Background(), filepath.Join(t.TempDir(), "tether.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	resolver := delayedResolver{entered: make(chan struct{}), release: make(chan struct{})}
	api := httptest.NewServer(New(Options{Store: store, Resolver: resolver}))
	defer api.Close()
	defer func() {
		select {
		case <-resolver.release:
		default:
			close(resolver.release)
		}
	}()
	created := make(chan int, 1)
	go func() {
		response, err := http.Post(api.URL+"/api/conversations", "application/json", strings.NewReader(`{"model_id":"fixture/echo"}`))
		if err != nil {
			created <- 0
			return
		}
		defer response.Body.Close()
		created <- response.StatusCode
	}()
	select {
	case <-resolver.entered:
	case <-time.After(time.Second):
		t.Fatal("creation did not enter discovery")
	}
	request, _ := http.NewRequest(http.MethodDelete, api.URL+"/api/conversations", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		close(resolver.release)
		t.Fatal(err)
	}
	response.Body.Close()
	close(resolver.release)
	if response.StatusCode != 200 {
		t.Fatal("clear failed")
	}
	select {
	case status := <-created:
		if status != 409 {
			t.Fatalf("stale creation survived clear: %d", status)
		}
	case <-time.After(time.Second):
		t.Fatal("creation did not finish")
	}
	list, err := store.List(context.Background())
	if err != nil || len(list) != 0 {
		t.Fatal("cleared chat list was recreated")
	}
}
