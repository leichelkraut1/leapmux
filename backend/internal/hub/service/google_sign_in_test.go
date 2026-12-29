package service_test

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	huboauth "github.com/leapmux/leapmux/internal/hub/oauth"
	"github.com/leapmux/leapmux/internal/hub/password"
	"github.com/leapmux/leapmux/internal/hub/service"
	"github.com/leapmux/leapmux/internal/hub/settings"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/hub/store/storetest"
	hubtestutil "github.com/leapmux/leapmux/internal/hub/testutil"
	"github.com/leapmux/leapmux/internal/util/id"
	"github.com/leapmux/leapmux/internal/util/userid"
)

// stubGoogle is a local issuer behind the provider id "google". A test changes
// the fields between two sign-ins, never during one.
type stubGoogle struct {
	clientID, email, subject string
	emailVerified            bool
}

func newStubGoogle(t *testing.T, st store.Store) *stubGoogle {
	t.Helper()
	stub := &stubGoogle{clientID: "client-one", email: "guest@example.com", subject: "guest-subject", emailVerified: true}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	reply := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		assert.NoError(t, json.NewEncoder(w).Encode(body))
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{
			"issuer":                                server.URL,
			"authorization_endpoint":                server.URL + "/authorize",
			"token_endpoint":                        server.URL + "/token",
			"jwks_uri":                              server.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "key", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "key"))
		if !assert.NoError(t, err) {
			return
		}
		token, err := jwt.Signed(signer).Claims(map[string]any{
			"iss": server.URL, "aud": stub.clientID, "sub": stub.subject,
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
			"email": stub.email, "email_verified": stub.emailVerified,
		}).Serialize()
		assert.NoError(t, err)
		reply(w, map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": token})
	})
	require.NoError(t, st.OAuthProviders().Create(t.Context(), store.CreateOAuthProviderParams{
		ID: huboauth.GoogleProviderID, Name: "Google", IssuerURL: server.URL,
		ProviderType: huboauth.ProviderTypeOIDC, ResponseMode: huboauth.ResponseModeQuery,
		ClientID: stub.clientID, ClientSecret: []byte("secret"),
		Scopes: "openid profile email", TrustEmail: true, Enabled: true,
	}))
	return stub
}

func setupGoogleSignIn(t *testing.T) (*oauthTestEnv, *stubGoogle) {
	t.Helper()
	env := setupOAuthTestEnvWithAuthService(t)
	require.NoError(t, settings.KeyInvitedPeopleOnly.Set(t.Context(), env.set, true))
	return env, newStubGoogle(t, env.store)
}

func (e *oauthTestEnv) signInWithGoogle(t *testing.T) *http.Response {
	t.Helper()
	return performLoginCallback(t, e.server, e.states, huboauth.GoogleProviderID, "/after-login")
}

func (e *oauthTestEnv) assertGoogleDenied(t *testing.T) {
	t.Helper()
	response := e.signInWithGoogle(t)
	require.Equal(t, http.StatusFound, response.StatusCode)
	assert.Equal(t, "/login?denied=1&redirect=%2Fafter-login", response.Header.Get("Location"))
	assertNoCallbackSession(t, response)
}

func (e *oauthTestEnv) assertGoogleSignsIn(t *testing.T, userID string) {
	t.Helper()
	response := e.signInWithGoogle(t)
	require.Equal(t, http.StatusFound, response.StatusCode, readBody(t, response))
	assert.Equal(t, "/after-login", response.Header.Get("Location"))
	assert.Equal(t, userID, callbackSessionRow(t, e.store, response).UserID)
}

func TestGoogleSignInDeniesAnUnknownEmail(t *testing.T) {
	t.Parallel()
	env, stub := setupGoogleSignIn(t)
	// setupOAuthTestEnvWithAuthService opens sign-up; the invited-only rule wins.
	require.NoError(t, settings.KeySignupEnabled.Set(t.Context(), env.set, true))
	env.assertGoogleDenied(t)
	_, err := env.store.Users().GetByEmail(t.Context(), stub.email)
	require.ErrorIs(t, err, store.ErrNotFound)
}

func TestGoogleSignInRefusesAnUnverifiedGoogleEmail(t *testing.T) {
	t.Parallel()
	env, stub := setupGoogleSignIn(t)
	stub.emailVerified = false
	user, err := service.CreateInvitedAccount(t.Context(), env.store, stub.email, false)
	require.NoError(t, err)
	response := env.signInWithGoogle(t)
	assert.Equal(t, http.StatusFound, response.StatusCode)
	assert.Equal(t, "/login?denied=email&redirect=%2Fafter-login", response.Header.Get("Location"))
	assertNoCallbackSession(t, response)
	assert.Zero(t, countSessions(t, env.store, user.ID))
}

