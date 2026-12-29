package storetest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/util/userid"
)

func (s *Suite) testChatShares(t *testing.T) {
	share := func(t *testing.T, st store.Store, userID, workerID, agentID string) {
		t.Helper()
		require.NoError(t, st.ChatShares().Create(ctx, store.CreateChatShareParams{
			UserID: userid.MustNew(userID), WorkerID: workerID, AgentID: agentID,
		}))
	}
	shared := func(t *testing.T, st store.Store, userID string) []string {
		t.Helper()
		rows, err := st.ChatShares().ListByUser(ctx, userid.MustNew(userID))
		require.NoError(t, err)
		return store.MapSlice(rows, func(r store.ChatShare) string { return r.AgentID })
	}

	t.Run("create is idempotent and lists by user", func(t *testing.T) {
		st := s.NewStore(t)
		owner := SeedUser(t, st, "cs-owner")
		guest := SeedUser(t, st, "cs-guest")
		other := SeedUser(t, st, "cs-other")
		worker := SeedWorker(t, st, owner.ID)

		share(t, st, guest.ID, worker.ID, "agent-1")
		before, err := st.ChatShares().ListByUser(ctx, userid.MustNew(guest.ID))
		require.NoError(t, err)
		require.Len(t, before, 1)
		assert.Equal(t, guest.ID, before[0].UserID)
		assert.Equal(t, worker.ID, before[0].WorkerID)
		assert.Equal(t, "agent-1", before[0].AgentID)
		assert.False(t, before[0].CreatedAt.IsZero())

		share(t, st, guest.ID, worker.ID, "agent-1")
		after, err := st.ChatShares().ListByUser(ctx, userid.MustNew(guest.ID))
		require.NoError(t, err)
		assert.Equal(t, before, after, "a repeated share must leave the row unchanged")

		// Two people may use the same chat.
		share(t, st, other.ID, worker.ID, "agent-1")
		assert.Equal(t, []string{"agent-1"}, shared(t, st, other.ID))
		assert.Empty(t, shared(t, st, owner.ID))
	})

	t.Run("refuses incomplete and dangling shares", func(t *testing.T) {
		st := s.NewStore(t)
		owner := SeedUser(t, st, "cs-bad-owner")
		guest := SeedUser(t, st, "cs-bad-guest")
		worker := SeedWorker(t, st, owner.ID)

		for name, p := range map[string]store.CreateChatShareParams{
			"no user":        {WorkerID: worker.ID, AgentID: "agent"},
			"unknown user":   {UserID: userid.MustNew("missing"), WorkerID: worker.ID, AgentID: "agent"},
			"unknown worker": {UserID: userid.MustNew(guest.ID), WorkerID: "missing", AgentID: "agent"},
			"no agent":       {UserID: userid.MustNew(guest.ID), WorkerID: worker.ID},
		} {
			require.Error(t, st.ChatShares().Create(ctx, p), name)
		}
		assert.Empty(t, shared(t, st, guest.ID))
	})

	t.Run("delete removes only what it names", func(t *testing.T) {
		st := s.NewStore(t)
		owner := SeedUser(t, st, "cs-del-owner")
		guest := SeedUser(t, st, "cs-del-guest")
		other := SeedUser(t, st, "cs-del-other")
		worker := SeedWorker(t, st, owner.ID)
		for _, agentID := range []string{"a", "b", "c", "d"} {
			share(t, st, guest.ID, worker.ID, agentID)
			share(t, st, other.ID, worker.ID, agentID)
		}
		guestID := userid.MustNew(guest.ID)

		one := store.DeleteChatShareParams{UserID: guestID, AgentID: "a"}
		require.NoError(t, st.ChatShares().Delete(ctx, one))
		require.NoError(t, st.ChatShares().Delete(ctx, one), "a missing share is not an error")
		assert.ElementsMatch(t, []string{"b", "c", "d"}, shared(t, st, guest.ID))

		require.NoError(t, st.ChatShares().DeleteByUserAndAgents(ctx, guestID, nil))
		assert.ElementsMatch(t, []string{"b", "c", "d"}, shared(t, st, guest.ID), "an empty list deletes nothing")

		// Longer than one statement's IN list, with the live ids at both ends.
		agentIDs := []string{"b"}
		for i := range 1000 {
			agentIDs = append(agentIDs, fmt.Sprintf("missing-%d", i))
		}
		require.NoError(t, st.ChatShares().DeleteByUserAndAgents(ctx, guestID, append(agentIDs, "c")))
		assert.Equal(t, []string{"d"}, shared(t, st, guest.ID))

		require.NoError(t, st.ChatShares().DeleteByUser(ctx, guestID))
		assert.Empty(t, shared(t, st, guest.ID))
		assert.ElementsMatch(t, []string{"a", "b", "c", "d"}, shared(t, st, other.ID),
			"another person's shares must survive")
	})

	t.Run("list by worker owner covers only the owner's live workers", func(t *testing.T) {
		st := s.NewStore(t)
		owner := SeedUser(t, st, "cs-list-owner")
		stranger := SeedUser(t, st, "cs-list-stranger")
		guest := SeedUser(t, st, "cs-list-guest")
		live := SeedWorker(t, st, owner.ID)
		gone := SeedWorker(t, st, owner.ID)
		foreign := SeedWorker(t, st, stranger.ID)
		share(t, st, guest.ID, live.ID, "on-live")
		share(t, st, stranger.ID, live.ID, "on-live")
		share(t, st, guest.ID, gone.ID, "on-gone")
		share(t, st, guest.ID, foreign.ID, "on-foreign")
		require.NoError(t, st.Workers().MarkDeleted(ctx, gone.ID))

		rows, err := st.ChatShares().ListByWorkerOwner(ctx, userid.MustNew(owner.ID))
		require.NoError(t, err)
		assert.ElementsMatch(t,
			[]string{guest.ID + "/on-live", stranger.ID + "/on-live"},
			store.MapSlice(rows, func(r store.ChatShare) string { return r.UserID + "/" + r.AgentID }))

		rows, err = st.ChatShares().ListByWorkerOwner(ctx, userid.MustNew(guest.ID))
		require.NoError(t, err)
		assert.Empty(t, rows)
		assert.ElementsMatch(t, []string{"on-live", "on-gone", "on-foreign"}, shared(t, st, guest.ID))
	})

	t.Run("soft delete keeps shares and hard delete cascades", func(t *testing.T) {
		st := s.NewStore(t)
		owner := SeedUser(t, st, "cs-hard-owner")
		guest := SeedUser(t, st, "cs-hard-guest")
		kept := SeedWorker(t, st, owner.ID)
		gone := SeedWorker(t, st, owner.ID)
		share(t, st, guest.ID, kept.ID, "kept")
		share(t, st, guest.ID, gone.ID, "gone")
		past := time.Now().Add(-48 * time.Hour)
		cutoff := time.Now().Add(-24 * time.Hour)

		require.NoError(t, st.Workers().MarkDeleted(ctx, gone.ID))
		assert.ElementsMatch(t, []string{"kept", "gone"}, shared(t, st, guest.ID))
		require.NoError(t, st.TestHelper().SetDeletedAt(ctx, store.EntityWorkers, gone.ID, past))
		_, err := st.Cleanup().HardDeleteWorkersBefore(ctx, cutoff)
		require.NoError(t, err)
		assert.Equal(t, []string{"kept"}, shared(t, st, guest.ID))

		require.NoError(t, st.Users().Delete(ctx, guest.ID))
		assert.Equal(t, []string{"kept"}, shared(t, st, guest.ID),
			"a soft delete fires no cascade, so account removal must delete the shares itself")
		require.NoError(t, st.TestHelper().SetDeletedAt(ctx, store.EntityUsers, guest.ID, past))
		_, err = st.Cleanup().HardDeleteUsersBefore(ctx, cutoff)
		require.NoError(t, err)
		assert.Empty(t, shared(t, st, guest.ID))
	})

	t.Run("a zero user lists nothing and deletes nothing", func(t *testing.T) {
		st := s.NewStore(t)
		zero := userid.UserID{}
		rows, err := st.ChatShares().ListByUser(ctx, zero)
		require.NoError(t, err)
		assert.Empty(t, rows)
		rows, err = st.ChatShares().ListByWorkerOwner(ctx, zero)
		require.NoError(t, err)
		assert.Empty(t, rows)
		require.ErrorIs(t, st.ChatShares().Delete(ctx, store.DeleteChatShareParams{AgentID: "a"}), store.ErrInvalidArgument)
		require.ErrorIs(t, st.ChatShares().DeleteByUser(ctx, zero), store.ErrInvalidArgument)
		require.ErrorIs(t, st.ChatShares().DeleteByUserAndAgents(ctx, zero, []string{"a"}), store.ErrInvalidArgument)
	})
}
