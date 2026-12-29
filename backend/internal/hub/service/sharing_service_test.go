package service_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	"github.com/leapmux/leapmux/generated/proto/leapmux/v1/leapmuxv1connect"
	"github.com/leapmux/leapmux/internal/authscope"
	"github.com/leapmux/leapmux/internal/hub/auth"
	"github.com/leapmux/leapmux/internal/hub/channelmgr"
	"github.com/leapmux/leapmux/internal/hub/oauthapp"
	"github.com/leapmux/leapmux/internal/hub/password"
	"github.com/leapmux/leapmux/internal/hub/service"
	"github.com/leapmux/leapmux/internal/hub/servicetest"
	"github.com/leapmux/leapmux/internal/hub/settings"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/hub/store/storetest"
	hubtestutil "github.com/leapmux/leapmux/internal/hub/testutil"
	"github.com/leapmux/leapmux/internal/hub/workermgr"
	"github.com/leapmux/leapmux/internal/hub/workermgr/workermgrtest"
	"github.com/leapmux/leapmux/internal/util/id"
	"github.com/leapmux/leapmux/internal/util/testutil"
	"github.com/leapmux/leapmux/internal/util/userid"
)

// sharingEnv is a hub where an administrator owns one Worker with two chats.
type sharingEnv struct {
	sharing      leapmuxv1connect.SharingServiceClient
	channels     leapmuxv1connect.ChannelServiceClient
	auth         leapmuxv1connect.AuthServiceClient
	svc          *service.SharingService
	store        store.Store
	validator    *auth.TokenValidator
	workerMgr    *workermgr.Manager
	channelMgr   *channelmgr.Manager
	pending      *workermgr.PendingRequests
	guests       atomic.Bool
	adminID      string
	admin        string
	workerID     string
	chat, second string
}

func setupSharing(t *testing.T) *sharingEnv {
	t.Helper()
	st := openMemoryStore(t)
	tv, err := auth.NewTokenValidator(st, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	env := &sharingEnv{store: st, validator: tv, channelMgr: channelmgr.New(0)}
	env.guests.Store(true)
	env.workerMgr = workermgr.New(service.NewWorkerReachAuthorizer(st))
	env.pending = workermgr.NewPendingRequests(func() time.Duration { return settings.DefaultTimeouts.APITimeout() })
	interceptor, contexts := hubtestutil.NewAuthInterceptor(t, auth.InterceptorOptions{
		Store: st, TokenValidator: tv,
		Policy: func(context.Context) auth.Policy { return auth.Policy{NonAdminsAreGuests: env.guests.Load()} },
	})
	server := connect.NewServer(interceptor)
	channelSvc := service.NewChannelService(st, env.workerMgr, env.channelMgr, env.pending, contexts)
	lifecycle := auth.NewCredentialLifecycleEffects(contexts, channelSvc, env.channelMgr)
	env.svc = service.NewSharingService(service.SharingServiceDeps{
		Store: st, WorkerManager: env.workerMgr, Channels: channelSvc, Lifecycle: lifecycle,
		WorkerEffects: service.NewWorkerDeregisterEffects(nil, nil, nil),
	})
	leapmuxv1connect.RegisterSharingServiceHandler(server, env.svc)
	leapmuxv1connect.RegisterChannelServiceHandler(server, channelSvc)
	leapmuxv1connect.RegisterAuthServiceHandler(server, service.NewAuthService(
		servicetest.AuthServiceDeps(st, testConfig(), servicetest.NewSettingsManager(t, st), lifecycle)))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)
	httpServer := httptest.NewServer(mux)
	t.Cleanup(httpServer.Close)
	client := connect.NewClient(connecthttp.NewTransport(httpServer.Client(), httpServer.URL))
	env.sharing = leapmuxv1connect.NewSharingServiceClient(client)
	env.channels = leapmuxv1connect.NewChannelServiceClient(client)
	env.auth = leapmuxv1connect.NewAuthServiceClient(client)

	env.adminID, env.admin = env.account(t, "you@example.com", true)
	env.workerID = storetest.SeedWorker(t, st, env.adminID).ID
	_, env.chat = seedHostedTab(t, st, env.adminID, env.workerID)
	env.second = env.addChat(t)
	return env
}

