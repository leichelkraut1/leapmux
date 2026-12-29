package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	"github.com/leapmux/leapmux/generated/proto/leapmux/v1/leapmuxv1connect"
	"github.com/leapmux/leapmux/internal/hub/config"
	"github.com/leapmux/leapmux/internal/hub/keystore"
	"github.com/leapmux/leapmux/internal/hub/layout"
	"github.com/leapmux/leapmux/internal/hub/password"
	hubservice "github.com/leapmux/leapmux/internal/hub/service"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/hub/store/sqlutil"
	"github.com/leapmux/leapmux/internal/hub/store/storetest"
	"github.com/leapmux/leapmux/internal/hub/storeopen"
	noiseutil "github.com/leapmux/leapmux/internal/noise"
	"github.com/leapmux/leapmux/internal/util/msgcodec"
	"github.com/leapmux/leapmux/internal/util/sqlitedb"
	"github.com/leapmux/leapmux/internal/util/testutil"
	"github.com/leapmux/leapmux/internal/util/userid"
	"github.com/leapmux/leapmux/internal/worker/agent"
	"github.com/leapmux/leapmux/internal/worker/agent/agenttest"
	"github.com/leapmux/leapmux/internal/worker/agent/providers/claude"
	"github.com/leapmux/leapmux/internal/worker/bootstrap"
	"github.com/leapmux/leapmux/internal/worker/channel"
	workerconfig "github.com/leapmux/leapmux/internal/worker/config"
	workerdb "github.com/leapmux/leapmux/internal/worker/db"
	db "github.com/leapmux/leapmux/internal/worker/generated/db"
	"github.com/leapmux/leapmux/internal/worker/service"
	"github.com/leapmux/leapmux/internal/worker/terminal"
)

const (
	testOwner    = "owner@example.com"
	oldWorkerID  = "old-worker"
	oldWorkerID2 = "old-worker-2"

	claudeCode = 1
	codex      = 2
	droppedOne = 18 // Amp at 89f7a2a
	reusedOne  = 13 // MiMo Code at 89f7a2a, and Devin now
)

// fixture is an old installation and an empty new one.
type fixture struct {
	t                         *testing.T
	oldHub, oldKey, oldWorker string
	hub                       *config.Config
	worker                    *workerconfig.Config
	owner                     userid.UserID
	transferFile              string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := t.Context()
	old := t.TempDir()
	f := &fixture{
		t: t, oldHub: filepath.Join(old, "hub.db"), oldKey: filepath.Join(old, "encryption.key"),
		oldWorker: filepath.Join(old, "worker.db"), hub: &config.Config{DataDir: t.TempDir()},
		worker: &workerconfig.Config{DataDir: t.TempDir()}, transferFile: filepath.Join(t.TempDir(), "transfer.bin"),
	}
	f.buildOldHub()
	f.buildOldWorker()

	keys, err := storeopen.LoadOrInitKeystore(ctx, f.hub)
	require.NoError(t, err)
	st, err := storeopen.Open(ctx, f.hub, keys)
	require.NoError(t, err)
	user, err := hubservice.CreateUser(ctx, st, hubservice.CreateUserParams{
		Username: "owner", PasswordHash: password.PlaceholderHash, Email: testOwner, EmailVerified: true, IsAdmin: true,
	})
	require.NoError(t, err)
	f.owner = userid.MustNew(user.ID)
	require.NoError(t, f.worker.SaveState(&workerconfig.State{
		HubURL: "https://hub.example.com", WorkerID: storetest.SeedWorker(t, st, user.ID).ID, AuthToken: "test-token",
	}))
	require.NoError(t, st.Close())
	return f
}

func (f *fixture) workerID() string {
	state, err := f.worker.LoadState()
	require.NoError(f.t, err)
	return state.WorkerID
}

// openOld opens an old database after the migration of 89f7a2a, which testdata
// holds.
func openOld(t *testing.T, path, migration string) (*sql.DB, func(query string, args ...any)) {
	t.Helper()
	database, err := sqlitedb.Open(path, sqlitedb.Config{})
	require.NoError(t, err)
	provider, err := goose.NewProvider(goose.DialectSQLite3, database, os.DirFS(filepath.Join("testdata", migration)))
	require.NoError(t, err)
	_, err = provider.Up(t.Context())
	require.NoError(t, err)
	return database, func(query string, args ...any) {
		t.Helper()
		_, err := database.ExecContext(t.Context(), query, args...)
		require.NoError(t, err)
	}
}

