package service

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"

	"github.com/leapmux/leapmux/generated/contracts"
	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	"github.com/leapmux/leapmux/internal/hub/auth"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/hub/workermgr"
	"github.com/leapmux/leapmux/internal/util/userid"
	"github.com/leapmux/leapmux/util/validate"
)

// SharingServiceDeps carries the collaborators of SharingService.
type SharingServiceDeps struct {
	Store         store.Store
	WorkerManager *workermgr.Manager
	Channels      *ChannelService
	Lifecycle     *auth.CredentialLifecycleEffects
	WorkerEffects *WorkerDeregisterEffects
}

// SharingService manages who may sign in and which chats each person may use.
type SharingService struct {
	store         store.Store
	workerMgr     *workermgr.Manager
	channels      *ChannelService
	lifecycle     *auth.CredentialLifecycleEffects
	workerEffects *WorkerDeregisterEffects
}

// NewSharingService creates a SharingService.
func NewSharingService(deps SharingServiceDeps) *SharingService {
	return &SharingService{
		store:         deps.Store,
		workerMgr:     deps.WorkerManager,
		channels:      deps.Channels,
		lifecycle:     deps.Lifecycle,
		workerEffects: deps.WorkerEffects,
	}
}

// requireBrowserSession refuses every token, because an agent could use one
// saved on the PC. SCOPE_NEVER already refuses a scoped token, and this keeps
// the rule if a credential without a session ever becomes unscoped.
func requireBrowserSession(ctx context.Context) (*auth.UserInfo, error) {
	user, err := auth.MustGetUser(ctx)
	if err != nil {
		return nil, err
	}
	if user.Credential.SessionID() == "" {
		return nil, connect.Errorf(connect.CodePermissionDenied, "sharing requires a browser session")
	}
	return user, nil
}

func requireSharingAdmin(ctx context.Context) (*auth.UserInfo, error) {
	user, err := requireBrowserSession(ctx)
	if err != nil {
		return nil, err
	}
	if !user.IsAdmin {
		return nil, connect.Errorf(connect.CodePermissionDenied, "administrator privileges are required")
	}
	return user, nil
}

// ListPeople lists every account and the chats on the caller's own Workers that
// each one may use.
func (s *SharingService) ListPeople(ctx context.Context, _ *leapmuxv1.ListPeopleRequest) (*leapmuxv1.ListPeopleResponse, error) {
	caller, err := requireSharingAdmin(ctx)
	if err != nil {
		return nil, err
	}
	agentIDs, err := s.sharedByCaller(ctx, caller)
	if err != nil {
		return nil, err
	}
	resp := &leapmuxv1.ListPeopleResponse{}
	cursor := ""
	for {
		page, err := s.store.Users().ListAll(ctx, store.ListAllUsersParams{
			Cursor: cursor, Limit: contracts.MaxPageLimit,
		})
		if err != nil {
			return nil, storeConnectError(err, "list people")
		}
		for _, user := range page.Rows {
			person, err := s.person(ctx, user.ID, user.Email, user.IsAdmin, user.EmailVerified, agentIDs[user.ID])
			if err != nil {
				return nil, err
			}
			resp.People = append(resp.People, person)
		}
		if page.NextCursor == "" {
			return resp, nil
		}
		cursor = page.NextCursor
	}
}

// sharedByCaller maps each user id to the chats on the caller's own Workers
// that the user may use.
func (s *SharingService) sharedByCaller(ctx context.Context, caller *auth.UserInfo) (map[string][]string, error) {
	rows, err := s.store.ChatShares().ListByWorkerOwner(ctx, caller.ID)
	if err != nil {
		return nil, storeConnectError(err, "list chat shares")
	}
	shares, err := keepLiveShares(ctx, s.store, rows)
	if err != nil {
		return nil, storeConnectError(err, "list chat shares")
	}
	agentIDs := make(map[string][]string)
	for _, share := range shares {
		agentIDs[share.UserID] = append(agentIDs[share.UserID], share.AgentID)
	}
	return agentIDs, nil
}