// An account that somebody registered in advance with a password gains nothing
// from the owner of the address.
func TestGoogleSignInRefusesAnAccountThatNeverVerifiedItsEmail(t *testing.T) {
	t.Parallel()
	env, stub := setupGoogleSignIn(t)
	hash, err := password.Hash("their-password")
	require.NoError(t, err)
	user, err := service.CreateUser(t.Context(), env.store, service.CreateUserParams{
		Username: "squatter", DisplayName: "Squatter", PasswordHash: hash, Email: stub.email,
	})
	require.NoError(t, err)
	env.assertGoogleDenied(t)
	assert.Zero(t, countSessions(t, env.store, user.ID))
}

func TestGoogleSignInAfterTheClientChanges(t *testing.T) {
	t.Parallel()
	env, stub := setupGoogleSignIn(t)
	user, err := service.CreateInvitedAccount(t.Context(), env.store, stub.email, false)
	require.NoError(t, err)
	env.assertGoogleSignsIn(t, user.ID)

	stub.clientID = "client-two"
	require.NoError(t, env.store.OAuthProviders().UpdateClient(t.Context(), store.UpdateOAuthProviderClientParams{
		ID: huboauth.GoogleProviderID, ClientID: stub.clientID, ClientSecret: []byte("secret-two"),
	}))
	env.assertGoogleSignsIn(t, user.ID)

	// Another Google account can hold the same address later.
	stub.subject = "another-subject"
	response := env.signInWithGoogle(t)
	assert.Equal(t, http.StatusFound, response.StatusCode)
	assert.Equal(t, "/login?denied=linked&redirect=%2Fafter-login", response.Header.Get("Location"))
	assertNoCallbackSession(t, response)
	_, err = env.store.OAuthUserLinks().Get(t.Context(), store.GetOAuthUserLinkParams{
		ProviderID: huboauth.GoogleProviderID, ProviderSubject: stub.subject,
	})
	require.ErrorIs(t, err, store.ErrNotFound)
}

func TestGoogleSignInAfterRemovalAndASecondInvitation(t *testing.T) {
	t.Parallel()
	st := hubtestutil.OpenTestStore(t)
	admin := setupAdminUserTestUnelevatedWithStore(t, st)
	admin.elevateAdminSession(t)
	env := setupOAuthSignupEnv(t, st)
	require.NoError(t, settings.KeyInvitedPeopleOnly.Set(t.Context(), env.set, true))
	stub := newStubGoogle(t, st)
	first, err := service.CreateInvitedAccount(t.Context(), env.store, stub.email, false)
	require.NoError(t, err)
	env.assertGoogleSignsIn(t, first.ID)
	firstUID := userid.MustNew(first.ID)
	worker := storetest.SeedWorker(t, env.store, admin.adminID)
	require.NoError(t, env.store.ChatShares().Create(t.Context(), store.CreateChatShareParams{
		UserID: firstUID, WorkerID: worker.ID, AgentID: id.Generate(),
	}))

	_, err = admin.client.DeleteUser(authedReq(t.Context(), &leapmuxv1.DeleteUserRequest{
		User: service.SelectUserByID(first.ID),
	}, admin.token))
	require.NoError(t, err)
	links, err := env.store.OAuthUserLinks().ListByUser(t.Context(), firstUID)
	require.NoError(t, err)
	assert.Empty(t, links)
	shares, err := env.store.ChatShares().ListByUser(t.Context(), firstUID)
	require.NoError(t, err)
	assert.Empty(t, shares)
	assert.Zero(t, countSessions(t, env.store, first.ID))
	env.assertGoogleDenied(t)

	second, err := service.CreateInvitedAccount(t.Context(), env.store, stub.email, false)
	require.NoError(t, err)
	require.NotEqual(t, first.ID, second.ID)
	env.assertGoogleSignsIn(t, second.ID)
}

func TestGoogleSignInShowsTheAccountChooser(t *testing.T) {
	t.Parallel()
	env, _ := setupGoogleSignIn(t)
	_, _, authURL := beginLogin(t, env.server, huboauth.GoogleProviderID, "/after-login")
	assert.Equal(t, "select_account", authURL.Query().Get("prompt"))
	_, _, authURL = beginLogin(t, env.server, huboauth.GoogleProviderID, "/oauth/authorize?client_id=x")
	assert.Equal(t, "login", authURL.Query().Get("prompt"), "an app authorization still needs a fresh sign-in")

	other := createTestOIDCProviderWithStub(t, env.store, env.ks)
	_, _, authURL = beginLogin(t, env.server, other, "/after-login")
	assert.False(t, authURL.Query().Has("prompt"))
}
