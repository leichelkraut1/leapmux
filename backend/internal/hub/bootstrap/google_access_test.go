package bootstrap_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/leapmux/leapmux/internal/hub/auth"
	"github.com/leapmux/leapmux/internal/hub/bootstrap"
	"github.com/leapmux/leapmux/internal/hub/config"
	"github.com/leapmux/leapmux/internal/hub/oauth"
	"github.com/leapmux/leapmux/internal/hub/password"
	"github.com/leapmux/leapmux/internal/hub/service"
	"github.com/leapmux/leapmux/internal/hub/servicetest"
	"github.com/leapmux/leapmux/internal/hub/settings"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/util/userid"
)

func googleConfig() *config.Config {
	return &config.Config{
		AdminEmail:         " You@Example.com , second@example.com,",
		GoogleClientID:     "client-one",
		GoogleClientSecret: "secret-one",
		PublicURL:          "https://hub.example.com",
	}
}

func TestApplyGoogleAccessOnAFreshHub(t *testing.T) {
	t.Parallel()
	st := setupStore(t)
	set := servicetest.NewSettingsManager(t, st)

	// Every start repeats the step.
	for range 2 {
		require.NoError(t, bootstrap.ApplyGoogleAccess(t.Context(), st, set, googleConfig()))
	}

	snap := set.Snapshot(t.Context())
	assert.Equal(t, "https://hub.example.com", settings.KeyPublicURL.Of(snap))
	assert.True(t, settings.KeyInvitedPeopleOnly.Of(snap))

	page, err := st.Users().ListAll(t.Context(), store.ListAllUsersParams{Limit: 10})
	require.NoError(t, err)
	require.Len(t, page.Rows, 2)
	for _, email := range []string{"you@example.com", "second@example.com"} {
		user, err := st.Users().GetByEmail(t.Context(), email)
		require.NoError(t, err)
		assert.True(t, user.IsAdmin)
		assert.True(t, user.EmailVerified)
		assert.Equal(t, password.PlaceholderHash, user.PasswordHash)
	}

	provider, err := st.OAuthProviders().GetByID(t.Context(), oauth.GoogleProviderID)
	require.NoError(t, err)
	assert.True(t, provider.Enabled)
	assert.True(t, provider.TrustEmail)
	assert.Equal(t, "https://accounts.google.com", provider.IssuerURL)
	assert.Equal(t, "client-one", provider.ClientID)
	assert.Equal(t, []byte("secret-one"), provider.ClientSecret)
}

func TestApplyGoogleAccessExistingAccounts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                      string
		verified, admin           bool
		wantVerified, wantIsAdmin bool
	}{
		{"unverified administrator", false, true, true, true},
		{"verified person", true, false, true, true},
		// Somebody could have registered the address of the owner in advance.
		{"unverified person", false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := setupStore(t)
			hash, err := password.Hash("their-password")
			require.NoError(t, err)
			before, err := service.CreateUser(t.Context(), st, service.CreateUserParams{
				Username: "existing", DisplayName: "Existing", PasswordHash: hash,
				Email: "you@example.com", EmailVerified: tc.verified, IsAdmin: tc.admin,
			})
			require.NoError(t, err)

			cfg := googleConfig()
			cfg.AdminEmail = "you@example.com"
			require.NoError(t, bootstrap.ApplyGoogleAccess(t.Context(), st, servicetest.NewSettingsManager(t, st), cfg))

			after, err := st.Users().GetByEmail(t.Context(), "you@example.com")
			require.NoError(t, err)
			assert.Equal(t, before.ID, after.ID)
			assert.Equal(t, tc.wantVerified, after.EmailVerified)
			assert.Equal(t, tc.wantIsAdmin, after.IsAdmin)
			assert.Equal(t, before.PasswordHash, after.PasswordHash)
		})
	}
}

// Losing the .env file must not turn guests into ordinary users.
func TestApplyGoogleAccessWithoutConfigurationKeepsGuests(t *testing.T) {
	t.Parallel()
	st := setupStore(t)
	require.NoError(t, bootstrap.ApplyGoogleAccess(t.Context(), st, servicetest.NewSettingsManager(t, st), googleConfig()))

	restarted := servicetest.NewSettingsManager(t, st)
	require.NoError(t, bootstrap.ApplyGoogleAccess(t.Context(), st, restarted, &config.Config{}))
	snap := restarted.Snapshot(t.Context())
	assert.True(t, auth.PolicyFromSettings(t.Context(), snap).NonAdminsAreGuests)
	assert.Equal(t, "https://hub.example.com", settings.KeyPublicURL.Of(snap))
	_, err := st.OAuthProviders().GetByID(t.Context(), oauth.GoogleProviderID)
	require.NoError(t, err)
}