// The titles state which section type the old workspace was in.
var oldTitles = map[string]string{
	"ws-custom": "In a custom section", "ws-progress": "In progress", "ws-archived": "Archived work",
	"ws-loose": "In no section", "ws-deleted": "Deleted",
}

func (f *fixture) buildOldHub() {
	t := f.t
	keys, err := keystore.LoadOrGenerate(f.oldKey)
	require.NoError(t, err)
	seal := func(text string, aad []byte) keystore.Ciphertext {
		sealed, err := keys.SealString(text, aad)
		require.NoError(t, err)
		return sealed
	}
	database, exec := openOld(t, f.oldHub, "hub")
	exec("INSERT INTO users (id, username, password_hash) VALUES ('old-user', 'olduser', X'00')")
	for i, section := range []string{"custom", "progress", "archived"} {
		id := "sec-" + section
		exec("INSERT INTO workspace_sections (id, user_id, name, position, section_type) VALUES (?, 'old-user', ?, ?, ?)",
			id, seal(section, sqlutil.WorkspaceSectionNameAAD(id)), string(rune('b'+i)), i+1)
	}
	for id, title := range oldTitles {
		exec("INSERT INTO workspaces (id, owner_user_id, title) VALUES (?, 'old-user', ?)", id, seal(title, sqlutil.WorkspaceTitleAAD(id)))
	}
	exec("UPDATE workspaces SET deleted_at = '2026-11-01T00:00:00.000Z' WHERE id = 'ws-deleted'")
	for _, section := range []string{"custom", "progress", "archived"} {
		exec("INSERT INTO workspace_section_items (workspace_id, user_id, section_id, position) VALUES (?, 'old-user', ?, 'n')", "ws-"+section, "sec-"+section)
	}
	for i, tab := range []struct {
		workspace, id, worker string
		kind                  int
	}{
		{"ws-progress", "chat-main", oldWorkerID, 1},
		{"ws-progress", "chat-spawned", oldWorkerID, 1},
		{"ws-custom", "chat-custom", oldWorkerID, 1},
		{"ws-archived", "chat-archived", oldWorkerID, 1},
		{"ws-progress", "sub-1", oldWorkerID, 1},
		{"ws-progress", "chat-dropped", oldWorkerID, 1},
		{"ws-progress", "chat-reused", oldWorkerID, 1},
		{"ws-progress", "chat-closed", oldWorkerID, 1},
		{"ws-progress", "chat-lost", oldWorkerID, 1},
		{"ws-progress", "chat-elsewhere", oldWorkerID2, 1},
		{"ws-progress", "terminal", oldWorkerID, 2},
		{"ws-progress", "file", oldWorkerID, 3},
		{"ws-deleted", "chat-in-deleted", oldWorkerID, 1},
	} {
		exec(`INSERT INTO workspace_tab_owned (user_id, workspace_id, tab_type, tab_id, worker_id, tile_id, position, rendered)
			VALUES ('old-user', ?, ?, ?, ?, 'tile', ?, 1)`, tab.workspace, tab.kind, tab.id, tab.worker, string(rune('b'+i)))
	}
	require.NoError(t, database.Close())
}

