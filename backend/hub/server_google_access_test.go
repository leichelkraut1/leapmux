package hub

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/leapmux/leapmux/internal/hub/config"
	"github.com/leapmux/leapmux/internal/hub/settings"
	"github.com/leapmux/leapmux/locallisten/locallistentest"
)

func TestNewServerAppliesGoogleAccess(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	assertInvitedOnly := func(srv *Server) {
		t.Helper()
		admin, err := srv.store.Users().GetByEmail(t.Context(), "you@example.com")
		require.NoError(t, err)
		assert.True(t, admin.IsAdmin)
		stored, err := srv.store.Settings().Get(t.Context(), settings.KeyInvitedPeopleOnly.Name())
		require.NoError(t, err)
		require.NotNil(t, stored.Value)
		assert.Equal(t, "true", *stored.Value)
	}

	srv, stop := startTestServerIn(t, &config.Config{AdminEmail: "you@example.com"}, dataDir,
		locallistentest.UniqueListenURL(t, "google-access"))
	assertInvitedOnly(srv)
	stop()

	// A restart that lost its .env file keeps the rule.
	srv, _ = startTestServerIn(t, &config.Config{}, dataDir, locallistentest.UniqueListenURL(t, "google-access-again"))
	assertInvitedOnly(srv)
}