func TestApplyGoogleAccessWithoutConfigurationChangesNothing(t *testing.T) {
	t.Parallel()
	st := setupStore(t)
	set := servicetest.NewSettingsManager(t, st)
	require.NoError(t, bootstrap.ApplyGoogleAccess(t.Context(), st, set, &config.Config{GoogleClientID: "id-without-secret"}))
	assert.False(t, auth.PolicyFromSettings(t.Context(), set.Snapshot(t.Context())).NonAdminsAreGuests)
	hasUsers, err := st.Users().HasAny(t.Context())
	require.NoError(t, err)
	assert.False(t, hasUsers)
	_, err = st.OAuthProviders().GetByID(t.Context(), oauth.GoogleProviderID)
	require.ErrorIs(t, err, store.ErrNotFound)
}

func TestApplyGoogleAccessSkipsSolo(t *testing.T) {
	t.Parallel()
	st := setupStore(t)
	cfg := googleConfig()
	cfg.SoloMode = true
	require.NoError(t, bootstrap.ApplyGoogleAccess(t.Context(), st, servicetest.NewSettingsManager(t, st), cfg))
	hasUsers, err := st.Users().HasAny(t.Context())
	require.NoError(t, err)
	assert.False(t, hasUsers)
}

// A wrong value must stop the start: an ignored administrator would leave
// /setup open to whoever arrives first.
func TestApplyGoogleAccessRefusesMalformedValues(t *testing.T) {
	t.Parallel()
	for key, change := range map[string]func(*config.Config){
		"public_url":  func(cfg *config.Config) { cfg.PublicURL = "https://hub.example.com/" },
		"admin_email": func(cfg *config.Config) { cfg.AdminEmail = "you.example.com" },
	} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			st := setupStore(t)
			cfg := googleConfig()
			change(cfg)
			require.ErrorContains(t, bootstrap.ApplyGoogleAccess(t.Context(), st, servicetest.NewSettingsManager(t, st), cfg), key)
		})
	}
}

func TestApplyGoogleAccessChangesTheClientAndKeepsLinks(t *testing.T) {
	t.Parallel()
	st := setupStore(t)
	set := servicetest.NewSettingsManager(t, st)
	cfg := googleConfig()
	require.NoError(t, bootstrap.ApplyGoogleAccess(t.Context(), st, set, cfg))
	user, err := st.Users().GetByEmail(t.Context(), "you@example.com")
	require.NoError(t, err)
	require.NoError(t, st.OAuthUserLinks().Create(t.Context(), store.CreateOAuthUserLinkParams{
		UserID: userid.MustNew(user.ID), ProviderID: oauth.GoogleProviderID, ProviderSubject: "subject",
	}))

	cfg.GoogleClientID, cfg.GoogleClientSecret = "client-two", "secret-two"
	require.NoError(t, bootstrap.ApplyGoogleAccess(t.Context(), st, set, cfg))

	provider, err := st.OAuthProviders().GetByID(t.Context(), oauth.GoogleProviderID)
	require.NoError(t, err)
	assert.Equal(t, "client-two", provider.ClientID)
	assert.Equal(t, []byte("secret-two"), provider.ClientSecret)
	link, err := st.OAuthUserLinks().Get(t.Context(), store.GetOAuthUserLinkParams{
		ProviderID: oauth.GoogleProviderID, ProviderSubject: "subject",
	})
	require.NoError(t, err)
	assert.Equal(t, user.ID, link.UserID)
}

func TestApplyGoogleAccessKeepsTheProviderIDOfAnEarlierInstallation(t *testing.T) {
	t.Parallel()
	st := setupStore(t)
	set := servicetest.NewSettingsManager(t, st)
	cfg := googleConfig()
	cfg.GoogleProviderID = "earlier-id"

	for range 2 {
		require.NoError(t, bootstrap.ApplyGoogleAccess(t.Context(), st, set, cfg))
	}

	provider, err := st.OAuthProviders().GetByID(t.Context(), "earlier-id")
	require.NoError(t, err)
	assert.Equal(t, "client-one", provider.ClientID)
	_, err = st.OAuthProviders().GetByID(t.Context(), oauth.GoogleProviderID)
	assert.ErrorIs(t, err, store.ErrNotFound)
}