func (f *fixture) buildOldWorker() {
	database, exec := openOld(f.t, f.oldWorker, "worker")
	agentRow := func(id string, provider int, parent any, extra string, args ...any) {
		exec("INSERT INTO agents (id, title, working_dir, agent_provider, parent_agent_id) VALUES (?, ?, ?, ?, ?)",
			id, "Title of "+id, f.t.TempDir(), provider, parent)
		if extra != "" {
			exec("UPDATE agents SET "+extra+" WHERE id = ?", append(args, id)...)
		}
	}
	agentRow("chat-main", claudeCode, nil,
		`agent_session_id = 'session-main', read_seq = 2, options = '{"effort":"auto","model":"opus"}', startup_error = 'the old program failed'`)
	agentRow("sub-1", claudeCode, "chat-main", "spawn_span_id = 'span-1', provider_child_key = 'child-1'")
	agentRow("sub-2", claudeCode, "sub-1", "spawn_span_id = 'span-2', provider_child_key = 'child-2', closed_at = '2026-12-01T00:00:00.000Z'")
	agentRow("chat-spawned", codex, nil, "spawned_by_agent_id = 'chat-main'")
	agentRow("chat-custom", codex, nil, "spawned_by_agent_id = 'chat-dropped', agent_session_id = 'session-custom'")
	agentRow("chat-archived", claudeCode, nil, "workspace_archived = 1")
	agentRow("chat-dropped", droppedOne, nil, "")
	agentRow("chat-reused", reusedOne, nil, "")
	agentRow("chat-closed", claudeCode, nil, "closed_at = '2026-12-01T00:00:00.000Z'")
	agentRow("chat-in-deleted", claudeCode, nil, "")

	message := func(id, agentID string, seq int, source leapmuxv1.MessageSource) {
		content, compression := msgcodec.Compress([]byte("text of " + id))
		exec(`INSERT INTO messages (id, agent_id, seq, agent_session_id, source, content, content_compression, created_at)
			VALUES (?, ?, ?, 'session-main', ?, ?, ?, '2026-11-30T12:00:00.000Z')`, id, agentID, seq, source, content, compression)
	}
	message("m-1", "chat-main", 1, leapmuxv1.MessageSource_MESSAGE_SOURCE_USER)
	message("m-2", "chat-main", 2, leapmuxv1.MessageSource_MESSAGE_SOURCE_AGENT)
	message("m-3", "sub-1", 1, leapmuxv1.MessageSource_MESSAGE_SOURCE_AGENT)
	message("m-4", "sub-2", 1, leapmuxv1.MessageSource_MESSAGE_SOURCE_AGENT)
	message("m-5", "chat-archived", 1, leapmuxv1.MessageSource_MESSAGE_SOURCE_USER)
	message("m-closed", "chat-closed", 1, leapmuxv1.MessageSource_MESSAGE_SOURCE_USER)
	entry, err := agent.NewNotificationEntry(claudeCode, leapmuxv1.MessageSource_MESSAGE_SOURCE_AGENT, agent.MessageContent{IdempotencyKey: "native:0"})
	require.NoError(f.t, err)
	journal, err := agent.AppendNotificationJournal(nil, agent.MessageContent{}, entry)
	require.NoError(f.t, err)
	supplement, compression := msgcodec.Compress(journal)
	exec("UPDATE messages SET supplemental_content = ?, supplemental_content_compression = ? WHERE id = 'm-2'", supplement, compression)
	// The high-water mark is above the last message, as after a retraction.
	exec("UPDATE agents SET message_seq_hwm = 7 WHERE id = 'chat-main'")
	exec("INSERT INTO agent_message_retractions VALUES ('chat-main', 'session-main', 'retracted')")
	exec("INSERT INTO agent_turn_ends VALUES ('chat-main', 'session-main', 'turn-1')")
	for seq, status := range []int{3, 5} {
		exec("INSERT INTO agent_todos (agent_id, seq, content, status) VALUES ('chat-main', ?, 'to-do', ?)", seq+1, status)
	}
	exec(`INSERT INTO agent_background_tasks (owner_agent_id, row_key, seq, kind, role, child_agent_id, status)
		VALUES ('chat-main', 'child-1', 1, 1, 2, 'sub-1', 4), ('chat-main', 'child-2', 2, 1, 2, 'sub-2', 4)`)
	require.NoError(f.t, database.Close())
}

func (f *fixture) runHub() string {
	f.t.Helper()
	var out bytes.Buffer
	require.NoError(f.t, run(f.t.Context(), []string{
		"hub", "--old-hub", f.oldHub, "--old-key", f.oldKey, "--old-worker", oldWorkerID + "=" + f.oldWorker,
		"--worker", oldWorkerID + "=" + f.workerID(), "--new-hub-dir", f.hub.DataDir, "--owner", testOwner, "--out", f.transferFile,
	}, &out))
	return out.String()
}