func (e *sharingEnv) addChat(t *testing.T) string {
	t.Helper()
	owner := userid.MustNew(e.adminID)
	tabs, err := e.store.Layout().ListOwnedTabsByWorker(t.Context(), owner, e.workerID)
	require.NoError(t, err)
	tabID := id.Generate()
	require.NoError(t, e.store.Layout().UpsertTab(t.Context(), store.UpsertLayoutTabParams{
		UserID: owner, WorkspaceID: tabs[0].WorkspaceID, WorkerID: e.workerID, TileID: tabs[0].TileID,
		TabType: leapmuxv1.TabType_TAB_TYPE_AGENT, TabID: tabID, Position: "b",
	}))
	return tabID
}

// account creates an invited account and signs it in.
func (e *sharingEnv) account(t *testing.T, email string, isAdmin bool) (userID, session string) {
	t.Helper()
	user, err := service.CreateInvitedAccount(t.Context(), e.store, email, isAdmin)
	require.NoError(t, err)
	created, err := auth.CreateSession(t.Context(), e.store, hubtestutil.TestSecretHasher(), userid.MustNew(user.ID),
		auth.SessionCreationOptions{Lifetime: time.Hour, Proof: auth.SignInProvedFactor})
	require.NoError(t, err)
	return user.ID, created.Token
}

func (e *sharingEnv) setAccess(t *testing.T, userID, workerID, agentID string, allowed bool) error {
	t.Helper()
	_, err := e.sharing.SetChatAccess(authedReq(t.Context(), &leapmuxv1.SetChatAccessRequest{
		UserId: userID, WorkerId: workerID, AgentId: agentID, Allowed: allowed,
	}, e.admin))
	return err
}

func (e *sharingEnv) storedShares(t *testing.T, userID string) []string {
	t.Helper()
	rows, err := e.store.ChatShares().ListByUser(t.Context(), userid.MustNew(userID))
	require.NoError(t, err)
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.AgentID)
	}
	return ids
}

func (e *sharingEnv) people(t *testing.T, session string) map[string]*leapmuxv1.SharingPerson {
	t.Helper()
	resp, err := e.sharing.ListPeople(authedReq(t.Context(), &leapmuxv1.ListPeopleRequest{}, session))
	require.NoError(t, err)
	people := make(map[string]*leapmuxv1.SharingPerson)
	for _, person := range resp.GetPeople() {
		people[person.GetUserId()] = person
	}
	return people
}

// connectWorker brings the Worker online. It accepts every channel, after
// beforeAccept when that is set.
func (e *sharingEnv) connectWorker(t *testing.T, beforeAccept func()) <-chan *leapmuxv1.ConnectResponse {
	t.Helper()
	sent := make(chan *leapmuxv1.ConnectResponse, 16)
	conn := workermgrtest.NewConnWithWrite(t, e.workerID, func(msg *leapmuxv1.ConnectResponse) error {
		if open := msg.GetChannelOpen(); open != nil {
			if beforeAccept != nil {
				beforeAccept()
			}
			e.pending.Complete(msg.GetRequestId(), &leapmuxv1.ConnectRequest{
				Payload: &leapmuxv1.ConnectRequest_ChannelOpenResp{ChannelOpenResp: &leapmuxv1.ChannelOpenResponse{
					ChannelId: open.GetChannelId(), HandshakePayload: []byte("worker"), MaxMessageSize: open.GetMaxMessageSize(),
				}},
			})
		}
		sent <- msg
		return nil
	})
	requireWorkerConnectionRegistration(t, e.workerMgr, conn)
	return sent
}

func (e *sharingEnv) open(t *testing.T, session string) (*leapmuxv1.OpenChannelResponse, error) {
	t.Helper()
	return e.channels.OpenChannel(authedReq(testutil.DeadlineContext(t), &leapmuxv1.OpenChannelRequest{
		WorkerId: e.workerID, HandshakePayload: []byte("client"),
	}, session))
}

func (e *sharingEnv) apiToken(t *testing.T, userID string) string {
	t.Helper()
	tokenID, secret := id.Generate(), auth.MintAccessSecret()
	require.NoError(t, e.store.APITokens().Create(t.Context(), store.CreateAPITokenParams{
		Issuance: store.APITokenIssuanceAuthorizationCode, ID: tokenID, UserID: userid.MustNew(userID),
		ClientID: oauthapp.ControlCLIClientID, InstallationName: "cli",
		GrantedScopes: authscope.EveryGrantableScope().String(), SecretHash: e.validator.HashSecret(secret),
	}))
	return auth.FormatBearer(auth.BearerKindAPI, tokenID, secret)
}

