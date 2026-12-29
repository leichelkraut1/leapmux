package settings

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInvitedPeopleOnlyClosesSignup(t *testing.T) {
	t.Parallel()
	m := NewManager(newSettingsTestStore(t), CoreDescriptors())
	require.NoError(t, m.Load(t.Context()))
	require.NoError(t, KeyInvitedPeopleOnly.Set(t.Context(), m, true))
	assert.False(t, SignupEnabledEffective(m.Snapshot(t.Context()), true), "the open sign-up of dev mode")

	require.NoError(t, KeySignupEnabled.Set(t.Context(), m, true))
	assert.False(t, SignupEnabledEffective(m.Snapshot(t.Context()), false), "a stored signup_enabled")

	require.NoError(t, KeyInvitedPeopleOnly.Set(t.Context(), m, false))
	assert.True(t, SignupEnabledEffective(m.Snapshot(t.Context()), false))
}
