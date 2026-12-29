package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	"google.golang.org/protobuf/proto"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	"github.com/leapmux/leapmux/internal/tabcreation"
	"github.com/leapmux/leapmux/internal/util/sqlitedb"
	"github.com/leapmux/leapmux/internal/util/userid"
	workerconfig "github.com/leapmux/leapmux/internal/worker/config"
	workerdb "github.com/leapmux/leapmux/internal/worker/db"
	db "github.com/leapmux/leapmux/internal/worker/generated/db"

	// It installs the counter behind messages.notification_entry_count. Without it,
	// SQLite stores 0 for every imported message.
	_ "github.com/leapmux/leapmux/internal/worker/agent"
)

// chatTables are the tables that hold one chat, with the column that names its
// agent. The agents come first because the others refer to them.
var chatTables = []struct{ name, key, counted string }{
	{"agents", "id", "chats and subagents"},
	{"messages", "agent_id", "messages"},
	// Without the retractions, a resumed provider could write a withdrawn message again.
	{"agent_message_retractions", "agent_id", ""},
	{"agent_turn_ends", "agent_id", ""},
	{"agent_todos", "agent_id", "to-dos"},
	{"agent_background_tasks", "owner_agent_id", "background tasks"},
}

// importWorker copies the chats that the Hub part published to this Worker, in
// one transaction.
func importWorker(ctx context.Context, oldWorker, newDir, in string) (*report, error) {
	moved, err := readTransfer(in)
	if err != nil {
		return nil, err
	}
	owner, ok := userid.New(moved.OwnerID)
	if !ok {
		return nil, fmt.Errorf("%s names no owner", in)
	}
	cfg := &workerconfig.Config{DataDir: newDir}
	state, err := cfg.LoadState()
	if err != nil {
		return nil, fmt.Errorf("read the new Worker's registration: %w", err)
	}
	if !state.Registered() {
		return nil, fmt.Errorf("%s holds no registered Worker", newDir)
	}

	temp, err := os.MkdirTemp("", "leapmux-import-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	copied, err := copyDatabase(oldWorker, temp)
	if err != nil {
		return nil, err
	}

	database, err := workerdb.Open(cfg.DBPath(), sqlitedb.Config{MaxConns: 1})
	if err != nil {
		return nil, err
	}
	defer func() { _ = database.Close() }()
	if err := workerdb.Migrate(ctx, database); err != nil {
		return nil, err
	}
	// ATTACH belongs to one connection and cannot run inside a transaction.
	conn, err := database.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS old", copied); err != nil {
		return nil, fmt.Errorf("open the old Worker database: %w", err)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	copies := make([]string, len(chatTables))
	for i, table := range chatTables {
		if copies[i], err = copyStatement(ctx, tx, table.name, table.key); err != nil {
			return nil, fmt.Errorf("prepare the copy of %s: %w", table.name, err)
		}
	}
	queries, result := db.New(tx), newReport()
	for _, chat := range moved.Chats {
		if chat.WorkerID != state.WorkerID {
			result.skipped["chat of another Worker"]++
			continue
		}
		if _, err := queries.GetAgentID(ctx, chat.AgentID); err == nil {
			result.present["chats"]++
			continue
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		for i, table := range chatTables {
			done, err := tx.ExecContext(ctx, copies[i], chat.AgentID)
			if err != nil {
				return nil, fmt.Errorf("copy %s of chat %s: %w", table.name, chat.AgentID, err)
			}
			count, err := done.RowsAffected()
			if err != nil {
				return nil, err
			}
			if i == 0 && count == 0 {
				return nil, fmt.Errorf("chat %s is not in %s; use the same file as the Hub part", chat.AgentID, oldWorker)
			}
			if table.counted != "" && count > 0 {
				result.copied[table.counted] += int(count)
			}
		}
		if err := recordCreation(ctx, queries, owner, chat); err != nil {
			return nil, fmt.Errorf("record chat %s: %w", chat.AgentID, err)
		}
	}
	return result, tx.Commit()
}

// recordCreation writes the row that proves that the Hub hosts the chat on this
// Worker. Without it, the Worker refuses to start the agent.
func recordCreation(ctx context.Context, queries *db.Queries, owner userid.UserID, chat publishedChat) error {
	publication := &leapmuxv1.TabPublication{}
	if err := proto.Unmarshal(chat.Request, publication); err != nil {
		return err
	}
	hash, err := tabcreation.Fingerprint(publication)
	if err != nil {
		return err
	}
	return queries.InsertTabCreation(ctx, db.InsertTabCreationParams{
		UserID: owner.String(), WorkerID: chat.WorkerID, TabID: chat.AgentID,
		TabType: int64(leapmuxv1.TabType_TAB_TYPE_AGENT), RequestHash: hash,
		RequestPayload: []byte{}, PublicationPayload: chat.Request, RuntimePayload: []byte{},
		PublicationResult: chat.Response, State: int64(leapmuxv1.TabCreationState_TAB_CREATION_STATE_COMMITTED),
	})
}

// copyStatement copies the rows of one chat and its subagents. It names every
// old column that SQLite does not generate, so an old column that the new table
// lost stops the import.
func copyStatement(ctx context.Context, tx *sql.Tx, table, key string) (string, error) {
	rows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_xinfo(?, 'old') WHERE hidden = 0", table)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	var columns, values []string
	for rows.Next() {
		var column string
		if err := rows.Scan(&column); err != nil {
			return "", err
		}
		value := "r." + column
		if table == "agents" {
			column, value = agentColumn(column)
		}
		columns, values = append(columns, column), append(values, value)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(columns) == 0 {
		return "", errors.New("the old database has no such table")
	}
	return fmt.Sprintf(`INSERT INTO main.%s (%s)
		WITH RECURSIVE tree(id) AS (
			SELECT ?
			UNION ALL
			SELECT a.id FROM old.agents a JOIN tree ON a.parent_agent_id = tree.id
		)
		SELECT %s FROM old.%s r WHERE r.%s IN (SELECT id FROM tree)`,
		table, strings.Join(columns, ", "), strings.Join(values, ", "), table, key), nil
}

// agentColumn gives the new column of an old agents column, and the expression
// that reads it.
func agentColumn(column string) (string, string) {
	switch column {
	case "spawned_by_agent_id":
		// The new Worker refuses an opener whose provider it does not know, so
		// a chat keeps only an opener that has a row here and a kept provider.
		kept := strings.Trim(strings.ReplaceAll(fmt.Sprint(keptProviders), " ", ","), "[]")
		return "opened_by_agents", `COALESCE((SELECT json_array(json_object('id', o.id, 'provider', o.agent_provider))
			FROM old.agents o WHERE o.id = r.spawned_by_agent_id AND o.agent_provider IN (` + kept + `)), '[]')`
	case "options":
		// "auto" meant "no choice". It is now a choice that overrides the CLI's configuration.
		return column, `CASE WHEN json_valid(r.options) AND json_extract(r.options, '$.effort') = 'auto'
			THEN json_remove(r.options, '$.effort') ELSE r.options END`
	case "resumed":
		// The old session ID of Pi and Oh My Pi is a file path. The first start replaces
		// it with the native ID, and after that the old messages no longer count as a
		// conversation to resume. This mark keeps the session.
		return column, fmt.Sprintf(`CASE WHEN r.agent_provider IN (%d, %d) AND r.agent_session_id <> '' AND EXISTS (
			SELECT 1 FROM old.messages m WHERE m.agent_id = r.id AND m.source = %d AND m.seq > r.session_start_seq)
			THEN 1 ELSE r.resumed END`, leapmuxv1.AgentProvider_AGENT_PROVIDER_PI, leapmuxv1.AgentProvider_AGENT_PROVIDER_OH_MY_PI,
			leapmuxv1.MessageSource_MESSAGE_SOURCE_USER)
	case "startup_error":
		// A failed start of the old program would block every new message.
		return column, "''"
	default:
		return column, "r." + column
	}
}
