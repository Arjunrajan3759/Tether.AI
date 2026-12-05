package conversation

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// SQLiteStore owns the SQL connection. Callers pass the absolute DBPath from
// config.ResolvePaths; this package does not select or relocate the data home.
type SQLiteStore struct{ db *sql.DB }

var _ Store = (*SQLiteStore)(nil)

func Open(ctx context.Context, path string) (*SQLiteStore, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(path) || strings.ContainsRune(path, '\x00') {
		return nil, fmt.Errorf("database path must be an absolute filesystem path from config.ResolvePaths")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	// A URI safely quotes special filename characters on every platform; fixed
	// pragmas apply to every connection, including a connection reopened by sql.DB.
	uriPath := filepath.ToSlash(path)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	uri := url.URL{Scheme: "file", Path: uriPath}
	query := url.Values{}
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "busy_timeout(1500)")
	query.Add("_pragma", "synchronous(FULL)")
	query.Add("_pragma", "secure_delete(1)")
	uri.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connect SQLite: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := repairTitles(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &SQLiteStore{db: db}, nil
}

func (s *SQLiteStore) Close() error { return s.db.Close() }

func (s *SQLiteStore) Create(ctx context.Context, modelID, title string) (Conversation, error) {
	provider, raw, ok := strings.Cut(modelID, "/")
	if !ok || strings.TrimSpace(provider) == "" || strings.TrimSpace(raw) == "" || strings.TrimSpace(modelID) != modelID {
		return Conversation{}, ErrInvalidModelID
	}
	id, err := newID()
	if err != nil {
		return Conversation{}, err
	}
	now := time.Now().UTC()
	if automaticTitle(title, modelID) {
		title = defaultTitle
	}
	conversation := Conversation{ID: id, ModelID: modelID, Title: title, CreatedAt: now, UpdatedAt: now}
	_, err = s.db.ExecContext(ctx, `INSERT INTO conversations(id,model_id,title,created_at,updated_at) VALUES(?,?,?,?,?)`, id, modelID, title, now.UnixNano(), now.UnixNano())
	if err != nil {
		return Conversation{}, fmt.Errorf("create conversation: %w", err)
	}
	return conversation, nil
}

func (s *SQLiteStore) List(ctx context.Context) ([]Conversation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,model_id,title,created_at,updated_at FROM conversations ORDER BY updated_at DESC,id`)
	if err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	defer rows.Close()
	result := []Conversation{}
	for rows.Next() {
		conversation, err := scanConversation(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, conversation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	return result, nil
}

func (s *SQLiteStore) Get(ctx context.Context, id string) (Conversation, []Message, error) {
	// Read metadata and messages from the same SQLite snapshot.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Conversation{}, nil, fmt.Errorf("begin conversation read: %w", err)
	}
	defer tx.Rollback()
	conversation, err := scanConversation(tx.QueryRowContext(ctx, `SELECT id,model_id,title,created_at,updated_at FROM conversations WHERE id=?`, id))
	if err != nil {
		return Conversation{}, nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,role,content,partial,created_at,tool_calls,tool_call_id FROM messages WHERE conversation_id=? ORDER BY sequence`, id)
	if err != nil {
		return Conversation{}, nil, fmt.Errorf("read messages: %w", err)
	}
	defer rows.Close()
	messages := []Message{}
	for rows.Next() {
		var msg Message
		var timestamp int64
		var toolCalls string
		if err := rows.Scan(&msg.ID, &msg.Role, &msg.Content, &msg.Partial, &timestamp, &toolCalls, &msg.ToolCallID); err != nil {
			return Conversation{}, nil, fmt.Errorf("decode message: %w", err)
		}
		msg.CreatedAt = time.Unix(0, timestamp).UTC()
		if err := json.Unmarshal([]byte(toolCalls), &msg.ToolCalls); err != nil {
			return Conversation{}, nil, fmt.Errorf("decode message tools: %w", err)
		}
		messages = append(messages, msg)
	}
	if err := rows.Err(); err != nil {
		return Conversation{}, nil, fmt.Errorf("read messages: %w", err)
	}
	if err := rows.Close(); err != nil {
		return Conversation{}, nil, fmt.Errorf("close messages: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Conversation{}, nil, fmt.Errorf("commit conversation read: %w", err)
	}
	return conversation, messages, nil
}

func (s *SQLiteStore) Append(ctx context.Context, id string, msg Message) error {
	switch msg.Role {
	case "system", "user", "assistant", "tool":
	default:
		return fmt.Errorf("%w: unsupported role %q", ErrInvalidMessage, msg.Role)
	}
	if msg.ID == "" {
		generated, err := newID()
		if err != nil {
			return err
		}
		msg.ID = generated
	}
	if len(msg.ToolCalls) > 0 && msg.Role != "assistant" || msg.ToolCallID != "" && msg.Role != "tool" {
		return fmt.Errorf("%w: tool metadata does not match message role", ErrInvalidMessage)
	}
	encodedCalls, err := json.Marshal(msg.ToolCalls)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMessage, err)
	}
	if msg.ToolCalls == nil {
		encodedCalls = []byte("[]")
	}
	now := time.Now().UTC()
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = now
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin message append: %w", err)
	}
	defer tx.Rollback()
	// Write first to serialize competing writers, and update recency in the same
	// transaction as the insert. A failed insert rolls the timestamp back too.
	result, err := tx.ExecContext(ctx, `UPDATE conversations SET updated_at=MAX(updated_at+1,?) WHERE id=?`, now.UnixNano(), id)
	if err != nil {
		return fmt.Errorf("update conversation recency: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read updated count: %w", err)
	}
	if count == 0 {
		return fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if msg.Role == "user" {
		_, err := tx.ExecContext(ctx, `UPDATE conversations SET title=? WHERE id=? AND `+automaticTitleSQL+` AND NOT EXISTS(SELECT 1 FROM messages WHERE conversation_id=? AND role='user')`, titleFromMessage(msg.Content), id, id)
		if err != nil {
			return fmt.Errorf("name conversation: %w", err)
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO messages(id,conversation_id,role,content,partial,created_at,tool_calls,tool_call_id) VALUES(?,?,?,?,?,?,?,?)`, msg.ID, id, msg.Role, msg.Content, msg.Partial, msg.CreatedAt.UTC().UnixNano(), string(encodedCalls), msg.ToolCallID)
	if err != nil {
		return fmt.Errorf("append message: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit message append: %w", err)
	}
	return nil
}

func scanConversation(row interface{ Scan(...any) error }) (Conversation, error) {
	var conversation Conversation
	var created, updated int64
	err := row.Scan(&conversation.ID, &conversation.ModelID, &conversation.Title, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, fmt.Errorf("decode conversation: %w", err)
	}
	conversation.CreatedAt = time.Unix(0, created).UTC()
	conversation.UpdatedAt = time.Unix(0, updated).UTC()
	return conversation, nil
}

func newID() (string, error) {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", fmt.Errorf("generate ID: %w", err)
	}
	return hex.EncodeToString(data[:]), nil
}
