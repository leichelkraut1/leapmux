package service

import (
	"context"
	"errors"
	"fmt"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	"github.com/leapmux/leapmux/internal/hub/auth"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/util/userid"
)

// liveShares returns the chats that userID may use now.
func liveShares(ctx context.Context, st store.Store, userID userid.UserID) ([]store.ChatShare, error) {
	rows, err := st.ChatShares().ListByUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list chat shares: %w", err)
	}
	return keepLiveShares(ctx, st, rows)
}

// liveSharedAgents returns the chats on one Worker that userID may use now.
func liveSharedAgents(ctx context.Context, st store.Store, userID userid.UserID, workerID string) ([]string, error) {
	shares, err := liveShares(ctx, st, userID)
	if err != nil {
		return nil, err
	}
	var agentIDs []string
	for _, share := range shares {
		if share.WorkerID == workerID {
			agentIDs = append(agentIDs, share.AgentID)
		}
	}
	return agentIDs, nil
}

// keepLiveShares is the one place that decides whether a stored share still
// gives access. It deletes a row whose chat or Worker is gone, so that access
// never comes back by itself, and it only hides one that is archived. A store
// error deletes nothing.
func keepLiveShares(ctx context.Context, st store.Store, rows []store.ChatShare) ([]store.ChatShare, error) {
	chatsByWorker := make(map[string]map[string]bool)
	stale := make(map[string][]string)
	var live []store.ChatShare
	for _, row := range rows {
		chats, loaded := chatsByWorker[row.WorkerID]
		if !loaded {
			worker, err := st.Workers().GetByID(ctx, row.WorkerID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, fmt.Errorf("load worker: %w", err)
			}
			if err == nil {
				if chats, err = chatsOnWorker(ctx, st, worker); err != nil {
					return nil, err
				}
			}
			chatsByWorker[row.WorkerID] = chats
		}
		shareable, exists := chats[row.AgentID]
		switch {
		case !exists:
			stale[row.UserID] = append(stale[row.UserID], row.AgentID)
		case shareable:
			live = append(live, row)
		}
	}
	for rowUserID, agentIDs := range stale {
		userID, err := mintRowUserID(rowUserID)
		if err != nil {
			return nil, err
		}
		if err := st.ChatShares().DeleteByUserAndAgents(ctx, userID, agentIDs); err != nil {
			return nil, fmt.Errorf("delete stale chat shares: %w", err)
		}
	}
	return live, nil
}

// chatsOnWorker maps the id of every tab on worker to whether it is a chat that
// can be shared now: a root agent in a workspace that is not archived, on a
// Worker that is not deregistering.
func chatsOnWorker(ctx context.Context, st store.Store, worker *store.Worker) (map[string]bool, error) {
	owner, err := mintRowUserID(worker.RegisteredBy)
	if err != nil {
		return nil, err
	}
	tabs, err := st.Layout().ListOwnedTabsByWorker(ctx, owner, worker.ID)
	if err != nil {
		return nil, fmt.Errorf("list worker tabs: %w", err)
	}
	chats := make(map[string]bool, len(tabs))
	for _, tab := range tabs {
		chats[tab.TabID] = auth.WorkerUsableNow(worker) &&
			tab.TabType == leapmuxv1.TabType_TAB_TYPE_AGENT &&
			tab.NativeRootAgentID == "" &&
			tab.ArchiveState == leapmuxv1.WorkspaceArchiveState_WORKSPACE_ARCHIVE_STATE_ACTIVE
	}
	return chats, nil
}
