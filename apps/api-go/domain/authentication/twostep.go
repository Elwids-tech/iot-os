package authentication

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authorization"
	"app/domain/organizations"
	"app/support/api"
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
	var err error
	if step.satisfied, err = TwoStepSatisfied(ctx, user); err != nil {
		return step, err
	}

	step.required = user.IsSuperAdmin || platform[authorization.PlatformAccess]
	if !step.required {
		if step.required, err = organizations.RequiresTwoStep(ctx, user.ID); err != nil {
			return step, err
		}
	}

	return step, nil
}

// TwoStepSatisfied is User::twoStepSatisfied: authenticator codes are set up and
// confirmed, or the person has a passkey and browsers offer passkeys here.
func TwoStepSatisfied(ctx context.Context, user *User) (bool, error) {
	if user.TwoFactorSecret != nil && user.TwoFactorConfirmedAt != nil {
		return true, nil
	}
	if !passkeysAvailable(settings.From(ctx)) {
		return false, nil
	}
	passkeys, err := db.Select[int](ctx, `select 1 from public.passkeys where user_id = ? limit 1`, user.ID)

	return len(passkeys) > 0, err
}

// PasskeysOffered reports whether browsers offer passkeys on this deployment, for
// other domains that ask whether a person's passkeys count.
func PasskeysOffered(deployment *settings.Settings) bool { return passkeysAvailable(deployment) }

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

// SetUp refuses a signed-in person who owes a second step and has none (spec 034,
// the PHP application's RequireTwoStep): until they set one up they reach their own
// account and nothing else. It runs after the sign-in check, on every operation but
// those a person needs to set a second step up.
type SetUp struct{}

func (SetUp) Handle(r *web.Request, next web.Next) *web.Response {
	user := Current(r)
	// A super administrator acting as the person is not asked to set up their two-step.
	if impersonationOf(r) != nil {
		return next(r)
	}
	platform, err := authorization.Platform(r.Context(), user.ID)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	step, err := secondStepOf(r.Context(), user, platform)
	if err != nil {
		r.Report(err)

		return api.ServerError()
	}
	if step.setupRequired() {
		return api.Early(web.JSON(map[string]string{
			"code":    "two_step_setup_required",
			"message": "Set up two-step sign-in to continue.",
		}).WithStatus(http.StatusForbidden))
	}

	return next(r)
}

// SetUpRequired reports whether a signed-in person owes a second step and has none, for
// routes outside the API that send them to set one up instead of refusing them.
func SetUpRequired(ctx context.Context, user *User) (bool, error) {
	platform, err := authorization.Platform(ctx, user.ID)
	if err != nil {
		return false, err
	}
	step, err := secondStepOf(ctx, user, platform)

	return step.setupRequired(), err
}
