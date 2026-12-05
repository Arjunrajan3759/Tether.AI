package conversation

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"unicode"
)

const defaultTitle = "New chat"

// titleFromMessage is local and deterministic: naming a chat never requires
// extra inference or changing its saved message text.
func titleFromMessage(content string) string {
	content = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, content)
	content = strings.Join(strings.Fields(content), " ")
	if content == "" {
		return defaultTitle
	}
	characters := []rune(content)
	if len(characters) <= 60 {
		return content
	}
	end := 59
	for i := end; i >= 30; i-- {
		if unicode.IsSpace(characters[i]) {
			end = i
			break
		}
	}
	return string(characters[:end]) + "…"
}

// These values identify defaults emitted by old clients as well as new chats.
const automaticTitleSQL = `(title='' OR title='New chat' OR title=model_id OR title=substr(model_id,instr(model_id,'/')+1))`

func automaticTitle(title, modelID string) bool {
	_, raw, _ := strings.Cut(modelID, "/")
	return title == "" || title == defaultTitle || title == modelID || title == raw
}

// repairTitles upgrades legacy model-name defaults without changing timestamps,
// model IDs, message data, schema, or explicitly supplied custom titles.
func repairTitles(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin conversation title repair: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE((SELECT content FROM messages WHERE conversation_id=conversations.id AND role='user' ORDER BY sequence LIMIT 1),'') FROM conversations WHERE `+automaticTitleSQL)
	if err != nil {
		return fmt.Errorf("read default conversation titles: %w", err)
	}
	type entry struct{ id, title string }
	updates := []entry{}
	for rows.Next() {
		var id, content string
		if err := rows.Scan(&id, &content); err != nil {
			rows.Close()
			return err
		}
		updates = append(updates, entry{id: id, title: titleFromMessage(content)})
	}
	err = rows.Err()
	closeErr := rows.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	for _, update := range updates {
		if _, err := tx.ExecContext(ctx, `UPDATE conversations SET title=? WHERE id=? AND title<>?`, update.title, update.id, update.title); err != nil {
			return fmt.Errorf("repair conversation title: %w", err)
		}
	}
	return tx.Commit()
}
