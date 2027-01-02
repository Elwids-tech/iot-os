// Package platformsettings is the admin app's Platform features page (spec 049, ADR-075):
// what a super administrator sees of the platform's features and preferences, and changes.
// support/platformsettings says what is in effect.
package platformsettings

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/adapters"
	"app/domain/assistant"
	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/passport"
	features "app/support/platformsettings"
	"app/support/rules"
	"app/support/settings"
)

// offered are the settings this release lets an administrator change, in the page's order.
var offered = []setting{
	{key: features.Agents, missing: signingKeys, effect: "connections", count: connections(`c.integration_application_id is null`)},
	{key: features.PartnerConnections, missing: signingKeys, effect: "connections", count: connections(`exists (
		select 1 from public.integration_applications a where a.id = c.integration_application_id and a.revoked_at is null)`)},
	{key: features.SignInApps, missing: signingKeys, effect: "applications", count: signInApps},
	{key: features.Assistant, missing: providerKey},
	{key: features.AssistantHelp, missing: assistantOn},
	{key: features.BuildingWrites, missing: adaptersInstalled, effect: "overrides_in_force", count: overrides, changed: adapters.RedeployEveryWriter},
	{key: features.ProductAnalytics, missing: keyAndNotice},
	{key: features.PlatformName, read: platformName},
	{key: features.PlatformURL, read: webAddress},
	{key: features.AgentRedirectDomains, read: returnAddresses},
	{key: features.MapStyleURL, read: webAddress},
	{key: features.ProductAnalyticsKey, read: projectKey},
	{key: features.ProductAnalyticsRegion, read: region},
	{key: features.PrivacyNoticeURL, read: webAddress},
}

type setting struct {
	key string
	// read is the value to save from the one sent, or why it is refused: nil for a switch,
	// which is true or false.
	read func(sent any) (any, string)
	// missing says what the setting needs and does not have, or nil.
	missing func(context.Context) (*lack, error)
	// effect names what turning it off would stop, and count counts it; none where there is
	// nothing to count.
	effect string
	count  func(context.Context) (int64, error)
	// changed is what turning it on or off sets going, in the transaction that saves it.
	changed func(ctx context.Context, actor int64) error
}

// overrides counts the equipment held off its automatic value, which the platform cannot
// put back while writing is off.
func overrides(ctx context.Context) (int64, error) {
	return db.SelectOne[int64](ctx, `select count(*) from public.overrides where released_at is null`)
}

// connections counts the people's connections that are neither ended nor expired.
func connections(which string) func(context.Context) (int64, error) {
	return func(ctx context.Context) (int64, error) {
		return db.SelectOne[int64](ctx, `select count(*) from public.agent_connections c
			where c.revoked_at is null and c.expires_at > ? and `+which, date.Now(ctx).UTC())
	}
}

// signInApps counts the sign-in apps that are turned on.
func signInApps(ctx context.Context) (int64, error) {
	return db.SelectOne[int64](ctx, `select count(*) from public.sign_in_applications a
		left join public.organizations o on o.id = a.organization_id where a.disabled_at is null and o.deleted_at is null`)
}

// lack is a prerequisite that is not there: the reason's code, and what a person is told.
type lack struct{ reason, message string }

// signingKeys: agents, partner applications and sign-in apps are all given tokens the
// platform signs.
func signingKeys(ctx context.Context) (*lack, error) {
	server := settings.From(ctx)
	if passport.PrivateKey(server.PassportPrivateKey) != nil && passport.PublicKey(server.PassportPublicKey) != nil {
		return nil, nil
	}

	return &lack{"no_signing_keys", "The platform has no signing keys, so this cannot be turned on. The next deployment creates them."}, nil
}

// providerKey: the assistant needs a key for the provider chosen on the AI assistant page.
func providerKey(ctx context.Context) (*lack, error) {
	has, err := assistant.HasKey(ctx)
	if err != nil || has {
		return nil, err
	}

	return &lack{"no_provider_key", "The assistant's provider has no key, so this cannot be turned on. Add one on the AI assistant page."}, nil
}

// assistantOn: answers about the portal come from the assistant.
func assistantOn(ctx context.Context) (*lack, error) {
	on, err := now(ctx, features.Assistant)
	if err != nil || on == true {
		return nil, err
	}

	return &lack{"assistant_off", "The assistant is off, so this cannot be turned on. Turn the assistant on first."}, nil
}

// keyAndNotice: product analytics is sent to a PostHog project, and people are told about
// it by a privacy notice they can read. Whether the key belongs to a project cannot be
// asked: PostHog answers one that does not as it answers one that does.
func keyAndNotice(ctx context.Context) (*lack, error) {
	for _, needed := range []struct {
		key string
		lack
	}{
		{features.ProductAnalyticsKey, lack{"no_analytics_key", "There is no project key for product analytics, so this cannot be turned on. Add the key first."}},
		{features.PrivacyNoticeURL, lack{"no_privacy_notice", "There is no address of a privacy notice, so this cannot be turned on. Add the address first."}},
	} {
		if held, err := now(ctx, needed.key); err != nil {
			return nil, err
		} else if held == "" {
			return &needed.lack, nil
		}
	}

	return nil, nil
}

