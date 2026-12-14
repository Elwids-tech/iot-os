package authentication

import (
	"context"
	"net/http"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// Security is the person's security page (`v1.me.security`), as the PHP application's
// SecurityController shows it: their two-step sign-in, who requires it, and their
// passkeys.
func Security(r *web.Request) *web.Response {
	user := Current(r)
	platform, err := authorization.Platform(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	step, err := secondStepOf(r, user, platform)
	if err != nil {
		return web.Fail(err)
	}

	// Who requires it (FR-020, FR-021): "platform", then each requiring organization by name.
	requiredBy := []any{}
	if user.IsSuperAdmin || platform[authorization.PlatformAccess] {
		requiredBy = append(requiredBy, "platform")
	}
	requiring, err := db.Select[struct {
		UUID string
		Name string
	}](r, `select o.uuid::text as uuid, o.name from public.organizations o
		join public.organization_user m on m.organization_id = o.id
		where m.user_id = ? and o.deleted_at is null and o.two_step_required order by o.name`, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	for _, organization := range requiring {
		requiredBy = append(requiredBy, map[string]string{"organization": organization.UUID, "name": organization.Name})
	}

	remaining := 0
	var confirmedAt *string
	if step.enabled {
		at := zulu(r, user.TwoFactorConfirmedAt)
		confirmedAt = &at
		stored, err := db.Select[*string](r, `select two_factor_recovery_codes from public.users where id = ?`, user.ID)
		if err != nil {
			return web.Fail(err)
		}
		if len(stored) > 0 && stored[0] != nil {
			codes, err := OpenRecoveryCodes(r, *stored[0])
			if err != nil {
				return web.Fail(err)
			}
			remaining = len(codes)
		}
	}

	deployment := settings.From(r)
	passkeys, err := db.Select[passkey](r, `select id, name, relying_party_id, created_at, last_used_at from public.passkeys
		where user_id = ? order by created_at, id`, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	items := []map[string]any{}
	for _, passkey := range passkeys {
		items = append(items, passkey.resource(r, deployment))
	}
	var unavailable any
	available := passkeysAvailable(deployment)
	if !available {
		unavailable = "not_https"
	}

	return web.JSON(map[string]any{"data": map[string]any{
		"two_step": map[string]any{
			"enabled":                  step.enabled,
			"confirmed_at":             confirmedAt,
			"recovery_codes_remaining": remaining,
			"required":                 len(requiredBy) > 0,
			"required_by":              requiredBy,
			"satisfied":                step.satisfied,
		},
		"passkeys": map[string]any{
			"available":          available,
			"unavailable_reason": unavailable,
			"items":              items,
		},
	}})
}

// zulu is Carbon's toIso8601ZuluString for a column without a time zone.
func zulu(ctx context.Context, at *time.Time) string {
	return madeAt(ctx, at).UTC().Format("2006-01-02T15:04:05Z")
}

func zuluOrNull(ctx context.Context, at *time.Time) any {
	if at == nil {
		return nil
	}

	return zulu(ctx, at)
}

const (
	resetByAdmin   = "admin"
	resetByConsole = "console"
	keptTwoStep    = "two_step_reset"
)

// ResetTwoStep is an administrator's reset of someone else's two-step sign-in
// (`v1.admin.users.two-step.reset`, spec 034, FR-024), as the PHP application's
// ResetTwoStep action does: their authenticator, recovery codes and passkeys go, every
// sign-in of theirs ends, and the reset is recorded with its reason and mailed to them.
func ResetTwoStep(r *web.Request) *web.Response {
	named := r.PathValue("user")
	person, err := Users{}.Find(r, named)
	if err != nil {
		return web.Fail(err)
	}
	if person == nil {
		return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.User+"] "+named))
	}
	actor := Current(r)
	platform, err := authorization.Platform(r, actor.ID)
	if err != nil {
		return web.Fail(err)
	}
	if !actor.IsSuperAdmin && !platform[authorization.PlatformResetTwoStep] {
		// Laravel renders the refusal of `can:` inside the no-store rule, unlike the 404.
		return api.Message(http.StatusForbidden, "This action is unauthorized.")
	}

	fields := trimmed(input(r))
	value := fields["reason"]
	reason, isText := value.(string)
	switch {
	case !filled(value):
		return api.Refused("reason", "The reason field is required.")
	case !isText:
		return api.Refused("reason", "The reason field must be a string.")
	case utf8.RuneCountInString(reason) > 500:
		return api.Refused("reason", "The reason field must not be greater than 500 characters.")
	}

	if actor.ID == person.ID {
		return api.Message(http.StatusForbidden, "You cannot reset your own two-step sign-in.")
	}
	if person.IsSuperAdmin && !actor.IsSuperAdmin {
		return api.Message(http.StatusForbidden, "Only a super administrator can reset the two-step sign-in of a super administrator.")
	}

	if _, err := resetTwoStep(r, r, person, &actor.ID, reason, resetByAdmin); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

// resetTwoStep is the PHP application's ResetTwoStep action once it is allowed: the
// person's authenticator, recovery codes and passkeys go, every sign-in of theirs ends,
// and the reset is recorded (no actor for the server operator) and mailed to them. r is
// the administrator's request, or nil for the console. It returns the passkeys removed.
func resetTwoStep(r *web.Request, ctx context.Context, person *User, actor *int64, reason, source string) (int, error) {
	count := 0
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `update public.users set two_factor_secret = null, two_factor_recovery_codes = null,
			two_factor_confirmed_at = null, updated_at = ? where id = ?
			and (two_factor_secret is not null or two_factor_recovery_codes is not null or two_factor_confirmed_at is not null)`,
			now(ctx), person.ID); err != nil {
			return err
		}
		removed, err := db.Exec(ctx, `delete from public.passkeys where user_id = ?`, person.ID)
		if err != nil {
			return err
		}
		passkeys, err := removed.RowsAffected()
		if err != nil {
			return err
		}
		if err := endSignInsEverywhere(r, ctx, person, keptTwoStep); err != nil {
			return err
		}
		count = int(passkeys)

		return RecordSecurityChange(ctx, person, TwoStepReset, actor, SecurityDetails{Reason: reason, Source: source, PasskeysRemoved: &count})
	})

	return count, err
}

// ResetTwoStepFromConsole is the server operator's reset (`auth:reset-two-step`, spec
// 034, FR-026), recorded with no actor and the source `console`.
func ResetTwoStepFromConsole(ctx context.Context, person *User, reason string) (int, error) {
	return resetTwoStep(nil, ctx, person, nil, reason, resetByConsole)
}
