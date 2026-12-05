package conversation

import (
	"context"
	"fmt"

	"github.com/tether-ai/tether/internal/attachment"
)

// Aggregate without loading image/text JSON into Go. Reservations are supplied
// by the filesystem service; SQLite ownership and quota policy stay separate.
func (s *SQLiteStore) AttachmentUsage(ctx context.Context, id string, textAllowance, imageAllowance int64) (attachment.StorageUsage, error) {
	var usage attachment.StorageUsage
	if textAllowance < 1 || imageAllowance < 1 || textAllowance > 1<<30 || imageAllowance > 1<<30 {
		return usage, fmt.Errorf("invalid attachment allowances")
	}
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(CASE WHEN conversation_id=? THEN charge ELSE 0 END),0), COALESCE(SUM(charge),0)
		FROM (SELECT conversation_id, size_bytes + MAX(length(CAST(extracted AS BLOB)), CASE WHEN mime IN ('image/png','image/jpeg','image/gif','image/webp') THEN ? ELSE ? END) AS charge FROM attachments)`, id, imageAllowance, textAllowance).Scan(&usage.ConversationBytes, &usage.TotalBytes)
	return usage, err
}