func (f *fixture) runWorker() string {
	f.t.Helper()
	var out bytes.Buffer
	require.NoError(f.t, run(f.t.Context(), []string{
		"worker", "--old-worker", f.oldWorker, "--new-worker-dir", f.worker.DataDir, "--in", f.transferFile,
	}, &out))
	return out.String()
}

func (f *fixture) openHub() store.Store {
	f.t.Helper()
	keys, err := keystore.LoadFromFile(f.hub.EncryptionKeyFilePath())
	require.NoError(f.t, err)
	st, err := storeopen.OpenWithoutMigrate(f.t.Context(), f.hub, keys)
	require.NoError(f.t, err)
	f.t.Cleanup(func() { _ = st.Close() })
	return st
}

func (f *fixture) openWorker() *sql.DB {
	f.t.Helper()
	database, err := workerdb.Open(f.worker.DBPath(), sqlitedb.Config{})
	require.NoError(f.t, err)
	f.t.Cleanup(func() { _ = database.Close() })
	return database
}

// dumpQuery renders the rows of "SELECT <query>".
func dumpQuery(t *testing.T, path, query string) string {
	t.Helper()
	database, err := sqlitedb.OpenReadOnly(t.Context(), path)
	require.NoError(t, err)
	defer func() { _ = database.Close() }()
	rows, err := database.QueryContext(t.Context(), "SELECT "+query+" ORDER BY 1, 2, 3")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	columns, err := rows.Columns()
	require.NoError(t, err)
	var out bytes.Buffer
	for rows.Next() {
		values, targets := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			targets[i] = &values[i]
		}
		require.NoError(t, rows.Scan(targets...))
		_, _ = fmt.Fprintln(&out, values...)
	}
	require.NoError(t, rows.Err())
	return out.String()
}

func dumpTables(t *testing.T, path string, tables ...string) string {
	t.Helper()
	var out bytes.Buffer
	for _, table := range tables {
		out.WriteString(dumpQuery(t, path, "* FROM "+table))
	}
	return out.String()
}

func positionOf(tabs []store.LayoutTab, id string) string {
	for _, tab := range tabs {
		if tab.TabID == id {
			return tab.Position
		}
	}
	return ""
}

func directorySums(t *testing.T, dir string) map[string][32]byte {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	sums := map[string][32]byte{}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		require.NoError(t, err)
		sums[entry.Name()] = sha256.Sum256(data)
	}
	return sums
}

