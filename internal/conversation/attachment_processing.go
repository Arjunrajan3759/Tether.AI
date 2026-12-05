package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tether-ai/tether/internal/attachment"
)

func (s *SQLiteStore) QueuedAttachments(ctx context.Context, media []string, limit int) ([]attachment.Attachment, error) {
	if len(media) == 0 {
		return []attachment.Attachment{}, nil
	}
	if len(media) > 32 || limit < 1 || limit > 32 {
		return nil, fmt.Errorf("invalid extraction queue query")
	}
	args := make([]any, 0, len(media)+1)
	for _, mime := range media {
		args = append(args, mime)
	}
	args = append(args, limit)
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(media)), ",")
	rows, err := s.db.QueryContext(ctx, `SELECT `+attachmentColumns+` FROM attachments WHERE status IN ('pending','processing') AND mime IN (`+placeholders+`) ORDER BY created_at,id LIMIT ?`, args...)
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

func (s *SQLiteStore) CompleteAttachment(ctx context.Context, id string, parts []attachment.ContentPart, message string) error {
	status := "ready"
	if message != "" {
		status = "error"
		parts = []attachment.ContentPart{}
	}
	if parts == nil {
		parts = []attachment.ContentPart{}
	}
	encoded, err := json.Marshal(parts)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `UPDATE attachments SET status=?,extracted=?,error=? WHERE id=? AND status='processing'`, status, string(encoded), message, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return fmt.Errorf("attachment is no longer processing")
	}
	return err
}