// now is another setting's value in effect. It is read from the database, since what this
// process kept may be older than another one's change.
func now(ctx context.Context, key string) (any, error) {
	rows, err := db.Select[row](ctx, rowColumns+` where s.key = ?`, key)
	if err != nil {
		return nil, err
	}
	held := row{}
	if len(rows) > 0 {
		held = rows[0]
	}

	return features.InEffect(held.saved(), features.ServerValues(ctx)[key]), nil
}

// adaptersInstalled: equipment is written to by the adapters, which a server has or not.
func adaptersInstalled(ctx context.Context) (*lack, error) {
	if settings.From(ctx).Adapters {
		return nil, nil
	}

	return &lack{"adapters_not_installed", "Device adapters are not installed on this server, so this cannot be turned on. Whoever runs the server installs them."}, nil
}

func find(key string) (setting, bool) {
	for _, each := range offered {
		if each.key == key {
			return each, true
		}
	}

	return setting{}, false
}

// row is what was saved. One that was never saved is the zero row.
type row struct {
	Key           string
	Value         *string
	Revision      int64
	UpdatedAt     *time.Time
	UpdatedBy     *int64
	UpdatedByName *string `db:"updated_by_name"`
}

func (r row) saved() json.RawMessage {
	if r.Value == nil {
		return nil
	}

	return json.RawMessage(*r.Value)
}

const rowColumns = `select s.key, s.value::text as value, s.revision, s.updated_at, s.updated_by, u.name as updated_by_name
	from public.platform_settings s left join public.users u on u.id = s.updated_by`

// view is a setting as a super administrator reads it.
type view struct {
	Key         string  `json:"key"`
	Value       any     `json:"value"`
	Source      string  `json:"source"`
	ServerValue any     `json:"server_value"`
	SavedValue  any     `json:"saved_value"`
	Revision    int64   `json:"revision"`
	UpdatedAt   *string `json:"updated_at"`
	UpdatedBy   *person `json:"updated_by"`
	// Available is whether it may be turned on now, and Working is false for one that is
	// on without what it needs. Both are true for a preference, which needs nothing.
	Available bool             `json:"available"`
	Reason    *string          `json:"unavailable_reason"`
	Working   bool             `json:"working"`
	Effects   map[string]int64 `json:"effects"`
}

type person struct {
	UserID int64  `json:"user_id"`
	Name   string `json:"name"`
}

func (s setting) view(ctx context.Context, held row) (view, error) {
	server := features.ServerValues(ctx)[s.key]
	shown := view{Key: s.key, Value: features.InEffect(held.saved(), server), Source: "server", ServerValue: server, Revision: held.Revision,
		UpdatedAt: api.TimeOrNull(held.UpdatedAt), Available: true, Working: true, Effects: map[string]int64{}}
	if held.saved() != nil {
		shown.Source, shown.SavedValue = "saved", shown.Value
	}
	if held.UpdatedBy != nil && held.UpdatedByName != nil {
		shown.UpdatedBy = &person{UserID: *held.UpdatedBy, Name: *held.UpdatedByName}
	}
	if s.missing == nil {
		return shown, nil
	}
	lacking, err := s.missing(ctx)
	if err != nil {
		return shown, err
	}
	if lacking != nil {
		shown.Available, shown.Reason, shown.Working = false, &lacking.reason, shown.Value != true
	}
	if s.count != nil {
		shown.Effects[s.effect], err = s.count(ctx)
	}

	return shown, err
}

// refused is the answer to anyone but a super administrator, or nil.
func refused(r *web.Request) *web.Response {
	if !authentication.Current(r).IsSuperAdmin {
		return api.Message(http.StatusForbidden, "This action is unauthorized.")
	}

	return nil
}

// Index answers `GET /v1/admin/platform-settings`.
func Index(r *web.Request) *web.Response {
	if answer := refused(r); answer != nil {
		return answer
	}
	rows, err := db.Select[row](r, rowColumns)
	if err != nil {
		return web.Fail(err)
	}
	held := map[string]row{}
	for _, each := range rows {
		held[each.Key] = each
	}
	shown := make([]view, len(offered))
	for i, each := range offered {
		if shown[i], err = each.view(r, held[each.key]); err != nil {
			return web.Fail(err)
		}
	}

	return web.JSON(map[string]any{"data": shown})
}

