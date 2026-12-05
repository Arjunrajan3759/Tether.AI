// Package attachment owns portable attachment files and their lifecycle.
// SQL connections and migrations remain exclusively in conversation.
package attachment

import (
	"context"
	"errors"
	"io"
	"time"
)

const DefaultMaxFileBytes int64 = 80 << 20

type ContentPart struct {
	Type     string            `json:"type"`
	Text     string            `json:"text,omitempty"`
	ImageURL string            `json:"image_url,omitempty"`
	Meta     map[string]string `json:"meta,omitempty"`
}

type Attachment struct {
	ID             string        `json:"id"`
	ConversationID string        `json:"conversation_id"`
	Filename       string        `json:"filename"`
	Mime           string        `json:"mime"`
	SizeBytes      int64         `json:"size_bytes"`
	RelativePath   string        `json:"-"`
	Status         string        `json:"status"`
	Error          string        `json:"error,omitempty"`
	Extracted      []ContentPart `json:"extracted"`
	CreatedAt      time.Time     `json:"created_at"`
}

var ErrNotFound = errors.New("attachment not found")

type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }

// Repository is implemented by the existing SQLite owner. Empty conversationID
// in ListAttachments selects all metadata, for coordinated Clear only.
type Repository interface {
	AttachmentUsage(context.Context, string, int64, int64) (StorageUsage, error)
	ConversationExists(context.Context, string) (bool, error)
	InsertAttachment(context.Context, Attachment) error
	GetAttachment(context.Context, string) (Attachment, error)
	ListAttachments(context.Context, string) ([]Attachment, error)
	ListAttachmentFiles(context.Context, string) ([]Attachment, error)
	SetAttachmentStatus(context.Context, string, string, string) error
	RemoveAttachment(context.Context, string) error
	DeleteConversation(context.Context, string) error
	ClearConversations(context.Context) error
	QueuedAttachments(context.Context, []string, int) ([]Attachment, error)
	CompleteAttachment(context.Context, string, []ContentPart, string) error
}

type StorageUsage struct{ ConversationBytes, TotalBytes int64 }

const DefaultMaxTextBytes = 128 << 10
const DefaultMaxPages = 50

type ExtractOptions struct {
	MaxFileBytes   int64
	MaxTextBytes   int
	MaxPages       int
	MaxImageBytes  int64
	MaxImagePixels int64
}

type Extractor interface {
	Name() string
	CanHandle(mime, filename string) bool
	Extract(context.Context, string, ExtractOptions) ([]ContentPart, error)
}

type Upload struct {
	Filename, Mime string
	// -1 means unknown; actual bytes are always checked, independently of Size.
	Size   int64
	Reader io.Reader
}
