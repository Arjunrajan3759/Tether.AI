package conversation

import (
	"context"
	"database/sql"
	"fmt"
)

const SchemaVersion = 3

type migration func(context.Context, *sql.Tx) error

func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version > SchemaVersion {
		return fmt.Errorf("%w: database=%d supported=%d", ErrSchemaTooNew, version, SchemaVersion)
	}
	if version < 0 {
		return fmt.Errorf("invalid database schema version %d", version)
	}
	migrations := []migration{migrateV1, migrateV2, migrateV3}
	for version < SchemaVersion {
		if err := migrations[version](ctx, tx); err != nil {
			return fmt.Errorf("migrate schema to version %d: %w", version+1, err)
		}
		version++
		// version is an internal migration number, never caller-controlled SQL.
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
			return fmt.Errorf("write schema version: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migrations: %w", err)
	}
	return nil
}

func migrateV1(ctx context.Context, tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE conversations (
   id TEXT PRIMARY KEY NOT NULL CHECK(length(id)>0),
   model_id TEXT NOT NULL CHECK(instr(model_id,'/')>1 AND length(model_id)>instr(model_id,'/')),
   title TEXT NOT NULL,
   created_at INTEGER NOT NULL,
   updated_at INTEGER NOT NULL
  )`,
		`CREATE TABLE messages (
   sequence INTEGER PRIMARY KEY AUTOINCREMENT,
   id TEXT NOT NULL UNIQUE CHECK(length(id)>0),
   conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE RESTRICT,
   role TEXT NOT NULL CHECK(role IN ('system','user','assistant','tool')),
   content TEXT NOT NULL,
   partial INTEGER NOT NULL DEFAULT 0 CHECK(partial IN (0,1)),
   created_at INTEGER NOT NULL
  )`,
		`CREATE INDEX messages_conversation_sequence ON messages(conversation_id,sequence)`,
		`CREATE INDEX conversations_updated_at ON conversations(updated_at DESC,id)`,
		// Model changes always create a conversation. There is deliberately no
		// mutation method, and direct SQL cannot bypass the same invariant.
		`CREATE TRIGGER conversations_model_immutable BEFORE UPDATE OF model_id ON conversations
   WHEN NEW.model_id IS NOT OLD.model_id
   BEGIN SELECT RAISE(ABORT,'conversation model_id is immutable'); END`,
	}
	for _, statement := range statements {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}
