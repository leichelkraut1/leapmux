package bootstrap

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/leapmux/leapmux/generated/contracts"
	"github.com/leapmux/leapmux/internal/hub/config"
	"github.com/leapmux/leapmux/internal/hub/oauth"
	"github.com/leapmux/leapmux/internal/hub/service"
	"github.com/leapmux/leapmux/internal/hub/settings"
	"github.com/leapmux/leapmux/internal/hub/store"
	"github.com/leapmux/leapmux/util/validate"
)

// ApplyGoogleAccess writes the public URL, the Google client and the
// administrators of cfg into the store. It is safe to repeat on every start,
// and a value that is absent from cfg leaves the stored one unchanged.
func ApplyGoogleAccess(ctx context.Context, st store.Store, set *settings.Manager, cfg *config.Config) error {
	if cfg.SoloMode {
		return nil
	}
	providerID := cmp.Or(cfg.GoogleProviderID, oauth.GoogleProviderID)
	if cfg.PublicURL != "" {
		if err := settings.KeyPublicURL.Set(ctx, set, cfg.PublicURL); err != nil {
			return fmt.Errorf("public_url: %w", err)
		}
	}
	if cfg.GoogleClientID != "" && cfg.GoogleClientSecret != "" {
		if err := upsertGoogleProvider(ctx, st, providerID, cfg.GoogleClientID, []byte(cfg.GoogleClientSecret)); err != nil {
			return fmt.Errorf("google provider: %w", err)
		}
	}
	if adminEmails := splitEmails(cfg.AdminEmail); len(adminEmails) > 0 {
		if err := settings.KeyInvitedPeopleOnly.Set(ctx, set, true); err != nil {
			return fmt.Errorf("invited_people_only: %w", err)
		}
		for _, email := range adminEmails {
			if err := ensureAdmin(ctx, st, email); err != nil {
				return fmt.Errorf("admin_email %q: %w", email, err)
			}
		}
		if err := warnWithoutGoogle(ctx, st, providerID); err != nil {
			return err
		}
	}
	return logAdministrators(ctx, st)
}

// upsertGoogleProvider updates an existing row in place, because deleting it
// would cascade away the sign-in link of every person.
func upsertGoogleProvider(ctx context.Context, st store.Store, id, clientID string, clientSecret []byte) error {
	err := st.OAuthProviders().UpdateClient(ctx, store.UpdateOAuthProviderClientParams{
		ID: id, ClientID: clientID, ClientSecret: clientSecret,
	})
	if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	preset := oauth.Presets["google"]
	return st.OAuthProviders().Create(ctx, store.CreateOAuthProviderParams{
		ID:           id,
		ProviderType: preset.ProviderType,
		Name:         preset.Name,
		IssuerURL:    preset.IssuerURL,
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Scopes:       preset.Scopes,
		TrustEmail:   *preset.TrustEmail,
		ResponseMode: preset.ResponseMode,
		Enabled:      true,
	})
}

func splitEmails(list string) []string {
	var emails []string
	for email := range strings.SplitSeq(list, ",") {
		if email = strings.ToLower(strings.TrimSpace(email)); email != "" {
			emails = append(emails, email)
		}
	}
	return emails
}

func ensureAdmin(ctx context.Context, st store.Store, email string) error {
	if err := validate.ValidateEmail(email); err != nil {
		return err
	}
	user, err := st.Users().GetByEmail(ctx, email)
	switch {
	case errors.Is(err, store.ErrNotFound):
		_, err = service.CreateInvitedAccount(ctx, st, email, true)
		return err
	case err != nil:
		return err
	case user.IsAdmin && !user.EmailVerified:
		return st.Users().UpdateEmailVerified(ctx, store.UpdateUserEmailVerifiedParams{ID: user.ID, EmailVerified: true})
	case user.IsAdmin:
		return nil
	case user.EmailVerified:
		return st.Users().UpdateAdmin(ctx, store.UpdateUserAdminParams{ID: user.ID, IsAdmin: true})
	default:
		// Whoever created this account never proved the address, so making it
		// an administrator could give the Hub to a stranger.
		slog.Error("administrator email belongs to an account that never verified it; delete that account and restart the Hub",
			"email", email, "username", user.Username)
		return nil
	}
}

func warnWithoutGoogle(ctx context.Context, st store.Store, providerID string) error {
	provider, err := st.OAuthProviders().GetByID(ctx, providerID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("google provider: %w", err)
	}
	if provider == nil || !provider.Enabled {
		slog.Warn("an administrator email is set, but Google sign-in is off; `leapmux recover reset-password` gives the administrator a password")
	}
	return nil
}

// logAdministrators shows who still has access, because deleting an address
// from the settings does not remove that administrator.
func logAdministrators(ctx context.Context, st store.Store) error {
	var admins []string
	cursor := ""
	for {
		page, err := st.Users().ListAll(ctx, store.ListAllUsersParams{
			Cursor: cursor, Limit: contracts.MaxPageLimit,
		})
		if err != nil {
			return fmt.Errorf("list administrators: %w", err)
		}
		for _, user := range page.Rows {
			if user.IsAdmin {
				admins = append(admins, user.Username)
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	slog.Info("hub administrators", "usernames", admins)
	return nil
}
