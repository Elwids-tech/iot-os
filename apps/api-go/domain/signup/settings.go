// Package signup is self sign-up (spec 035): the public form, its link, the waiting
// page, and what platform staff see and set of it.
package signup

import (
	"context"
	"net/http"
	"slices"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/rules"
	"app/support/settings"
)

// Settings is the one row of `sign_up_settings`, with the PHP application's defaults
// for a row that is not there (SignUpSettings::get).
type Settings struct {
	Open        bool
	FreeBeta    bool
	NotifyPush  bool
	NotifyEmail bool
	DailyLimit  int
	Revision    int
	UpdatedAt   *time.Time
	UpdatedBy   *int64
}

func currentSettings(ctx context.Context) (Settings, error) {
	rows, err := db.Select[Settings](ctx, `select open, free_beta, notify_push, notify_email, daily_limit, revision, updated_at, updated_by
		from public.sign_up_settings where id = 1`)
	if err != nil || len(rows) == 0 {
		return Settings{FreeBeta: true, NotifyPush: true, DailyLimit: 50}, err
	}

	return rows[0], nil
}

// startedToday counts the sign-ups started today (UTC) that are waiting or completed:
// what the daily ceiling counts (FR-042).
func startedToday(ctx context.Context) (int, error) {
	now := date.Now(ctx).UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	return db.SelectOne[int](ctx, `select count(*) from public.sign_ups where state in ('waiting', 'completed') and created_at >= ?`, midnight)
}

// SettingsAnswer is the settings as a super administrator sees them.
type SettingsAnswer struct {
	Open          bool       `json:"open"`
	FreeBeta      bool       `json:"free_beta"`
	NotifyPush    bool       `json:"notify_push"`
	NotifyEmail   bool       `json:"notify_email"`
	DailyLimit    int        `json:"daily_limit"`
	Revision      int        `json:"revision"`
	UpdatedAt     *string    `json:"updated_at"`
	UpdatedBy     *UpdatedBy `json:"updated_by"`
	PushAvailable bool       `json:"push_available"`
	MailAvailable bool       `json:"mail_available"`
	MyPushDevices int        `json:"my_push_devices"`
	Today         struct {
		Started int `json:"started"`
		Limit   int `json:"limit"`
	} `json:"today"`
}

// UpdatedBy names who saved the settings last, while they exist.
type UpdatedBy struct {
	UserID int64  `json:"user_id"`
	Name   string `json:"name"`
}

// ShowSettings is the settings page (`v1.admin.sign-up-settings.show`), for super
// administrators only.
func ShowSettings(r *web.Request) *web.Response {
	user := authentication.Current(r)
	if !user.IsSuperAdmin {
		return api.Message(http.StatusForbidden, "")
	}
	current, err := currentSettings(r)
	if err != nil {
		return web.Fail(err)
	}

	return settingsAnswer(r, user, current)
}

// settingsWritten are UpdateSignUpSettingsRequest's rules.
var settingsWritten = [][2]string{
	{"open", "required|boolean"},
	{"free_beta", "required|boolean"},
	{"notify_push", "required|boolean"},
	{"notify_email", "required|boolean"},
	{"daily_limit", "required|integer|min:1|max:10000"},
	{"revision", "required|integer|min:0"},
}

// UpdateSettings saves the settings (`v1.admin.sign-up-settings.update`) over the
// revision the page read, or refuses when someone saved since.
func UpdateSettings(r *web.Request) *web.Response {
	user := authentication.Current(r)
	if !user.IsSuperAdmin {
		return api.Message(http.StatusForbidden, "This action is unauthorized.")
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, settingsWritten); invalid.Any() {
		return invalid.Response()
	}
	flag := func(name string) bool { value, _ := fields.Get(name); return input.Bool(value) }
	number := func(name string) int { value, _ := fields.Get(name); return int(rules.Whole(value)) }
	wanted := Settings{
		Open: flag("open"), FreeBeta: flag("free_beta"), NotifyPush: flag("notify_push"), NotifyEmail: flag("notify_email"),
		DailyLimit: number("daily_limit"),
	}
	revision := number("revision")

	err := db.Transaction(r, func(ctx context.Context) error {
		rows, err := db.Select[Settings](ctx, `select open, free_beta, notify_push, notify_email, daily_limit, revision from public.sign_up_settings where id = 1 for update`)
		if err != nil {
			return err
		}
		if len(rows) == 0 || rows[0].Revision != revision {
			return input.Refuse(api.Message(http.StatusConflict, "Sign-up settings changed. Refresh before saving."))
		}
		row := rows[0]
		// Each field that changed.
		changes := map[string]any{}
		for _, field := range []struct {
			name     string
			from, to any
		}{
			{"open", row.Open, wanted.Open}, {"free_beta", row.FreeBeta, wanted.FreeBeta}, {"notify_push", row.NotifyPush, wanted.NotifyPush},
			{"notify_email", row.NotifyEmail, wanted.NotifyEmail}, {"daily_limit", row.DailyLimit, wanted.DailyLimit},
		} {
			if field.from != field.to {
				changes[field.name] = map[string]any{"from": field.from, "to": field.to}
			}
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.sign_up_settings set open = ?, free_beta = ?, notify_push = ?, notify_email = ?, daily_limit = ?,
			revision = ?, updated_by = ?, updated_at = ? where id = 1`,
			wanted.Open, wanted.FreeBeta, wanted.NotifyPush, wanted.NotifyEmail, wanted.DailyLimit, revision+1, user.ID, now); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "sign_up_settings.updated", Actor: &user.ID,
			Details: map[string]any{"changes": changes}})
	})
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}
	current, err := currentSettings(r)
	if err != nil {
		return web.Fail(err)
	}

	return settingsAnswer(r, user, current)
}

// settingsAnswer says too whether each channel can work on this deployment, and how
// many push devices the person has (FR-024, FR-029).
func settingsAnswer(r *web.Request, user *authentication.User, current Settings) *web.Response {
	answer := SettingsAnswer{
		Open: current.Open, FreeBeta: current.FreeBeta, NotifyPush: current.NotifyPush, NotifyEmail: current.NotifyEmail,
		DailyLimit: current.DailyLimit, Revision: current.Revision, UpdatedAt: zuluOrNull(current.UpdatedAt),
		PushAvailable: settings.From(r).Push,
		MailAvailable: !slices.Contains([]string{"log", "array"}, config.From(r).Mail.Mailer),
	}
	if current.UpdatedBy != nil {
		names, err := db.Select[string](r, `select name from public.users where id = ?`, *current.UpdatedBy)
		if err != nil {
			return web.Fail(err)
		}
		if len(names) > 0 {
			answer.UpdatedBy = &UpdatedBy{UserID: *current.UpdatedBy, Name: names[0]}
		}
	}
	started, err := startedToday(r)
	if err != nil {
		return web.Fail(err)
	}
	answer.Today.Started, answer.Today.Limit = started, current.DailyLimit
	if answer.MyPushDevices, err = db.SelectOne[int](r, `select count(*) from public.push_devices where user_id = ?`, user.ID); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": answer})
}