func TestImport_BringsWorkspacesAndChats(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	oldFiles := directorySums(t, filepath.Dir(f.oldHub))

	assert.Equal(t, `Copied:
       4  chats
       4  workspaces
Already there:
  nothing
Skipped:
       2  chat of a provider that LeapMux dropped
       1  chat on a Worker that no --worker names
       1  chat without a row in the old Worker database
       1  closed chat
       1  separate tab of a subagent (its transcript comes with its chat)
       2  terminal, file or image tab
`, f.runHub())
	assert.Equal(t, `Copied:
       2  background tasks
       6  chats and subagents
       5  messages
       2  to-dos
Already there:
  nothing
Skipped:
  nothing
`, f.runWorker())
	assert.Equal(t, oldFiles, directorySums(t, filepath.Dir(f.oldHub)), "the import wrote to the old files or beside them")

	st := f.openHub()
	sections, err := st.WorkspaceSections().ListByUserID(ctx, f.owner)
	require.NoError(t, err)
	sectionTypes := map[string]leapmuxv1.SectionType{}
	for _, section := range sections {
		sectionTypes[section.ID] = section.SectionType
	}
	places := map[string]leapmuxv1.SectionType{}
	items, err := st.WorkspaceSectionItems().ListByUser(ctx, f.owner)
	require.NoError(t, err)
	for _, item := range items {
		places[item.WorkspaceID] = sectionTypes[item.SectionID]
	}
	inProgress := leapmuxv1.SectionType_SECTION_TYPE_WORKSPACES_IN_PROGRESS
	assert.Equal(t, map[string]leapmuxv1.SectionType{
		"ws-custom": inProgress, "ws-progress": inProgress, "ws-loose": inProgress,
		"ws-archived": leapmuxv1.SectionType_SECTION_TYPE_WORKSPACES_ARCHIVED,
	}, places)

	workspaces, err := st.Workspaces().ListAccessible(ctx, store.ListAccessibleWorkspacesParams{UserID: f.owner})
	require.NoError(t, err)
	require.Len(t, workspaces, 4)
	raw, err := sqlitedb.OpenReadOnly(ctx, f.hub.SQLiteDBPath())
	require.NoError(t, err)
	defer func() { _ = raw.Close() }()
	oldKeys, err := keystore.LoadFromFile(f.oldKey)
	require.NoError(t, err)
	for _, workspace := range workspaces {
		assert.Equal(t, oldTitles[workspace.ID], workspace.Title)
		var sealed keystore.Ciphertext
		require.NoError(t, raw.QueryRowContext(ctx, "SELECT title FROM workspaces WHERE id = ?", workspace.ID).Scan(&sealed))
		_, err := oldKeys.OpenString(sealed, sqlutil.WorkspaceTitleAAD(workspace.ID))
		require.Error(t, err, "the new Hub stores a title under the old key")
	}
	tabs, err := st.Layout().ListTabsByWorkspace(ctx, f.owner, "ws-progress")
	require.NoError(t, err)
	require.Len(t, tabs, 2)
	assert.Less(t, positionOf(tabs, "chat-main"), positionOf(tabs, "chat-spawned"), "the tabs keep their order")

	queries := db.New(f.openWorker())
	main, err := queries.GetAgentByID(ctx, "chat-main")
	require.NoError(t, err)
	assert.Equal(t, "Title of chat-main", main.Title)
	assert.Equal(t, "session-main", main.AgentSessionID)
	assert.Empty(t, main.StartupError)
	assert.EqualValues(t, 7, main.MessageSeqHwm)
	assert.EqualValues(t, 2, main.ReadSeq)
	var options string
	require.NoError(t, f.openWorker().QueryRowContext(ctx, "SELECT options FROM agents WHERE id = 'chat-main'").Scan(&options))
	assert.JSONEq(t, `{"model":"opus"}`, options, "an old automatic effort is no choice")

	spawned, err := queries.GetAgentByID(ctx, "chat-spawned")
	require.NoError(t, err)
	assert.Equal(t, "chat-main", spawned.SpawnedByAgentID)
	assert.Equal(t, channel.CallingAgents{{ID: "chat-main", Provider: claudeCode}}, spawned.OpenedByAgents)
	custom, err := queries.GetAgentByID(ctx, "chat-custom")
	require.NoError(t, err)
	assert.Empty(t, custom.OpenedByAgents, "the provider of this opener is gone")
	root, err := queries.GetRootAgentID(ctx, "sub-2")
	require.NoError(t, err)
	assert.Equal(t, "chat-main", root)
	archived, err := queries.GetAgentByID(ctx, "chat-archived")
	require.NoError(t, err)
	assert.True(t, archived.WorkspaceArchived)

	history := []string{
		"id, agent_id, seq, agent_session_id, source, content, content_compression, created_at, supplemental_content, notification_entry_count FROM messages WHERE agent_id IN ('chat-main', 'sub-1', 'sub-2', 'chat-archived')",
		"* FROM agent_todos", "* FROM agent_background_tasks", "* FROM agent_turn_ends", "* FROM agent_message_retractions",
	}
	for _, query := range history {
		assert.Equal(t, dumpQuery(t, f.oldWorker, query), dumpQuery(t, f.worker.DBPath(), query))
	}
	assert.Equal(t, "m-2 1 0\n", dumpQuery(t, f.worker.DBPath(), "id, notification_entry_count, 0 FROM messages WHERE notification_entry_count <> 0"))
}

// This test binary links the counter of notification_entry_count by itself, so only
// the dependencies of the tool show whether the tool has it.
func TestTool_LinksTheNotificationCounter(t *testing.T) {
	t.Parallel()
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").Output()
	require.NoError(t, err)
	assert.Contains(t, strings.Fields(string(out)), "github.com/leapmux/leapmux/internal/worker/agent")
}