func (e *sharingEnv) delegation(t *testing.T, userID, workerID string) string {
	t.Helper()
	tokenID, secret := id.Generate(), auth.MintAccessSecret()
	require.NoError(t, e.store.DelegationTokens().Create(t.Context(), store.CreateDelegationTokenParams{
		GrantedScopes: authscope.DelegationCeiling().String(), ID: tokenID, UserID: userid.MustNew(userID),
		WorkerID: workerID, SecretHash: e.validator.HashSecret(secret), ExpiresAt: time.Now().Add(time.Hour),
	}))
	return auth.FormatBearer(auth.BearerKindDelegation, tokenID, secret)
}

func bearerCtx(t *testing.T, bearer string) context.Context {
	t.Helper()
	ctx, info := connect.NewClientContext(t.Context())
	info.RequestHeader().Set("Authorization", "Bearer "+bearer)
	return ctx
}

func sharingCalls(client leapmuxv1connect.SharingServiceClient) map[string]func(context.Context) error {
	return map[string]func(context.Context) error{
		"ListPeople": func(ctx context.Context) error {
			_, err := client.ListPeople(ctx, &leapmuxv1.ListPeopleRequest{})
			return err
		},
		"AddPerson": func(ctx context.Context) error {
			_, err := client.AddPerson(ctx, &leapmuxv1.AddPersonRequest{Email: "new@example.com"})
			return err
		},
		"RemovePerson": func(ctx context.Context) error {
			_, err := client.RemovePerson(ctx, &leapmuxv1.RemovePersonRequest{UserId: "somebody"})
			return err
		},
		"SetChatAccess": func(ctx context.Context) error {
			_, err := client.SetChatAccess(ctx, &leapmuxv1.SetChatAccessRequest{UserId: "somebody"})
			return err
		},
		"ListMySharedChats": func(ctx context.Context) error {
			_, err := client.ListMySharedChats(ctx, &leapmuxv1.ListMySharedChatsRequest{})
			return err
		},
	}
}

func TestSharingCallsNeedAnAdministratorInABrowser(t *testing.T) {
	t.Parallel()
	env := setupSharing(t)
	_, guest := env.account(t, "guest@example.com", false)
	cli, delegation := env.apiToken(t, env.adminID), env.delegation(t, env.adminID, env.workerID)
	for name, call := range sharingCalls(env.sharing) {
		for _, guests := range []bool{true, false} {
			env.guests.Store(guests)
			ctx, _ := authedReq(t.Context(), &struct{}{}, guest)
			if name == "ListMySharedChats" {
				assert.NoError(t, call(ctx), name)
			} else {
				assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(call(ctx)), "%s as a non-administrator", name)
			}
		}
		assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(call(bearerCtx(t, cli))), "%s with a CLI token", name)
		assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(call(bearerCtx(t, delegation))), "%s with a delegation token", name)
	}

	// The handlers refuse a token by themselves, whatever its scopes are.
	ctx := auth.WithUser(t.Context(), &auth.UserInfo{
		ID: userid.MustNew(env.adminID), IsAdmin: true,
		Credential: auth.APICredential("token"), Scopes: authscope.UnscopedGrant(),
	})
	_, err := env.svc.ListPeople(ctx, &leapmuxv1.ListPeopleRequest{})
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	_, err = env.svc.ListMySharedChats(ctx, &leapmuxv1.ListMySharedChatsRequest{})
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestSetChatAccess(t *testing.T) {
	t.Parallel()
	env := setupSharing(t)
	guestID, guest := env.account(t, "guest@example.com", false)
	otherAdminID, otherAdmin := env.account(t, "other@example.com", true)
	otherWorker := storetest.SeedWorker(t, env.store, otherAdminID).ID
	require.NoError(t, env.setAccess(t, guestID, env.workerID, env.chat, true))
	require.NoError(t, env.setAccess(t, guestID, env.workerID, env.chat, true), "a second tick is not an error")

	for name, attempt := range map[string]struct {
		userID, workerID, agentID string
		code                      connect.Code
	}{
		"another person's Worker": {guestID, otherWorker, env.chat, connect.CodeNotFound},
		"an unknown Worker":       {guestID, "missing", env.chat, connect.CodeNotFound},
		"an unknown chat":         {guestID, env.workerID, "missing", connect.CodeNotFound},
		"an administrator":        {otherAdminID, env.workerID, env.chat, connect.CodeFailedPrecondition},
		"an unknown person":       {"missing", env.workerID, env.chat, connect.CodeNotFound},
		"nobody":                  {"", env.workerID, env.chat, connect.CodeInvalidArgument},
	} {
		err := env.setAccess(t, attempt.userID, attempt.workerID, attempt.agentID, true)
		assert.Equal(t, attempt.code, connect.CodeOf(err), name)
	}
	assert.Equal(t, []string{env.chat}, env.storedShares(t, guestID))
	assert.Empty(t, env.storedShares(t, otherAdminID))

	// Another administrator neither sees nor withdraws this share.
	assert.Equal(t, []string{env.chat}, env.people(t, env.admin)[guestID].GetAgentIds())
	assert.Empty(t, env.people(t, otherAdmin)[guestID].GetAgentIds())
	for _, workerID := range []string{env.workerID, otherWorker} {
		_, _ = env.sharing.SetChatAccess(authedReq(t.Context(), &leapmuxv1.SetChatAccessRequest{
			UserId: guestID, WorkerId: workerID, AgentId: env.chat,
		}, otherAdmin))
	}
	assert.Equal(t, []string{env.chat}, env.storedShares(t, guestID))

	mine := func() []*leapmuxv1.SharedChat {
		resp, err := env.sharing.ListMySharedChats(authedReq(t.Context(), &leapmuxv1.ListMySharedChatsRequest{}, guest))
		require.NoError(t, err)
		return resp.GetChats()
	}
	require.Len(t, mine(), 1)
	assert.Equal(t, env.chat, mine()[0].GetAgentId())
	assert.Equal(t, env.workerID, mine()[0].GetWorkerId())
	assert.False(t, mine()[0].GetWorkerOnline())
	env.connectWorker(t, nil)
	assert.True(t, mine()[0].GetWorkerOnline())

	require.NoError(t, env.setAccess(t, guestID, env.workerID, env.chat, false))
	assert.Empty(t, mine())
	assert.Empty(t, env.storedShares(t, guestID))
}

