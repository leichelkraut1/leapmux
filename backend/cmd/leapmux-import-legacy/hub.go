package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	"github.com/leapmux/leapmux/internal/hub/config"
	"github.com/leapmux/leapmux/internal/hub/keystore"
	"github.com/leapmux/leapmux/internal/hub/layout"
	"github.com/leapmux/leapmux/internal/hub/service"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/hub/store/sqlutil"
	"github.com/leapmux/leapmux/internal/hub/storeopen"
	"github.com/leapmux/leapmux/internal/util/id"
	"github.com/leapmux/leapmux/internal/util/lexorank"
	"github.com/leapmux/leapmux/internal/util/sqlitedb"
	"github.com/leapmux/leapmux/internal/util/userid"

	// The old Worker database needs the SQLite function that this package registers.
	_ "github.com/leapmux/leapmux/internal/worker/db"
)

const (
	// oldSectionArchived is SECTION_TYPE_WORKSPACES_ARCHIVED at 89f7a2a. Every
	// other section of a workspace becomes In Progress.
	oldSectionArchived = 3
	oldTabTypeAgent    = 1
)

// keptProviders lists the AgentProvider numbers that mean the same at 89f7a2a
// and now. 13 and 14 exist in both and were given to other providers.
var keptProviders = []int64{1, 2, 4, 6, 8, 10, 15, 16, 24, 27, 28, 30, 31}

type hubImport struct {
	oldHub, oldKey, newHubDir *string
	owner, oldUser, out       *string
	oldWorkers, workers       pairs
}

type oldWorkspace struct {
	id       string
	sealed   keystore.Ciphertext
	title    string
	archived bool
	tabs     []oldTab
}

type oldTab struct {
	id, workerID string
	tabType      int64
}