// A Worker that connects between the two parts makes the Hub retire the chats.
func TestImport_ReportsChatsThatTheHubRetired(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.runHub()
	st := f.openHub()
	engine := layout.NewEngine(st, nil, hubservice.NewLayoutAuthChecker(st))
	defer engine.Close()
	inventory, err := engine.BeginWorkerTabInventory(t.Context(), f.owner, f.workerID())
	require.NoError(t, err)
	require.NoError(t, engine.FinishWorkerTabInventory(t.Context(), inventory))

	report := f.runHub()
	assert.Contains(t, report, "       4  chat whose tab was closed or retired in the new Hub\n")
	assert.NotContains(t, report, "  chats\n")
	assert.Contains(t, f.runWorker(), "Copied:\n  nothing\n")
}

// The old version stored a session file path, which the first start replaces.
func TestImport_KeepsThePiSessionAfterItsFirstStart(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		provider leapmuxv1.AgentProvider
		seq      int
		want     int64
	}{
		"Pi":                      {leapmuxv1.AgentProvider_AGENT_PROVIDER_PI, 1, 1},
		"Oh My Pi":                {leapmuxv1.AgentProvider_AGENT_PROVIDER_OH_MY_PI, 1, 1},
		"Pi with no user message": {leapmuxv1.AgentProvider_AGENT_PROVIDER_PI, 0, 0},
		"another provider":        {claudeCode, 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			old, err := sqlitedb.Open(f.oldWorker, sqlitedb.Config{})
			require.NoError(t, err)
			_, err = old.ExecContext(t.Context(), "UPDATE agents SET agent_provider = ?, session_start_seq = ? WHERE id = 'chat-main'", tc.provider, 1-tc.seq)
			require.NoError(t, err)
			require.NoError(t, old.Close())
			f.runHub()
			f.runWorker()
			queries := db.New(f.openWorker())
			require.NoError(t, queries.UpdateAgentSessionID(t.Context(), db.UpdateAgentSessionIDParams{ID: "chat-main", AgentSessionID: "native-id"}))
			row, err := queries.GetAgentByID(t.Context(), "chat-main")
			require.NoError(t, err)
			assert.Equal(t, tc.want, row.Resumed)
		})
	}
}

func TestImport_SecondRunAddsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.runHub()
	firstTransfer, err := os.ReadFile(f.transferFile)
	require.NoError(t, err)
	f.runWorker()
	hubTables := []string{
		"workspaces", "workspace_section_items", "layout_nodes", "layout_tabs", "worker_tab_publications", "layout_event_entries",
	}
	workerTables := []string{"agents", "messages", "tab_creations", "agent_todos", "agent_background_tasks", "agent_turn_ends"}
	hubRows, workerRows := dumpTables(t, f.hub.SQLiteDBPath(), hubTables...), dumpTables(t, f.worker.DBPath(), workerTables...)

	assert.Contains(t, f.runHub(), "Copied:\n  nothing\nAlready there:\n       4  chats\n       4  workspaces\n")
	assert.Contains(t, f.runWorker(), "Copied:\n  nothing\nAlready there:\n       4  chats\n")

	assert.Equal(t, hubRows, dumpTables(t, f.hub.SQLiteDBPath(), hubTables...))
	assert.Equal(t, workerRows, dumpTables(t, f.worker.DBPath(), workerTables...))
	secondTransfer, err := os.ReadFile(f.transferFile)
	require.NoError(t, err)
	assert.Equal(t, firstTransfer, secondTransfer)
}

func TestImport_ReadsTheWriteAheadLog(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// An open connection keeps the new row out of the main file.
	old, err := sqlitedb.Open(f.oldWorker, sqlitedb.Config{MaxConns: 1})
	require.NoError(t, err)
	_, err = old.ExecContext(t.Context(), "UPDATE agents SET title = 'Only in the log' WHERE id = 'chat-main'")
	require.NoError(t, err)
	require.FileExists(t, f.oldWorker+"-wal")
	f.runHub()
	f.runWorker()
	require.NoError(t, old.Close())

	title, err := db.New(f.openWorker()).GetAgentTitle(t.Context(), "chat-main")
	require.NoError(t, err)
	assert.Equal(t, "Only in the log", title)
}