// Whoever created an unverified account never proved the address, so the chat
// meant for the owner of the address must not go there.
func TestSetChatAccessRefusesAnUnverifiedAccount(t *testing.T) {
	t.Parallel()
	env := setupSharing(t)
	squatterID, squatter := env.account(t, "alice@example.com", false)
	require.NoError(t, env.store.Users().UpdateEmailVerified(t.Context(), store.UpdateUserEmailVerifiedParams{ID: squatterID}))
	require.Contains(t, env.people(t, env.admin), squatterID, "the page lists the account, so an administrator can pick it")

	err := env.setAccess(t, squatterID, env.workerID, env.chat, true)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	assert.ErrorContains(t, err, "never verified")
	assert.Empty(t, env.storedShares(t, squatterID))
	env.connectWorker(t, nil)
	_, err = env.open(t, squatter)
	assert.Error(t, err)
	assert.NoError(t, env.setAccess(t, squatterID, env.workerID, env.chat, false), "withdrawing stays possible")
}

func TestAddPerson(t *testing.T) {
	t.Parallel()
	env := setupSharing(t)
	add := func(email string) (*leapmuxv1.SharingPerson, error) {
		resp, err := env.sharing.AddPerson(authedReq(t.Context(), &leapmuxv1.AddPersonRequest{Email: email}, env.admin))
		return resp.GetPerson(), err
	}
	person, err := add(" New.Person@Example.com ")
	require.NoError(t, err)
	assert.Equal(t, "new.person@example.com", person.GetEmail())
	assert.False(t, person.GetIsAdmin())
	assert.False(t, person.GetHasSignedIn())
	user, err := env.store.Users().GetByID(t.Context(), person.GetUserId())
	require.NoError(t, err)
	assert.True(t, user.EmailVerified)
	assert.False(t, user.HasUsablePassword())

	provider := storetest.SeedOAuthProvider(t, env.store, "google")
	require.NoError(t, env.store.OAuthUserLinks().Create(t.Context(), store.CreateOAuthUserLinkParams{
		UserID: userid.MustNew(user.ID), ProviderID: provider.ID, ProviderSubject: "subject",
	}))
	require.NoError(t, env.setAccess(t, user.ID, env.workerID, env.chat, true))
	again, err := add("new.person@example.com")
	require.NoError(t, err)
	assert.Equal(t, user.ID, again.GetUserId())
	assert.True(t, again.GetHasSignedIn())
	assert.Equal(t, []string{env.chat}, again.GetAgentIds())

	_, err = add("you@example.com")
	assert.ErrorContains(t, err, "This person is already an administrator.")
	_, err = add("not an address")
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

	// Whoever registered the address first, with a password, gains nothing.
	hash, err := password.Hash("their-password")
	require.NoError(t, err)
	squatter, err := service.CreateUser(t.Context(), env.store, service.CreateUserParams{
		Username: "squatter", DisplayName: "Squatter", PasswordHash: hash, Email: "victim@example.com",
	})
	require.NoError(t, err)
	_, err = add("victim@example.com")
	assert.ErrorContains(t, err, "was never verified. Delete it first.")
	people := env.people(t, env.admin)
	assert.False(t, people[squatter.ID].GetEmailVerified())
	assert.True(t, people[user.ID].GetEmailVerified())
	after, err := env.store.Users().GetByID(t.Context(), squatter.ID)
	require.NoError(t, err)
	assert.False(t, after.EmailVerified)
	assert.False(t, after.IsAdmin)
}