func (p *hubImport) run(ctx context.Context) (*report, error) {
	for oldID := range p.workers {
		if p.oldWorkers[oldID] == "" {
			return nil, fmt.Errorf("--worker names %s, but no --old-worker gives its database", oldID)
		}
	}
	temp, err := os.MkdirTemp("", "leapmux-import-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(temp) }()

	oldKeys, err := keystore.LoadFromFile(*p.oldKey)
	if err != nil {
		return nil, fmt.Errorf("load the old encryption key: %w", err)
	}
	workspaces, err := p.readOldHub(ctx, temp, oldKeys)
	if err != nil {
		return nil, fmt.Errorf("read the old Hub: %w", err)
	}
	verdicts := map[string]map[string]string{}
	for oldID, path := range p.oldWorkers {
		if verdicts[oldID], err = readOldAgents(ctx, temp, path); err != nil {
			return nil, fmt.Errorf("read the old Worker %s: %w", oldID, err)
		}
	}

	cfg := &config.Config{DataDir: *p.newHubDir}
	if _, err := os.Stat(cfg.SQLiteDBPath()); err != nil {
		return nil, fmt.Errorf("find the new Hub: %w", err)
	}
	keys, err := keystore.LoadFromFile(cfg.EncryptionKeyFilePath())
	if err != nil {
		return nil, fmt.Errorf("load the new encryption key: %w", err)
	}
	st, err := storeopen.OpenWithoutMigrate(ctx, cfg, keys)
	if err != nil {
		return nil, fmt.Errorf("open the new Hub: %w", err)
	}
	defer func() { _ = st.Close() }()

	user, err := st.Users().GetByEmail(ctx, strings.ToLower(strings.TrimSpace(*p.owner)))
	if err != nil {
		return nil, fmt.Errorf("find the owner %s in the new Hub: %w", *p.owner, err)
	}
	owner, ok := userid.New(user.ID)
	if !ok {
		return nil, errors.New("the owner has a blank id")
	}
	checker := service.NewLayoutAuthChecker(st)
	// The Hub stores a rejection for good, so check each Worker before any publication.
	for _, newID := range p.workers {
		usable, err := checker.CanUseWorker(ctx, st, newID, owner.String())
		if err != nil {
			return nil, err
		}
		if !usable {
			return nil, fmt.Errorf("%s has no registered Worker %s in the new Hub", *p.owner, newID)
		}
	}
	engine := layout.NewEngine(st, nil, checker)
	defer engine.Close()

	result, moved := newReport(), &transfer{OwnerID: owner.String()}
	for _, workspace := range workspaces {
		usable, err := importWorkspace(ctx, st, owner, workspace, result)
		if err != nil {
			return nil, fmt.Errorf("import workspace %s: %w", workspace.id, err)
		}
		for _, tab := range workspace.tabs {
			reason := verdicts[tab.workerID][tab.id]
			newWorker, mapped := p.workers[tab.workerID]
			switch {
			case tab.tabType != oldTabTypeAgent:
				reason = "terminal, file or image tab"
			case !usable:
				reason = "chat of a workspace that was deleted in the new Hub"
			case !mapped:
				reason = "chat on a Worker that no --worker names"
			case reason == "":
				reason = "chat without a row in the old Worker database"
			}
			if reason != importable {
				result.skipped[reason]++
				continue
			}
			chat, err := publishChat(ctx, st, engine, owner, newWorker, workspace.id, tab.id, result)
			if err != nil {
				return nil, fmt.Errorf("publish chat %s: %w", tab.id, err)
			}
			if chat != nil {
				moved.Chats = append(moved.Chats, *chat)
			}
		}
	}
	return result, moved.write(*p.out)
}

func (p *hubImport) readOldHub(ctx context.Context, temp string, keys *keystore.Keystore) ([]oldWorkspace, error) {
	old, closeOld, err := openCopy(temp, *p.oldHub)
	if err != nil {
		return nil, err
	}
	defer closeOld()

	owners, err := queryRows(ctx, old, func(rows *sql.Rows, row *[2]string) error {
		return rows.Scan(&row[0], &row[1])
	}, `SELECT DISTINCT u.id, u.username FROM workspaces w JOIN users u ON u.id = w.owner_user_id
		WHERE w.deleted_at IS NULL AND (? = '' OR u.username = ?) ORDER BY u.username`, *p.oldUser, *p.oldUser)
	if err != nil {
		return nil, err
	}
	if len(owners) != 1 {
		// One new owner must not receive the chats of several people.
		names := make([]string, len(owners))
		for i, owner := range owners {
			names[i] = owner[1]
		}
		return nil, fmt.Errorf("want one old account with workspaces, found %d (%s); name one with --old-user", len(owners), strings.Join(names, ", "))
	}

	workspaces, err := queryRows(ctx, old, func(rows *sql.Rows, w *oldWorkspace) error {
		return rows.Scan(&w.id, &w.sealed, &w.archived)
	}, `SELECT w.id, w.title, COALESCE(s.section_type = ?, 0)
		FROM workspaces w
		LEFT JOIN workspace_section_items i ON i.workspace_id = w.id
		LEFT JOIN workspace_sections s ON s.id = i.section_id
		WHERE w.owner_user_id = ? AND w.deleted_at IS NULL
		ORDER BY s.position, i.position, w.created_at, w.id`, oldSectionArchived, owners[0][0])
	if err != nil {
		return nil, err
	}
	for i := range workspaces {
		w := &workspaces[i]
		if w.title, err = keys.OpenString(w.sealed, sqlutil.WorkspaceTitleAAD(w.id)); err != nil {
			return nil, fmt.Errorf("decrypt the title of workspace %s: %w", w.id, err)
		}
		w.tabs, err = queryRows(ctx, old, func(rows *sql.Rows, tab *oldTab) error {
			return rows.Scan(&tab.id, &tab.workerID, &tab.tabType)
		}, `SELECT tab_id, worker_id, tab_type FROM workspace_tab_owned
			WHERE workspace_id = ? ORDER BY tile_id, position, tab_id`, w.id)
		if err != nil {
			return nil, err
		}
	}
	return workspaces, nil
}

// importable is the verdict of readOldAgents for a chat to bring over.
const importable = "ok"

// readOldAgents says for each agent of an old Worker why it stays behind, or
// that it is importable.
func readOldAgents(ctx context.Context, temp, path string) (map[string]string, error) {
	old, closeOld, err := openCopy(temp, path)
	if err != nil {
		return nil, err
	}
	defer closeOld()
	type agentRow struct {
		id            string
		provider      int64
		child, closed bool
	}
	rows, err := queryRows(ctx, old, func(rows *sql.Rows, a *agentRow) error {
		return rows.Scan(&a.id, &a.provider, &a.child, &a.closed)
	}, "SELECT id, agent_provider, parent_agent_id IS NOT NULL, closed_at IS NOT NULL FROM agents")
	if err != nil {
		return nil, err
	}
	verdicts := make(map[string]string, len(rows))
	for _, a := range rows {
		switch {
		case a.child:
			verdicts[a.id] = "separate tab of a subagent (its transcript comes with its chat)"
		case a.closed:
			verdicts[a.id] = "closed chat"
		case !slices.Contains(keptProviders, a.provider):
			verdicts[a.id] = "chat of a provider that LeapMux dropped"
		default:
			verdicts[a.id] = importable
		}
	}
	return verdicts, nil
}

// importWorkspace creates a workspace the way WorkspaceService.CreateWorkspace
// does, under its old id. It reports false for a workspace that the owner
// deleted in the new Hub.
func importWorkspace(ctx context.Context, st store.Store, owner userid.UserID, w oldWorkspace, result *report) (bool, error) {
	existing, err := st.Workspaces().GetByIDIncludeDeleted(ctx, w.id)
	if err == nil {
		if !owner.Matches(existing.OwnerUserID) {
			return false, errors.New("it belongs to another account of the new Hub")
		}
		if existing.DeletedAt != nil {
			result.skipped["workspace that was deleted in the new Hub"]++
			return false, nil
		}
		result.present["workspaces"]++
		return true, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}

	kind := leapmuxv1.SectionType_SECTION_TYPE_WORKSPACES_IN_PROGRESS
	if w.archived {
		kind = leapmuxv1.SectionType_SECTION_TYPE_WORKSPACES_ARCHIVED
	}
	sections, err := st.WorkspaceSections().ListByUserID(ctx, owner)
	if err != nil {
		return false, err
	}
	section := slices.IndexFunc(sections, func(s store.WorkspaceSection) bool { return s.SectionType == kind })
	if section < 0 {
		return false, fmt.Errorf("the owner has no %s section", kind)
	}
	facts, err := layout.MarshalLayoutFacts([]*leapmuxv1.LayoutEventFact{
		layout.WorkspaceLayoutFact(w.id, w.title, leapmuxv1.WorkspaceLifecycleOp_WORKSPACE_LIFECYCLE_OP_CREATE),
	})
	if err != nil {
		return false, err
	}
	rootID := id.Generate()
	err = st.RunInTransaction(ctx, func(tx store.Store) error {
		if _, err := tx.UserSync().EnsureAndBumpRev(ctx, owner); err != nil {
			return err
		}
		if err := tx.Workspaces().Create(ctx, store.CreateWorkspaceParams{
			ID: w.id, OwnerUserID: owner, Title: w.title, RootNodeID: rootID,
		}); err != nil {
			return err
		}
		if err := tx.Layout().UpsertNode(ctx, store.UpsertLayoutNodeParams{
			UserID: owner, NodeID: rootID, WorkspaceID: w.id, Kind: leapmuxv1.NodeKind_NODE_KIND_LEAF,
		}); err != nil {
			return err
		}
		items, err := tx.WorkspaceSectionItems().ListByUser(ctx, owner)
		if err != nil {
			return err
		}
		last := ""
		for _, item := range items {
			last = max(last, item.Position)
		}
		if err := tx.WorkspaceSectionItems().Set(ctx, store.SetWorkspaceSectionItemParams{
			UserID: owner, WorkspaceID: w.id, SectionID: sections[section].ID, Position: lexorank.After(last),
		}); err != nil {
			return err
		}
		return layout.AppendLayoutEvents(ctx, tx.LayoutEvents(), owner, time.Now().UnixMilli(), facts, "")
	})
	if err != nil {
		return false, err
	}
	result.copied["workspaces"]++
	return true, nil
}

// publishChat places one chat in the root pane of its workspace. A repeated
// publication gives the stored response, so a second run rebuilds the same
// transfer file.
func publishChat(ctx context.Context, st store.Store, engine *layout.Engine, owner userid.UserID, workerID, workspaceID, agentID string, result *report) (*publishedChat, error) {
	_, err := st.WorkerTabPublications().GetByTabID(ctx, owner, agentID)
	repeated := err == nil
	if errors.Is(err, store.ErrNotFound) {
		// The Hub would store a rejection for a tab that lost its receipt.
		if _, err = st.Layout().GetTab(ctx, owner, agentID); err == nil {
			result.skipped["chat that the new Hub already shows without a receipt"]++
			return nil, nil
		}
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}

	request := &leapmuxv1.TabPublication{
		TabType: leapmuxv1.TabType_TAB_TYPE_AGENT,
		Creation: &leapmuxv1.TabCreation{TabId: agentID, Placement: &leapmuxv1.TabPlacement{
			WorkspaceId: workspaceID,
			Destination: &leapmuxv1.TabPlacement_FirstLeaf{FirstLeaf: &emptypb.Empty{}},
			Insertion:   leapmuxv1.TabInsertion_TAB_INSERTION_LAST,
		}},
		InitiatingAuthority: &leapmuxv1.TabPublication_DirectClient{DirectClient: &emptypb.Empty{}},
	}
	response, err := engine.PublishTab(ctx, owner, workerID, request, nil)
	if err != nil {
		return nil, err
	}
	if response.GetPublished() == nil {
		result.skipped["chat that the new Hub refused: "+response.GetRejected().GetMessage()]++
		return nil, nil
	}
	if repeated {
		// The stored receipt outlives the tab.
		if _, err := st.Layout().GetTab(ctx, owner, agentID); errors.Is(err, store.ErrNotFound) {
			result.skipped["chat whose tab was closed or retired in the new Hub"]++
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		result.present["chats"]++
	} else {
		result.copied["chats"]++
	}
	chat := &publishedChat{WorkerID: workerID, AgentID: agentID}
	if chat.Request, err = proto.Marshal(request); err != nil {
		return nil, err
	}
	if chat.Response, err = proto.Marshal(response); err != nil {
		return nil, err
	}
	return chat, nil
}

// openCopy opens a copy of an old database for reading.
func openCopy(temp, path string) (*sql.DB, func(), error) {
	dir, err := os.MkdirTemp(temp, "")
	if err != nil {
		return nil, nil, err
	}
	copied, err := copyDatabase(filepath.Clean(path), dir)
	if err != nil {
		return nil, nil, err
	}
	database, err := sqlitedb.Open(copied, sqlitedb.Config{MaxConns: 1})
	if err != nil {
		return nil, nil, err
	}
	return database, func() { _ = database.Close() }, nil
}

func queryRows[T any](ctx context.Context, database *sql.DB, scan func(*sql.Rows, *T) error, query string, args ...any) ([]T, error) {
	rows, err := database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var all []T
	for rows.Next() {
		var row T
		if err := scan(rows, &row); err != nil {
			return nil, err
		}
		all = append(all, row)
	}
	return all, rows.Err()
}