func (s *SharingService) person(ctx context.Context, userID, email string, isAdmin, emailVerified bool, agentIDs []string) (*leapmuxv1.SharingPerson, error) {
	uid, err := mintRowUserID(userID)
	if err != nil {
		return nil, err
	}
	links, err := s.store.OAuthUserLinks().ListByUser(ctx, uid)
	if err != nil {
		return nil, storeConnectError(err, "list sign-in links")
	}
	return &leapmuxv1.SharingPerson{
		UserId:        userID,
		Email:         email,
		IsAdmin:       isAdmin,
		HasSignedIn:   len(links) > 0,
		AgentIds:      agentIDs,
		EmailVerified: emailVerified,
	}, nil
}

// AddPerson lets the holder of an email address sign in.
func (s *SharingService) AddPerson(ctx context.Context, req *leapmuxv1.AddPersonRequest) (*leapmuxv1.AddPersonResponse, error) {
	caller, err := requireSharingAdmin(ctx)
	if err != nil {
		return nil, err
	}
	email := strings.ToLower(strings.TrimSpace(req.GetEmail()))
	if err := validate.ValidateEmail(email); err != nil {
		return nil, wrappedConnectError(connect.CodeInvalidArgument, err)
	}
	user, err := s.store.Users().GetByEmail(ctx, email)
	switch {
	case errors.Is(err, store.ErrNotFound):
		if user, err = CreateInvitedAccount(ctx, s.store, email, false); err != nil {
			return nil, storeConnectError(err, "add person")
		}
	case err != nil:
		return nil, storeConnectError(err, "add person")
	case user.IsAdmin:
		return nil, connect.Errorf(connect.CodeAlreadyExists, "This person is already an administrator.")
	case !user.EmailVerified:
		// Whoever created this account never proved the address. Admitting it
		// would give them the chats meant for the owner of the address.
		return nil, errUnverifiedPerson()
	}
	agentIDs, err := s.sharedByCaller(ctx, caller)
	if err != nil {
		return nil, err
	}
	person, err := s.person(ctx, user.ID, user.Email, user.IsAdmin, user.EmailVerified, agentIDs[user.ID])
	if err != nil {
		return nil, err
	}
	return &leapmuxv1.AddPersonResponse{Person: person}, nil
}

func errUnverifiedPerson() error {
	return connect.Errorf(connect.CodeFailedPrecondition,
		"An account with this email exists but was never verified. Delete it first.")
}

// RemovePerson deletes a person's account and ends all of their access.
func (s *SharingService) RemovePerson(ctx context.Context, req *leapmuxv1.RemovePersonRequest) (*leapmuxv1.RemovePersonResponse, error) {
	if _, err := requireSharingAdmin(ctx); err != nil {
		return nil, err
	}
	target, err := requestedUserID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	refusal := connect.Errorf(connect.CodeFailedPrecondition, "An administrator cannot be removed here.")
	var removed removedUser
	err = s.store.RunInUserAuthTransaction(ctx, target, func(tx store.Store) error {
		var err error
		removed, err = removeUserInTx(ctx, tx, target, refusal)
		return err
	})
	if err != nil {
		return nil, sharingError(err, "remove person")
	}
	removed.applyEffects(ctx, s.lifecycle, s.workerEffects)
	return &leapmuxv1.RemovePersonResponse{}, nil
}