func TestRemovePerson(t *testing.T) {
	t.Parallel()
	env := setupSharing(t)
	guestID, guest := env.account(t, "guest@example.com", false)
	provider := storetest.SeedOAuthProvider(t, env.store, "google")
	guestUID := userid.MustNew(guestID)
	require.NoError(t, env.store.OAuthUserLinks().Create(t.Context(), store.CreateOAuthUserLinkParams{
		UserID: guestUID, ProviderID: provider.ID, ProviderSubject: "subject",
	}))
	require.NoError(t, env.setAccess(t, guestID, env.workerID, env.chat, true))
	env.connectWorker(t, nil)
	channel, err := env.open(t, guest)
	require.NoError(t, err)

	remove := func(userID string) error {
		_, err := env.sharing.RemovePerson(authedReq(t.Context(), &leapmuxv1.RemovePersonRequest{UserId: userID}, env.admin))
		return err
	}
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(remove(env.adminID)), "an administrator stays")
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(remove("missing")))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(remove("")))
	assert.Contains(t, env.people(t, env.admin), env.adminID)

	require.NoError(t, remove(guestID))
	assert.Empty(t, env.storedShares(t, guestID))
	links, err := env.store.OAuthUserLinks().ListByUser(t.Context(), guestUID)
	require.NoError(t, err)
	assert.Empty(t, links)
	assert.False(t, env.channelMgr.Exists(channel.GetChannelId()))
	assert.NotContains(t, env.people(t, env.admin), guestID)
	_, err = env.sharing.ListMySharedChats(authedReq(t.Context(), &leapmuxv1.ListMySharedChatsRequest{}, guest))
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(env.setAccess(t, guestID, env.workerID, env.chat, true)))
	assert.Empty(t, env.storedShares(t, guestID))
}

func TestOpenChannelOnASharedWorker(t *testing.T) {
	t.Parallel()
	env := setupSharing(t)
	guestID, guest := env.account(t, "guest@example.com", false)
	sent := env.connectWorker(t, nil)
	refused := func() {
		t.Helper()
		_, err := env.open(t, guest)
		assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
		assert.ErrorContains(t, err, "worker not found")
		_, err = env.channels.GetWorkerHandshakeParams(authedReq(t.Context(),
			&leapmuxv1.GetWorkerHandshakeParamsRequest{WorkerId: env.workerID}, guest))
		assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
		assert.ErrorContains(t, err, "worker not found")
	}
	refused()

	require.NoError(t, env.setAccess(t, guestID, env.workerID, env.chat, true))
	_, err := env.channels.GetWorkerHandshakeParams(authedReq(t.Context(),
		&leapmuxv1.GetWorkerHandshakeParamsRequest{WorkerId: env.workerID}, guest))
	require.NoError(t, err)
	first, err := env.open(t, guest)
	require.NoError(t, err)
	open := (<-sent).GetChannelOpen()
	assert.Equal(t, guestID, open.GetUserId())
	assert.Equal(t, []string{env.chat}, open.GetSharedAgentIds())
	assert.ElementsMatch(t, []leapmuxv1.Scope{
		leapmuxv1.Scope_SCOPE_WORKER_READ, leapmuxv1.Scope_SCOPE_AGENT_READ, leapmuxv1.Scope_SCOPE_AGENT_WRITE,
	}, open.GetGrantedScopes())

	// Another share closes the channel, so that the next one carries both.
	require.NoError(t, env.setAccess(t, guestID, env.workerID, env.second, true))
	assert.False(t, env.channelMgr.Exists(first.GetChannelId()))
	assert.Equal(t, first.GetChannelId(), (<-sent).GetChannelClose().GetChannelId())
	_, err = env.open(t, guest)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{env.chat, env.second}, (<-sent).GetChannelOpen().GetSharedAgentIds())

	// The owner's channel carries no list and keeps every scope.
	_, err = env.open(t, env.admin)
	require.NoError(t, err)
	open = (<-sent).GetChannelOpen()
	assert.Empty(t, open.GetSharedAgentIds())
	assert.Equal(t, []leapmuxv1.Scope{leapmuxv1.Scope_SCOPE_ALL}, open.GetGrantedScopes())

	// A closed chat gives nothing, even before anybody unticks it.
	require.NoError(t, env.store.Layout().DeleteTabsByIDs(t.Context(), userid.MustNew(env.adminID), []string{env.chat, env.second}))
	refused()
	assert.Empty(t, env.storedShares(t, guestID))
}