func TestImport_RefusesAWorkerThatTheOwnerDoesNotHave(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	err := run(t.Context(), []string{
		"hub", "--old-hub", f.oldHub, "--old-key", f.oldKey, "--old-worker", oldWorkerID + "=" + f.oldWorker,
		"--worker", oldWorkerID + "=unknown", "--new-hub-dir", f.hub.DataDir, "--owner", testOwner, "--out", f.transferFile,
	}, &bytes.Buffer{})
	require.ErrorContains(t, err, "no registered Worker unknown")
	assert.Empty(t, dumpTables(t, f.hub.SQLiteDBPath(), "workspaces", "worker_tab_publications"))
}

func TestImportWorkspace_RefusesAnotherAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.runHub()
	st := f.openHub()
	// The zero UserID stands for no account, and must not pass for the owner.
	for _, caller := range []userid.UserID{{}, userid.MustNew("another-user")} {
		_, err := importWorkspace(t.Context(), st, caller, oldWorkspace{id: "ws-progress"}, newReport())
		require.ErrorContains(t, err, "another account")
	}
}

func TestImport_AsksWhichOldAccountWhenSeveralHaveWorkspaces(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	database, err := sqlitedb.Open(f.oldHub, sqlitedb.Config{})
	require.NoError(t, err)
	for _, query := range []string{
		"INSERT INTO users (id, username, password_hash) VALUES ('other-user', 'other', X'00')",
		"INSERT INTO workspaces (id, owner_user_id, title) VALUES ('ws-other', 'other-user', X'00')",
	} {
		_, err = database.ExecContext(t.Context(), query)
		require.NoError(t, err)
	}
	require.NoError(t, database.Close())
	args := []string{
		"hub", "--old-hub", f.oldHub, "--old-key", f.oldKey, "--old-worker", oldWorkerID + "=" + f.oldWorker,
		"--worker", oldWorkerID + "=" + f.workerID(), "--new-hub-dir", f.hub.DataDir, "--owner", testOwner, "--out", f.transferFile,
	}
	require.ErrorContains(t, run(t.Context(), args, &bytes.Buffer{}), "found 2 (olduser, other)")
	var out bytes.Buffer
	require.NoError(t, run(t.Context(), append(args, "--old-user", "olduser"), &out))
	assert.Contains(t, out.String(), "       4  workspaces\n")
}

// inputAgent stands in for the provider's process and records its input.
type inputAgent struct {
	*agenttest.RunningAgent
	input chan<- string
}

func (a *inputAgent) SendInput(text string, _ []*leapmuxv1.Attachment) (agent.NativeInputReceipt, error) {
	a.input <- text
	return agent.NativeInputReceipt{}, nil
}

// An imported chat takes a new message through the Worker's own request path:
// the Worker proves the hosting at the Hub, resumes the old session, delivers
// the message, and appends it to the old transcript.
func TestImportedChat_AcceptsANewMessage(t *testing.T) {
	t.Parallel()
	ctx := testutil.WallClockContext(t)
	f := newFixture(t)
	f.runHub()
	f.runWorker()

	delivered, resumed := make(chan string, 1), make(chan string, 1)
	d, svc, engine := f.startWorker(delivered, resumed)

	// The first connection of the Worker keeps every imported chat.
	inventory, err := engine.BeginWorkerTabInventory(ctx, f.owner, f.workerID())
	require.NoError(t, err)
	tabs, err := bootstrap.BuildTabSync(ctx, svc.Queries, f.owner, f.workerID())
	require.NoError(t, err)
	inventory.RecordHostedTabs(tabs.GetTabs())
	inventory.RecordClosingTabs(tabs.GetClosingTabs())
	require.NoError(t, engine.FinishWorkerTabInventory(ctx, inventory))

	send := func(agentID, text string) *rpcWriter {
		payload, err := proto.Marshal(&leapmuxv1.EnqueueAgentInputRequest{
			AgentId: agentID, InputId: "input-" + agentID, Kind: leapmuxv1.AgentInputKind_AGENT_INPUT_KIND_USER_MESSAGE, Text: text,
		})
		require.NoError(t, err)
		w := &rpcWriter{}
		d.DispatchWith(ctx, channel.LocalAgentCaller(f.owner), &leapmuxv1.InnerRpcRequest{
			Method: leapmuxv1connect.WorkerAgentInputServiceEnqueueAgentInputProcedure, Payload: payload,
		}, w)
		return w
	}
	require.Empty(t, send("chat-main", "a message after the import").refusal)
	for _, step := range []struct {
		from <-chan string
		want string
	}{{resumed, "session-main"}, {delivered, "a message after the import"}} {
		select {
		case got := <-step.from:
			assert.Equal(t, step.want, got)
		case <-ctx.Done():
			t.Fatalf("the Worker never reached %q; queue: %s", step.want, dumpTables(t, f.worker.DBPath(), "agent_input_queue_state", "agent_input_queue_items"))
		}
	}
	require.Eventually(t, func() bool {
		var seq int
		err := svc.DB.QueryRowContext(ctx, "SELECT seq FROM messages WHERE id = 'input-chat-main' AND agent_id = 'chat-main'").Scan(&seq)
		return err == nil && seq == 8
	}, 30*time.Second, 5*time.Millisecond, "the message never followed the old transcript")

	assert.Contains(t, send("chat-archived", "too late").refusal, "archived")
}

