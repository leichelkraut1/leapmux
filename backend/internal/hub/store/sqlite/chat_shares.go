package sqlite

import (
	"context"

	"github.com/leapmux/leapmux/internal/hub/store"
	gendb "github.com/leapmux/leapmux/internal/hub/store/sqlite/generated/db"
	"github.com/leapmux/leapmux/internal/hub/store/sqlutil"
	"github.com/leapmux/leapmux/internal/util/userid"
)

type chatShareStore struct {
	conn *sqliteConn
}

var _ store.ChatShareStore = (*chatShareStore)(nil)

func fromDBChatShare(r gendb.ChatShare) store.ChatShare {
	return store.ChatShare{
		UserID:    r.UserID,
		WorkerID:  r.WorkerID,
		AgentID:   r.AgentID,
		CreatedAt: r.CreatedAt.Time,
	}
}

func (s *chatShareStore) Create(ctx context.Context, p store.CreateChatShareParams) error {
	return s.conn.queryError(s.conn.q.CreateChatShare(ctx, gendb.CreateChatShareParams{
		UserID:   p.UserID.String(),
		WorkerID: p.WorkerID,
		AgentID:  p.AgentID,
	}))
}

func (s *chatShareStore) Delete(ctx context.Context, p store.DeleteChatShareParams) error {
	user, ok := userid.OwnerFilter(p.UserID)
	if !ok {
		// A revocation must never report success for a user it did not address.
		return store.ErrInvalidArgument
	}
	return s.conn.queryError(s.conn.q.DeleteChatShare(ctx, gendb.DeleteChatShareParams{
		UserID:  user,
		AgentID: p.AgentID,
	}))
}

func (s *chatShareStore) DeleteByUser(ctx context.Context, userID userid.UserID) error {
	user, ok := userid.OwnerFilter(userID)
	if !ok {
		// A revocation must never report success for a user it did not address.
		return store.ErrInvalidArgument
	}
	return s.conn.queryError(s.conn.q.DeleteChatSharesByUser(ctx, user))
}

func (s *chatShareStore) DeleteByUserAndAgents(ctx context.Context, userID userid.UserID, agentIDs []string) error {
	user, ok := userid.OwnerFilter(userID)
	if !ok {
		// A revocation must never report success for a user it did not address.
		return store.ErrInvalidArgument
	}
	return sqlutil.ChunkRange(len(agentIDs), sqlutil.TabIDsPerDelete, func(start, end int) error {
		return s.conn.queryError(s.conn.q.DeleteChatSharesByUserAndAgents(ctx, gendb.DeleteChatSharesByUserAndAgentsParams{
			UserID:   user,
			AgentIds: agentIDs[start:end],
		}))
	})
}

func (s *chatShareStore) ListByUser(ctx context.Context, userID userid.UserID) ([]store.ChatShare, error) {
	user, ok := userid.OwnerFilter(userID)
	if !ok {
		return nil, nil
	}
	rows, err := s.conn.q.ListChatSharesByUser(ctx, user)
	if err != nil {
		return nil, s.conn.queryError(err)
	}
	return store.MapSlice(rows, fromDBChatShare), nil
}

func (s *chatShareStore) ListByWorkerOwner(ctx context.Context, ownerID userid.UserID) ([]store.ChatShare, error) {
	owner, ok := userid.OwnerFilter(ownerID)
	if !ok {
		return nil, nil
	}
	rows, err := s.conn.q.ListChatSharesByWorkerOwner(ctx, owner)
	if err != nil {
		return nil, s.conn.queryError(err)
	}
	return store.MapSlice(rows, fromDBChatShare), nil
}