func TestDelegationTokenCannotUseAShare(t *testing.T) {
	t.Parallel()
	env := setupSharing(t)
	env.connectWorker(t, nil)
	personID, session := env.account(t, "person@example.com", false)
	ownWorker := storetest.SeedWorker(t, env.store, personID).ID
	require.NoError(t, env.setAccess(t, personID, env.workerID, env.chat, true))
	bearer := env.delegation(t, personID, ownWorker)
	for _, guests := range []bool{true, false} {
		env.guests.Store(guests)
		_, err := env.channels.OpenChannel(bearerCtx(t, bearer), &leapmuxv1.OpenChannelRequest{WorkerId: env.workerID})
		assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
		_, err = env.open(t, session)
		assert.NoError(t, err, "the person's own session can use the share")
	}
}

// The Worker holds the open until the change committed, so the open read the
// old list.
func TestLosingAccessDuringAnOpenLeavesNoChannel(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*sharingEnv, string) error{
		"untick": func(env *sharingEnv, userID string) error {
			return env.setAccess(t, userID, env.workerID, env.chat, false)
		},
		"remove": func(env *sharingEnv, userID string) error {
			_, err := env.sharing.RemovePerson(authedReq(t.Context(), &leapmuxv1.RemovePersonRequest{UserId: userID}, env.admin))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			env := setupSharing(t)
			guestID, guest := env.account(t, "guest@example.com", false)
			require.NoError(t, env.setAccess(t, guestID, env.workerID, env.chat, true))
			opening, accept := make(chan struct{}), make(chan struct{})
			sent := env.connectWorker(t, func() {
				close(opening)
				<-accept
			})
			opened := make(chan struct{})
			go func() {
				defer close(opened)
				_, _ = env.open(t, guest)
			}()
			<-opening
			ended := make(chan error, 1)
			go func() { ended <- end(env, guestID) }()
			require.Eventually(t, func() bool { return len(env.storedShares(t, guestID)) == 0 }, 30*time.Second, 5*time.Millisecond)
			close(accept)
			<-opened
			require.NoError(t, <-ended)

			channelID := (<-sent).GetChannelOpen().GetChannelId()
			require.NotEmpty(t, channelID)
			assert.False(t, env.channelMgr.Exists(channelID))
			assert.Equal(t, channelID, (<-sent).GetChannelClose().GetChannelId(), "the Worker hears of it")
		})
	}
}

func TestSharedOnlyFollowsThePolicy(t *testing.T) {
	t.Parallel()
	env := setupSharing(t)
	_, guest := env.account(t, "guest@example.com", false)
	hash, err := password.Hash("password-one")
	require.NoError(t, err)
	_, err = service.CreateUser(t.Context(), env.store, service.CreateUserParams{
		Username: "with-password", DisplayName: "P", PasswordHash: hash, Email: "p@example.com", EmailVerified: true,
		FirstCredentialExempt: true,
	})
	require.NoError(t, err)
	sharedOnly := func(session string) bool {
		resp, err := env.auth.GetCurrentUser(authedReq(t.Context(), &leapmuxv1.GetCurrentUserRequest{}, session))
		require.NoError(t, err)
		return resp.GetSessionReport().GetUser().GetSharedOnly()
	}
	for _, guests := range []bool{true, false} {
		env.guests.Store(guests)
		assert.Equal(t, guests, sharedOnly(guest))
		assert.False(t, sharedOnly(env.admin))
		login, err := env.auth.Login(t.Context(), &leapmuxv1.LoginRequest{Username: "with-password", Password: "password-one"})
		require.NoError(t, err)
		assert.Equal(t, guests, login.GetSessionReport().GetUser().GetSharedOnly(), "a sign-in answers the same")
	}
}
