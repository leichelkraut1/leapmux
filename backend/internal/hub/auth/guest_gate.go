package auth

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/leapmux/leapmux/generated/proto/leapmux/v1/leapmuxv1connect"
)

// guestProcedures is everything a guest may call. A procedure that is not here
// is refused, so a new one starts closed.
var guestProcedures = map[string]bool{
	leapmuxv1connect.AuthServiceGetCurrentUserProcedure:              true,
	leapmuxv1connect.AuthServiceLogoutProcedure:                      true,
	leapmuxv1connect.ChannelServiceGetWorkerHandshakeParamsProcedure: true,
	leapmuxv1connect.ChannelServiceOpenChannelProcedure:              true,
	leapmuxv1connect.ChannelServiceCloseChannelProcedure:             true,
	leapmuxv1connect.SharingServiceListMySharedChatsProcedure:        true,
	leapmuxv1connect.UserServiceListUserSettingsProcedure:            true,
	leapmuxv1connect.UserServiceUpdateUserSettingProcedure:           true,
	leapmuxv1connect.SystemServiceGetTimeoutsProcedure:               true,
}

// isGuest is the one rule that makes an account a guest.
func (p Policy) isGuest(isAdmin bool) bool {
	return p.NonAdminsAreGuests && !isAdmin
}

func enforceGuest(procedure string, userInfo *UserInfo, p Policy) error {
	if !p.isGuest(userInfo.IsAdmin) || guestProcedures[procedure] {
		return nil
	}
	return connect.Errorf(connect.CodePermissionDenied, "this account can use only the chats shared with it")
}

type policyKey struct{}

// withPolicy lets a handler answer with the same policy that admitted the call.
func withPolicy(ctx context.Context, p Policy) context.Context {
	return context.WithValue(ctx, policyKey{}, p)
}

// IsGuestAccount reports whether the policy of this call makes an account with
// the given administrator flag a guest. A sign-in call has no authenticated
// user yet, so the flag is a parameter.
func IsGuestAccount(ctx context.Context, isAdmin bool) bool {
	p, _ := ctx.Value(policyKey{}).(Policy)
	return p.isGuest(isAdmin)
}
