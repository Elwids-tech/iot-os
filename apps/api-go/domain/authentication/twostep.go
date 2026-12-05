package authentication

import (
	"context"
	"net"
	"net/url"
	"strings"

	"go.laravel.com/db"

	"app/domain/authorization"
	"app/domain/organizations"
	"app/support/settings"
)

// secondStep is what a person's two-step sign-in comes to (spec 034).
type secondStep struct {
	// enabled: authenticator codes are set up and confirmed.
	enabled bool
	// satisfied: some second step is set up, codes or a passkey that can be used here.
	satisfied bool
	// required: the platform or one of the person's organizations demands a second step.
	required bool
}

// pending reports whether the password alone does not sign the person in.
func (s secondStep) pending() bool {
	return s.enabled || (s.satisfied && s.required)
}

// setupRequired reports whether the person must set a second step up before anything
// else.
func (s secondStep) setupRequired() bool {
	return !s.satisfied && s.required
}

func secondStepOf(ctx context.Context, user *User, platform map[string]bool) (secondStep, error) {
	step := secondStep{enabled: user.TwoFactorSecret != nil && user.TwoFactorConfirmedAt != nil}
	step.satisfied = step.enabled
	if !step.satisfied && passkeysAvailable(settings.From(ctx)) {
		passkeys, err := db.Select[int](ctx, `select 1 from public.passkeys where user_id = ? limit 1`, user.ID)
		if err != nil {
			return step, err
		}
		step.satisfied = len(passkeys) > 0
	}

	step.required = user.IsSuperAdmin || platform[authorization.PlatformAccess]
	if !step.required {
		var err error
		if step.required, err = organizations.RequiresTwoStep(ctx, user.ID); err != nil {
			return step, err
		}
	}

	return step, nil
}

// passkeysAvailable reports whether browsers offer passkeys on this deployment: every
// page that could ask for one is served over HTTPS, or from localhost.
func passkeysAvailable(deployment *settings.Settings) bool {
	party := deployment.PasskeyRelyingParty
	if len(deployment.PasskeyOrigins) == 0 || party == "" || net.ParseIP(strings.Trim(party, "[]")) != nil {
		return false
	}
	for _, origin := range deployment.PasskeyOrigins {
		parsed, err := url.Parse(origin)
		if err != nil {
			return false
		}
		host := strings.ToLower(parsed.Hostname())
		local := host == "localhost" || strings.HasSuffix(host, ".localhost")
		if scheme := strings.ToLower(parsed.Scheme); scheme != "https" && !(scheme == "http" && local) {
			return false
		}
	}

	return true
}
