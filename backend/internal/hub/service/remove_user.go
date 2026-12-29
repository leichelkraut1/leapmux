package service

import (
	"context"
	"fmt"

	"github.com/leapmux/leapmux/internal/hub/auth"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/util/userid"
)

// removedUser is what removeUserInTx leaves for the effects after the commit.
type removedUser struct {
	userID         string
	workerIDs      []string
	authGeneration int64
}

// removeUserInTx soft-deletes an account with everything it owns and every
// credential it holds. adminRefusal is returned when the account is a live
// administrator; nil permits that removal.
//
// The caller holds the user-auth lock of uid in tx, and calls applyEffects
// after the commit.
func removeUserInTx(ctx context.Context, tx store.Store, uid userid.UserID, adminRefusal error) (removedUser, error) {
	removed := removedUser{userID: uid.String()}
	isAdmin, err := tx.Users().LockForRemoval(ctx, removed.userID)
	if err != nil {
		return removedUser{}, err
	}
	if isAdmin && adminRefusal != nil {
		return removedUser{}, adminRefusal
	}
	// Registration holds this same owner lock. Collect before deleting,
	// through this transaction, so every worker deleted here is told to
	// stop.
	removed.workerIDs, err = liveWorkerIDs(ctx, tx, uid)
	if err != nil {
		return removedUser{}, err
	}
	if err := tx.Workers().MarkAllDeletedByUser(ctx, uid); err != nil {
		return removedUser{}, fmt.Errorf("mark workers deleted: %w", err)
	}
	if err := tx.Workspaces().SoftDeleteAllByUser(ctx, uid); err != nil {
		return removedUser{}, fmt.Errorf("soft-delete workspaces: %w", err)
	}
	// User deletion implies every credential the user had dies with
	// it. The teardown must run BEFORE the soft-delete below:
	// LockUserAuthState filters `deleted_at IS NULL`, so a revoke
	// that ran after tx.Users().Delete would abort the transaction
	// and lose the cross-process teardown. store.RevokeUserTokens
	// states the rule.
	if _, _, removed.authGeneration, err = RevokeCredentialsAfterRotation(ctx, tx, uid, false); err != nil {
		return removedUser{}, err
	}
	// Soft-delete does not CASCADE. Clear passkey state now so credential_id
	// uniqueness and encrypted material do not linger, the provider links so
	// the same person can be added again, and the shares so they never come
	// back.
	if err := RevokePasskeyAuthState(ctx, tx, removed.userID); err != nil {
		return removedUser{}, err
	}
	if err := tx.OAuthUserLinks().DeleteByUser(ctx, uid); err != nil {
		return removedUser{}, fmt.Errorf("delete provider links: %w", err)
	}
	if err := tx.ChatShares().DeleteByUser(ctx, uid); err != nil {
		return removedUser{}, fmt.Errorf("delete chat shares: %w", err)
	}
	if err := tx.Users().Delete(ctx, removed.userID); err != nil {
		return removedUser{}, err
	}
	return removed, nil
}

// applyEffects runs AFTER the commit, never inside it. SendDeregister tells a
// connected worker to stop and moves worker-manager state, so a rollback after
// it would leave a worker told it was deleted when it was not.
func (r removedUser) applyEffects(ctx context.Context, lifecycle *auth.CredentialLifecycleEffects, workerEffects *WorkerDeregisterEffects) {
	lifecycle.UserRevoked(r.userID, r.authGeneration)
	for _, workerID := range r.workerIDs {
		workerEffects.Apply(ctx, workerID, r.userID)
	}
}
