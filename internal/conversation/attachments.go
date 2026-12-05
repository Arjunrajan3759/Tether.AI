package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/tether-ai/tether/internal/attachment"
)

var _ attachment.Repository = (*SQLiteStore)(nil)

func (s *SQLiteStore) ConversationExists(ctx context.Context, id string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM conversations WHERE id=?)`, id).Scan(&exists)
	return exists, err
}

func (s *SQLiteStore) InsertAttachment(ctx context.Context, a attachment.Attachment) error {
	if !strings.HasPrefix(a.RelativePath, "attachments/") || path.Clean(a.RelativePath) != a.RelativePath || strings.ContainsAny(a.RelativePath, "\\:") || strings.Contains(a.RelativePath, "..") {
		return fmt.Errorf("invalid attachment relative path")
	}
	parts, err := json.Marshal(a.Extracted)
	if err != nil {
		return err
	}
	if a.Extracted == nil {
		parts = []byte("[]")
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO attachments(id,conversation_id,filename,mime,size_bytes,relative_path,status,error,extracted,created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, a.ID, a.ConversationID, a.Filename, a.Mime, a.SizeBytes, a.RelativePath, a.Status, a.Error, string(parts), a.CreatedAt.UnixNano())
	return err
}

const attachmentColumns = `id,conversation_id,filename,mime,size_bytes,relative_path,status,error,extracted,created_at`

func scanAttachment(row interface{ Scan(...any) error }) (attachment.Attachment, error) {
	var a attachment.Attachment
	var extracted string
	var created int64
	err := row.Scan(&a.ID, &a.ConversationID, &a.Filename, &a.Mime, &a.SizeBytes, &a.RelativePath, &a.Status, &a.Error, &extracted, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return a, attachment.ErrNotFound
	}
	if err != nil {
		return a, err
	}
	err = json.Unmarshal([]byte(extracted), &a.Extracted)
	a.CreatedAt = time.Unix(0, created).UTC()
	return a, err
}

func (s *SQLiteStore) GetAttachment(ctx context.Context, id string) (attachment.Attachment, error) {
	return scanAttachment(s.db.QueryRowContext(ctx, `SELECT `+attachmentColumns+` FROM attachments WHERE id=?`, id))
}

func (s *SQLiteStore) ListAttachments(ctx context.Context, id string) ([]attachment.Attachment, error) {
	return s.listAttachmentRows(ctx, id, true)
}

func (s *SQLiteStore) ListAttachmentFiles(ctx context.Context, id string) ([]attachment.Attachment, error) {
	return s.listAttachmentRows(ctx, id, false)
}

func (s *SQLiteStore) listAttachmentRows(ctx context.Context, id string, content bool) ([]attachment.Attachment, error) {
	columns := attachmentColumns
	if !content {
		columns = strings.Replace(columns, "error,extracted,", "error,'[]',", 1)
	}
	query := `SELECT ` + columns + ` FROM attachments`
	args := []any{}
	if id != "" {
		query += ` WHERE conversation_id=?`
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY created_at,id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []attachment.Attachment{}
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) SetAttachmentStatus(ctx context.Context, id, status, message string) error {
	// State transitions are conditional SQL writes, never read/modify/write races.
	result, err := s.db.ExecContext(ctx, `UPDATE attachments SET status=?,error=? WHERE id=? AND ((status='pending' AND ? IN ('processing','error')) OR (status='processing' AND ? IN ('ready','error')))`, status, message, id, status, status)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return fmt.Errorf("invalid attachment state transition")
	}
	return err
}

func (s *SQLiteStore) RemoveAttachment(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM attachments WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return attachment.ErrNotFound
	}
	return err
}

func (s *SQLiteStore) DeleteConversation(ctx context.Context, id string) error {
	return s.Delete(ctx, id)
}
func (s *SQLiteStore) ClearConversations(ctx context.Context) error { return s.Clear(ctx) }
