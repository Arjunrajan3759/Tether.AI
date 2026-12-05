package conversation

import (
	"context"
	"database/sql"
)

func migrateV3(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE attachments (
 id TEXT PRIMARY KEY NOT NULL CHECK(length(id)=32),
 conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE RESTRICT,
 filename TEXT NOT NULL,
 mime TEXT NOT NULL,
 size_bytes INTEGER NOT NULL CHECK(size_bytes>=0),
 relative_path TEXT NOT NULL UNIQUE CHECK(relative_path LIKE 'attachments/%' AND instr(relative_path,'..')=0 AND instr(relative_path,':')=0 AND instr(relative_path,char(92))=0),
 status TEXT NOT NULL CHECK(status IN ('pending','processing','ready','error')),
 error TEXT NOT NULL DEFAULT '',
 extracted TEXT NOT NULL DEFAULT '[]',
 created_at INTEGER NOT NULL
 );
 CREATE INDEX attachments_conversation ON attachments(conversation_id,created_at,id);`)
	return err
}
