package conversation

import (
	"context"
	"database/sql"
)

func migrateV2(ctx context.Context, tx *sql.Tx) error {
	for _, statement := range []string{
		`ALTER TABLE messages ADD COLUMN tool_calls TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE messages ADD COLUMN tool_call_id TEXT NOT NULL DEFAULT ''`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}