// Update answers `PUT /v1/admin/platform-settings/{setting}`: the value applies from now
// on, whatever the server's is.
func Update(r *web.Request) *web.Response {
	if answer := refused(r); answer != nil {
		return answer
	}
	changing, known := find(r.PathValue("setting"))
	if !known {
		return unknown()
	}
	fields := input.JSON(r)
	invalid := rules.Validate(fields, [][2]string{{"value", "present"}, {"revision", "required|integer|min:0"}})
	var next json.RawMessage
	if sent, given := fields.Values["value"]; given {
		read := changing.read
		if read == nil {
			read = trueOrFalse
		}
		value, problem := read(sent)
		if problem != "" {
			invalid.Add("value", problem)
		}
		var err error
		if next, err = json.Marshal(value); err != nil {
			return web.Fail(err)
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}

	return change(r, changing, next, rules.Whole(fields.Values["revision"]))
}

// Destroy answers `DELETE /v1/admin/platform-settings/{setting}`: the server's value
// applies again.
func Destroy(r *web.Request) *web.Response {
	if answer := refused(r); answer != nil {
		return answer
	}
	changing, known := find(r.PathValue("setting"))
	if !known {
		return unknown()
	}
	text, _ := api.Query(r)["revision"].(string)
	revision, err := strconv.ParseInt(text, 10, 64)
	if err != nil || revision < 0 {
		invalid := api.Invalid{}
		invalid.Add("revision", "The revision field must be a whole number.")

		return invalid.Response()
	}

	return change(r, changing, nil, revision)
}

// change saves a value, or with none follows the server again, over the revision the page
// read.
func change(r *web.Request, changing setting, next json.RawMessage, revision int64) *web.Response {
	actor := authentication.Current(r).ID
	var shown view
	err := db.Transaction(r, func(ctx context.Context) error {
		rows, err := db.Select[row](ctx, rowColumns+` where s.key = ? for update of s`, changing.key)
		if err != nil {
			return err
		}
		held := row{Key: changing.key}
		if len(rows) > 0 {
			held = rows[0]
		}
		if held.Revision != revision {
			return input.Refuse(stale())
		}
		if !same(next, held.saved()) {
			server := features.ServerValues(ctx)[changing.key]
			from, to := features.InEffect(held.saved(), server), features.InEffect(next, server)
			if changing.missing != nil {
				lacking, err := changing.missing(ctx)
				if err != nil {
					return err
				}
				if lacking != nil && to == true && from != true {
					invalid := api.Invalid{}
					invalid.Add("value", lacking.message)

					return input.Refuse(invalid.Response())
				}
			}
			if err := changing.save(ctx, next, revision, actor); err != nil {
				return err
			}
			source := "saved"
			if next == nil {
				source = "server"
			}
			if err := audit.Record(ctx, audit.Entry{Action: "platform_settings.updated", Actor: &actor,
				Changed: map[string]any{changing.key: to}, Old: map[string]any{changing.key: from}, Details: map[string]any{"source": source}}); err != nil {
				return err
			}
			if changing.changed != nil && from != to {
				if err := changing.changed(ctx, actor); err != nil {
					return err
				}
			}
			if rows, err = db.Select[row](ctx, rowColumns+` where s.key = ?`, changing.key); err != nil {
				return err
			}
			held = rows[0]
		}
		shown, err = changing.view(ctx, held)

		return err
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}
	features.Forget(r)

	return web.JSON(map[string]any{"data": shown})
}

// save writes the value over the revision given. Two people may both have read a setting
// nobody had saved: there is no row to lock, and the second one changes nothing.
func (s setting) save(ctx context.Context, value json.RawMessage, revision, actor int64) error {
	var written *string
	if value != nil {
		text := string(value)
		written = &text
	}
	saved, err := db.Select[int64](ctx, `insert into public.platform_settings as s (key, value, revision, updated_by, updated_at) values (?, ?::jsonb, 1, ?, ?)
		on conflict (key) do update set value = excluded.value, revision = s.revision + 1, updated_by = excluded.updated_by, updated_at = excluded.updated_at
		where s.revision = ? returning s.revision`, s.key, written, actor, date.Now(ctx).UTC().Truncate(time.Second), revision)
	if err == nil && len(saved) == 0 {
		return input.Refuse(stale())
	}

	return err
}

// same compares what is saved with what would be. The database writes JSON its own way.
func same(next, saved json.RawMessage) bool {
	if next == nil || saved == nil {
		return next == nil && saved == nil
	}
	var one, other any

	return json.Unmarshal(next, &one) == nil && json.Unmarshal(saved, &other) == nil && reflect.DeepEqual(one, other)
}

func unknown() *web.Response {
	return api.Message(http.StatusNotFound, "There is no such platform setting.")
}

func stale() *web.Response {
	return api.Message(http.StatusConflict, "Someone else changed this setting. Load the saved settings and try again.")
}