// SetChatAccess shares one chat on the caller's own Worker with a person, or
// stops sharing it.
func (s *SharingService) SetChatAccess(ctx context.Context, req *leapmuxv1.SetChatAccessRequest) (*leapmuxv1.SetChatAccessResponse, error) {
	caller, err := requireSharingAdmin(ctx)
	if err != nil {
		return nil, err
	}
	target, err := requestedUserID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	// The auth lock of the target makes this wait for a removal of the same
	// person, so a share cannot appear on a deleted account.
	err = s.store.RunInUserAuthTransaction(ctx, target, func(tx store.Store) error {
		worker, isOwner, err := auth.WorkerCanUse(ctx, tx, req.GetWorkerId(), caller.ID)
		if err != nil {
			return err
		}
		if !isOwner {
			return connect.Errorf(connect.CodeNotFound, "worker not found")
		}
		if req.GetAllowed() {
			return shareChat(ctx, tx, target, worker, req.GetAgentId())
		}
		return unshareChat(ctx, tx, target, worker.ID, req.GetAgentId())
	})
	if err != nil {
		return nil, sharingError(err, "set chat access")
	}
	// After the commit, never before: a channel that opens in between must read
	// the new list. The browser reconnects by itself.
	s.channels.CloseChannelsByUserRevocation(target.String(), 0)
	return &leapmuxv1.SetChatAccessResponse{}, nil
}

func shareChat(ctx context.Context, tx store.Store, target userid.UserID, worker *store.Worker, agentID string) error {
	user, err := tx.Users().GetByID(ctx, target.String())
	if err != nil {
		return err
	}
	if user.IsAdmin {
		return connect.Errorf(connect.CodeFailedPrecondition, "A chat cannot be shared with an administrator.")
	}
	// ListPeople shows such an account too, so AddPerson alone cannot keep it out.
	if !user.EmailVerified {
		return errUnverifiedPerson()
	}
	chats, err := chatsOnWorker(ctx, tx, worker)
	if err != nil {
		return err
	}
	if !chats[agentID] {
		return connect.Errorf(connect.CodeNotFound, "chat not found")
	}
	return tx.ChatShares().Create(ctx, store.CreateChatShareParams{
		UserID: target, WorkerID: worker.ID, AgentID: agentID,
	})
}

// unshareChat does not require a chat that can be shared now, so the owner can
// also withdraw one that is archived.
func unshareChat(ctx context.Context, tx store.Store, target userid.UserID, workerID, agentID string) error {
	rows, err := tx.ChatShares().ListByUser(ctx, target)
	if err != nil {
		return err
	}
	// Delete matches the chat id alone, so check the Worker here: a share on
	// somebody else's Worker is not the caller's to withdraw.
	if !slices.ContainsFunc(rows, func(row store.ChatShare) bool {
		return row.AgentID == agentID && row.WorkerID == workerID
	}) {
		return nil
	}
	return tx.ChatShares().Delete(ctx, store.DeleteChatShareParams{UserID: target, AgentID: agentID})
}

// ListMySharedChats lists the chats shared with the caller.
func (s *SharingService) ListMySharedChats(ctx context.Context, _ *leapmuxv1.ListMySharedChatsRequest) (*leapmuxv1.ListMySharedChatsResponse, error) {
	user, err := requireBrowserSession(ctx)
	if err != nil {
		return nil, err
	}
	shares, err := liveShares(ctx, s.store, user.ID)
	if err != nil {
		return nil, storeConnectError(err, "list shared chats")
	}
	resp := &leapmuxv1.ListMySharedChatsResponse{}
	for _, share := range shares {
		resp.Chats = append(resp.Chats, &leapmuxv1.SharedChat{
			AgentId:      share.AgentID,
			WorkerId:     share.WorkerID,
			WorkerOnline: s.workerMgr.OnlineForTrustedPath(share.WorkerID),
		})
	}
	return resp, nil
}

func requestedUserID(raw string) (userid.UserID, error) {
	uid, ok := userid.New(raw)
	if !ok {
		return userid.UserID{}, connect.Errorf(connect.CodeInvalidArgument, "user_id is required")
	}
	return uid, nil
}

// sharingError keeps a refusal that the transaction chose and maps the rest.
func sharingError(err error, op string) error {
	if connectErr, ok := errors.AsType[*connect.Error](err); ok {
		return connectErr
	}
	return storeConnectError(err, op)
}
