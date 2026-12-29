package service

import (
	"context"
	"regexp"
	"strings"

	"github.com/leapmux/leapmux/internal/hub/password"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/internal/hub/usernames"
	"github.com/leapmux/leapmux/internal/util/id"
)

const (
	// maxUsernameLength is the limit of validate.SanitizeSlug.
	maxUsernameLength    = 32
	usernameSuffixLength = 6
)

var nonSlugRun = regexp.MustCompile(`[^a-z0-9]+`)

// CreateInvitedAccount creates an account that signs in through an identity
// provider: a verified email and no password. The caller validates email.
func CreateInvitedAccount(ctx context.Context, st store.Store, email string, isAdmin bool) (*store.User, error) {
	username, err := usernameForEmail(ctx, st, email)
	if err != nil {
		return nil, err
	}
	return CreateUser(ctx, st, CreateUserParams{
		Username:      username,
		PasswordHash:  password.PlaceholderHash,
		DisplayName:   username,
		Email:         email,
		EmailVerified: true,
		IsAdmin:       isAdmin,
	})
}

// usernameForEmail returns a free username from the part of email before "@".
// A random suffix replaces the end of a name that is reserved or taken.
func usernameForEmail(ctx context.Context, st store.Store, email string) (string, error) {
	local, _, _ := strings.Cut(strings.ToLower(email), "@")
	base := truncateSlug(nonSlugRun.ReplaceAllString(local, "-"), maxUsernameLength)
	candidate := base
	if base == "" {
		base = "user"
		candidate = withRandomSuffix(base)
	}
	for {
		if !usernames.IsReservedForSignup(candidate, false) {
			taken, err := st.Users().ExistsByUsername(ctx, candidate)
			if err != nil {
				return "", err
			}
			if !taken {
				return candidate, nil
			}
		}
		candidate = withRandomSuffix(base)
	}
}

func withRandomSuffix(base string) string {
	return truncateSlug(base, maxUsernameLength-usernameSuffixLength-1) + "-" + id.Short()[:usernameSuffixLength]
}

// truncateSlug cuts slug to limit bytes and leaves no hyphen at either end.
func truncateSlug(slug string, limit int) string {
	slug = strings.Trim(slug, "-")
	return strings.TrimRight(slug[:min(len(slug), limit)], "-")
}
