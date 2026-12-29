package auth

import (
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	leapmuxv1 "github.com/leapmux/leapmux/generated/proto/leapmux/v1"
	"github.com/leapmux/leapmux/internal/authscope"
	"github.com/leapmux/leapmux/internal/rpcaccess"
	"github.com/leapmux/leapmux/internal/util/userid"
)

// A literal list, so that widening guestProcedures needs a second decision.
var expectedGuestProcedures = map[string]bool{
	"/leapmux.v1.AuthService/GetCurrentUser":              true,
	"/leapmux.v1.AuthService/Logout":                      true,
	"/leapmux.v1.ChannelService/GetWorkerHandshakeParams": true,
	"/leapmux.v1.ChannelService/OpenChannel":              true,
	"/leapmux.v1.ChannelService/CloseChannel":             true,
	"/leapmux.v1.SharingService/ListMySharedChats":        true,
	"/leapmux.v1.UserService/ListUserSettings":            true,
	"/leapmux.v1.UserService/UpdateUserSetting":           true,
	"/leapmux.v1.SystemService/GetTimeouts":               true,
}

func TestGuestPassesOnlyTheListedProcedures(t *testing.T) {
	t.Parallel()
	account := func(isAdmin bool) *UserInfo {
		return &UserInfo{
			ID: userid.MustNew("someone"), IsAdmin: isAdmin, EmailVerified: true,
			Credential: SessionCredential("session"), Scopes: authscope.UnscopedGrant(),
		}
	}
	interceptor := &authInterceptor{}
	passed := make(map[string]bool)
	for _, method := range rpcaccess.All() {
		if method.Host != leapmuxv1.ServiceHost_SERVICE_HOST_HUB || publicProcedures[method.Procedure] {
			continue
		}
		guestErr := interceptor.authorize(method.Procedure, account(false), Policy{NonAdminsAreGuests: true})
		if guestErr == nil {
			passed[method.Procedure] = true
		} else {
			assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(guestErr), method.Procedure)
		}
		// With the setting off, only the older gates decide.
		assert.Equal(t, adminOnlyProcedures(t)[method.Procedure],
			interceptor.authorize(method.Procedure, account(false), Policy{}) != nil, method.Procedure)
		// The setting never limits an administrator.
		assert.Equal(t, interceptor.authorize(method.Procedure, account(true), Policy{}),
			interceptor.authorize(method.Procedure, account(true), Policy{NonAdminsAreGuests: true}), method.Procedure)
	}
	require.Len(t, expectedGuestProcedures, 9)
	assert.Equal(t, expectedGuestProcedures, passed)
}
