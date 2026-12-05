package conversation

import (
	"context"
	"errors"
)

var (
	ErrNotFound       = errors.New("conversation not found")
	ErrInvalidModelID = errors.New("model ID must contain a provider namespace and a raw ID")
	ErrInvalidMessage = errors.New("invalid message")
	ErrSchemaTooNew   = errors.New("database schema is newer than this binary supports")
)

type Store interface {
	// ModelID is fixed when Create succeeds; model switches create a new record.
	Create(ctx context.Context, modelID, title string) (Conversation, error)
	List(ctx context.Context) ([]Conversation, error)
	Get(ctx context.Context, id string) (Conversation, []Message, error)
	Append(ctx context.Context, id string, msg Message) error
}

// Deleter is the explicit permanent-removal surface, separate from chat storage.
type Deleter interface {
	Delete(ctx context.Context, id string) error
	Clear(ctx context.Context) error
}