func (f *fixture) startWorker(delivered, resumed chan<- string) (*channel.Dispatcher, *service.Service, *layout.Engine) {
	t := f.t
	st := f.openHub()
	engine := layout.NewEngine(st, nil, hubservice.NewLayoutAuthChecker(st))
	t.Cleanup(engine.Close)
	registration := claude.Registration()
	registration.Start = func(_ context.Context, opts agent.Options, _ agent.ProviderServices) (agent.Agent, error) {
		resumed <- opts.Session.SessionID
		return &inputAgent{agenttest.NewRunningAgent(opts.AgentID), delivered}, nil
	}
	registry, err := agent.NewRegistry(registration)
	require.NoError(t, err)
	keys, err := noiseutil.GenerateCompositeKeypair()
	require.NoError(t, err)
	send := func(*leapmuxv1.ConnectRequest) error { return nil }
	channels := channel.NewManager(f.workerID(), keys, leapmuxv1.EncryptionMode_ENCRYPTION_MODE_POST_QUANTUM, send, nil, 0, 0)
	t.Cleanup(channels.CloseAll)
	svc := service.New(service.Config{
		DB: f.openWorker(), WorkerID: f.workerID(), SeedRegisteredBy: f.owner.String(), DataDir: f.worker.DataDir,
		Channels: channels, Send: send, Agents: agent.NewManager(registry, nil), Terminals: terminal.NewManager(),
		PublishTab: func(ctx context.Context, publication *leapmuxv1.TabPublication) (*leapmuxv1.PublishTabResponse, error) {
			return engine.PublishTab(ctx, f.owner, f.workerID(), publication, nil)
		},
		CancelTabPublication: func(ctx context.Context, publication *leapmuxv1.TabPublication, mode leapmuxv1.TabPublicationCancellationMode) (leapmuxv1.TabPublicationCancellationOutcome, error) {
			return engine.CancelTabPublication(ctx, f.owner, f.workerID(), publication, mode)
		},
		ResolveTabPublication: func(ctx context.Context, publication *leapmuxv1.TabPublication) (*leapmuxv1.ResolveTabPublicationResponse, error) {
			return engine.ResolveTabPublication(ctx, f.owner, f.workerID(), publication)
		},
	})
	t.Cleanup(svc.Shutdown)
	svc.RestoreState()
	d := channel.NewDispatcher()
	service.RegisterAll(d, svc)
	return d, svc, engine
}

// rpcWriter records the refusal of one request.
type rpcWriter struct{ refusal string }

func (*rpcWriter) SendResponse(*leapmuxv1.InnerRpcResponse) error { return nil }
func (w *rpcWriter) SendError(_ int32, message string) error {
	w.refusal = message
	return nil
}
func (w *rpcWriter) SendErrorWithDetails(code int32, message string, _ leapmuxv1.RpcErrorDomain, _ leapmuxv1.RpcErrorReason) error {
	return w.SendError(code, message)
}
func (*rpcWriter) SendStream(context.Context, *leapmuxv1.InnerStreamMessage) error { return nil }
func (*rpcWriter) ChannelID() string                                               { return "" }
func (*rpcWriter) MaxPayloadBudget() int                                           { return 0 }
func (*rpcWriter) BindStream(channel.StreamController) (func(), bool)              { return func() {}, false }
