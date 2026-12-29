package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/leapmux/leapmux/internal/hub/store/storetest"
	hubtestutil "github.com/leapmux/leapmux/internal/hub/testutil"
	"github.com/leapmux/leapmux/util/validate"
)

func TestUsernameForEmail(t *testing.T) {
	t.Parallel()
	st := hubtestutil.OpenTestStore(t)
	storetest.SeedUser(t, st, "taken")
	longest := strings.Repeat("a", 32)
	for name, tc := range map[string]struct{ email, want string }{
		"plain":                     {"alice@example.com", "^alice$"},
		"upper case":                {"Alice@Example.com", "^alice$"},
		"dots and plus signs":       {"alice.b+work@example.com", "^alice-b-work$"},
		"runs and ends":             {"_a._-b_@example.com", "^a-b$"},
		"longest":                   {longest + "@example.com", "^" + longest + "$"},
		"too long":                  {longest + "b@example.com", "^" + longest + "$"},
		"cut at a hyphen":           {longest[:31] + ".b@example.com", "^" + longest[:31] + "$"},
		"reserved":                  {"admin@example.com", "^admin-[a-z0-9]{6}$"},
		"reserved by solo":          {"solo@example.com", "^solo-[a-z0-9]{6}$"},
		"taken":                     {"taken@example.com", "^taken-[a-z0-9]{6}$"},
		"nothing left":              {"__@example.com", "^user-[a-z0-9]{6}$"},
		"no letter of the alphabet": {"é@example.com", "^user-[a-z0-9]{6}$"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := usernameForEmail(t.Context(), st, tc.email)
			require.NoError(t, err)
			assert.Regexp(t, tc.want, got)
			_, err = validate.SanitizeSlug("username", got)
			assert.NoError(t, err)
		})
	}

	storetest.SeedUser(t, st, longest)
	got, err := usernameForEmail(t.Context(), st, longest+"@example.com")
	require.NoError(t, err)
	assert.Regexp(t, "^a{25}-[a-z0-9]{6}$", got)
}
