package store

import (
	"context"
	"time"

	"github.com/leapmux/leapmux/internal/util/userid"
)

// ChatShare lets one user use one root chat on somebody else's Worker.
type ChatShare struct {
	UserID    string
	WorkerID  string
	AgentID   string
	CreatedAt time.Time
}

type CreateChatShareParams struct {
	UserID   userid.UserID
	WorkerID string
	AgentID  string
}

type DeleteChatShareParams struct {
	UserID  userid.UserID
	AgentID string
}

type ChatShareStore interface {
	// Create shares one chat with one user. A share that already exists stays
	// unchanged and is not an error.
	Create(ctx context.Context, p CreateChatShareParams) error
	// Delete removes one share. A missing share is not an error.
	Delete(ctx context.Context, p DeleteChatShareParams) error
	// DeleteByUser removes every share of one user. Removing an account must
	// call it: Users().Delete is a soft delete, so no cascade fires.
	DeleteByUser(ctx context.Context, userID userid.UserID) error
	// DeleteByUserAndAgents removes the user's shares of the listed chats.
	DeleteByUserAndAgents(ctx context.Context, userID userid.UserID, agentIDs []string) error
	// ListByUser returns the chats shared WITH a user, oldest first. A row does
	// not prove access: the chat or its Worker can be gone.
	ListByUser(ctx context.Context, userID userid.UserID) ([]ChatShare, error)
	// ListByWorkerOwner returns the shares of chats on the live Workers that
	// ownerID registered.
	ListByWorkerOwner(ctx context.Context, ownerID userid.UserID) ([]ChatShare, error)
}
