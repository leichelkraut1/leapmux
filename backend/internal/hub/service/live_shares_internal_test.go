package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/hub/store/storetest"
	hubtestutil "github.com/leapmux/leapmux/internal/hub/testutil"
	"github.com/leapmux/leapmux/internal/util/id"
	"github.com/leapmux/leapmux/internal/util/userid"
)

type sharedTabs struct {
	st                       store.Store
	owner, guest             userid.UserID
	workerID                 string
	workspaceID, tile        string
	archivedID, archivedTile string
}

func newSharedTabs(t *testing.T) *sharedTabs {
	t.Helper()
	st := hubtestutil.OpenTestStore(t)
	f := &sharedTabs{st: st, tile: id.Generate(), archivedTile: id.Generate()}
	f.owner = userid.MustNew(storetest.SeedUser(t, st, "owner").ID)
	f.guest = userid.MustNew(storetest.SeedUser(t, st, "guest").ID)
	f.workerID = storetest.SeedWorker(t, st, f.owner.String()).ID
	f.workspaceID = storetest.SeedWorkspace(t, st, f.owner.String(), "active")
	f.archivedID = storetest.SeedWorkspace(t, st, f.owner.String(), "archived")
	for tile, workspace := range map[string]string{f.tile: f.workspaceID, f.archivedTile: f.archivedID} {
		require.NoError(t, st.Layout().UpsertNode(t.Context(), store.UpsertLayoutNodeParams{
			UserID: f.owner, NodeID: tile, WorkspaceID: workspace, Kind: leapmuxv1.NodeKind_NODE_KIND_LEAF,
		}))
	}
	section := id.Generate()
	require.NoError(t, st.WorkspaceSections().Create(t.Context(), store.CreateWorkspaceSectionParams{
		ID: section, UserID: f.owner, Name: "Archived", Position: "z",
		SectionType: leapmuxv1.SectionType_SECTION_TYPE_WORKSPACES_ARCHIVED, Sidebar: leapmuxv1.Sidebar_SIDEBAR_LEFT,
	}))
	require.NoError(t, st.WorkspaceSectionItems().Set(t.Context(), store.SetWorkspaceSectionItemParams{
		UserID: f.owner, WorkspaceID: f.archivedID, SectionID: section, Position: "a",
	}))
	return f
}

// share adds a tab, unless tabType is unspecified, and shares it.
func (f *sharedTabs) share(t *testing.T, workerID string, tabType leapmuxv1.TabType, archived bool) string {
	t.Helper()
	tabID, workspace, tile := id.Generate(), f.workspaceID, f.tile
	if archived {
		workspace, tile = f.archivedID, f.archivedTile
	}
	if tabType != leapmuxv1.TabType_TAB_TYPE_UNSPECIFIED {
		require.NoError(t, f.st.Layout().UpsertTab(t.Context(), store.UpsertLayoutTabParams{
			UserID: f.owner, WorkspaceID: workspace, WorkerID: workerID, TabType: tabType,
			TabID: tabID, Position: "a", TileID: tile,
		}))
	}
	require.NoError(t, f.st.ChatShares().Create(t.Context(), store.CreateChatShareParams{
		UserID: f.guest, WorkerID: workerID, AgentID: tabID,
	}))
	return tabID
}

func (f *sharedTabs) stored(t *testing.T) []string {
	t.Helper()
	rows, err := f.st.ChatShares().ListByUser(t.Context(), f.guest)
	require.NoError(t, err)
	return shareAgentIDs(rows)
}

func shareAgentIDs(rows []store.ChatShare) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.AgentID)
	}
	return ids
}

func TestLiveSharesKeepsOnlyChatsThatCanBeUsed(t *testing.T) {
	t.Parallel()
	const agent, none = leapmuxv1.TabType_TAB_TYPE_AGENT, leapmuxv1.TabType_TAB_TYPE_UNSPECIFIED
	f := newSharedTabs(t)
	live := f.share(t, f.workerID, agent, false)
	archived := f.share(t, f.workerID, agent, true)
	terminal := f.share(t, f.workerID, leapmuxv1.TabType_TAB_TYPE_TERMINAL, false)
	subagent := f.share(t, f.workerID, agent, false)
	require.NoError(t, f.st.Layout().UpsertNativeAgentLineage(t.Context(), store.UpsertNativeAgentLineageParams{
		UserID: f.owner, TabID: subagent, WorkerID: f.workerID, RootAgentID: live,
	}))
	f.share(t, f.workerID, none, false) // a closed chat
	goneWorker := storetest.SeedWorker(t, f.st, f.owner.String()).ID
	f.share(t, goneWorker, agent, false)
	require.NoError(t, f.st.Workers().MarkDeleted(t.Context(), goneWorker))

	shares, err := liveShares(t.Context(), f.st, f.guest)
	require.NoError(t, err)
	assert.Equal(t, []string{live}, shareAgentIDs(shares))
	assert.ElementsMatch(t, []string{live, archived, terminal, subagent}, f.stored(t),
		"only the share of a closed chat or a deleted Worker is deleted")

	require.NoError(t, f.st.Layout().DeleteTabsByIDs(t.Context(), f.owner, []string{live}))
	shares, err = liveShares(t.Context(), f.st, f.guest)
	require.NoError(t, err)
	assert.Empty(t, shares)
	assert.NotContains(t, f.stored(t), live)
}

var errTabsUnreadable = errors.New("tabs unreadable")

// failingTabsStore fails the tab read of one Worker.
type failingTabsStore struct {
	store.Store
	workerID string
}

type failingTabsLayout struct {
	store.LayoutStore
	workerID string
}

func (s failingTabsStore) Layout() store.LayoutStore {
	return failingTabsLayout{s.Store.Layout(), s.workerID}
}

func (l failingTabsLayout) ListOwnedTabsByWorker(ctx context.Context, userID userid.UserID, workerID string) ([]store.OwnedTab, error) {
	if workerID == l.workerID {
		return nil, errTabsUnreadable
	}
	return l.LayoutStore.ListOwnedTabsByWorker(ctx, userID, workerID)
}

func TestLiveSharesDeletesNothingOnAStoreError(t *testing.T) {
	t.Parallel()
	f := newSharedTabs(t)
	second := storetest.SeedWorker(t, f.st, f.owner.String()).ID
	// Both chats are gone, so a clean read would delete both rows.
	closed := f.share(t, f.workerID, leapmuxv1.TabType_TAB_TYPE_UNSPECIFIED, false)
	unread := f.share(t, second, leapmuxv1.TabType_TAB_TYPE_UNSPECIFIED, false)

	shares, err := liveShares(t.Context(), failingTabsStore{f.st, second}, f.guest)
	require.ErrorIs(t, err, errTabsUnreadable)
	assert.Empty(t, shares)
	assert.ElementsMatch(t, []string{closed, unread}, f.stored(t))
}
