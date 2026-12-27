package assistant

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
	"app/support/settings"
)

// platform is the scope of the platform's one row of saved settings.
const platform = "platform"

// saved is the platform's row of `assistant_settings`: what a super administrator
// saved, nil where the environment decides.
type saved struct {
	Provider       *string
	Model          *string
	DailyBudgetUSD *float64
	RunBudgetUSD   *float64
	Revision       int
	UpdatedAt      *time.Time
}

func savedSettings(ctx context.Context, lock bool) (*saved, error) {
	query := `select provider, model, daily_budget_usd::float8 as daily_budget_usd, run_budget_usd::float8 as run_budget_usd,
		revision, updated_at from public.assistant_settings where scope_key = ?`
	if lock {
		query += ` for update`
	}
	rows, err := db.Select[saved](ctx, query, platform)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// savedKey is a provider's key as saved in admin, opened, with when it was saved.
type savedKey struct {
	Provider  string
	APIKey    string
	UpdatedAt *time.Time
}

// errUnreadable is a saved key that this server's application key does not open.
var errUnreadable = errors.New("a saved provider key cannot be decrypted")

func savedKeys(ctx context.Context) (map[string]savedKey, error) {
	rows, err := db.Select[savedKey](ctx, `select provider, api_key, updated_at from public.assistant_provider_keys order by id`)
	if err != nil {
		return nil, err
	}
	keys := make(map[string]savedKey, len(rows))
	for _, row := range rows {
		opened, err := crypt.DecryptString(ctx, row.APIKey)
		if err != nil {
			return nil, fmt.Errorf("%w (%s): %w", errUnreadable, row.Provider, err)
		}
		row.APIKey = opened
		keys[row.Provider] = row
	}

	return keys, nil
}

// Resolved is AssistantProvider: the provider, model, keys and limits in effect, the
// saved settings first and then the environment. Read on every use, so a saved change
// applies to the next reply.
type Resolved struct {
	// on and help are the platform's switches for the assistant and for its answers about
	// the portal.
	on, help bool
	env      settings.Assistant
	setting  *saved
	keys     map[string]savedKey
}

// Resolve reads the settings in effect.
func Resolve(ctx context.Context) (*Resolved, error) {
	setting, err := savedSettings(ctx, false)
	if err != nil {
		return nil, err
	}
	keys, err := savedKeys(ctx)
	if err != nil {
		return nil, err
	}

	switches := platformsettings.Effective(ctx)

	return &Resolved{on: switches.Assistant, help: switches.AssistantHelp, env: settings.From(ctx).Assistant, setting: setting, keys: keys}, nil
}

// Provider is the provider in effect.
func (r *Resolved) Provider() string {
	if r.setting != nil && r.setting.Provider != nil {
		return *r.setting.Provider
	}

	return r.env.Provider
}

// Model is the model in effect: the saved one, else the environment's (or the
// provider's default). A saved model the provider no longer lists (renamed or retired)
// cannot be chosen or priced on the admin page, so the provider's default stands in
// until the next save, as AssistantProvider::model does.
func (r *Resolved) Model() string {
	if r.setting != nil && r.setting.Provider != nil {
		if r.setting.Model != nil && providerOf(*r.setting.Provider).lists(*r.setting.Model) {
			return *r.setting.Model
		}

		return defaultModel(*r.setting.Provider)
	}
	if r.env.Model != "" {
		return r.env.Model
	}

	return defaultModel(r.Provider())
}

// DailyBudget and RunBudget are the spend limits in effect, in USD.
func (r *Resolved) DailyBudget() float64 {
	if r.setting != nil && r.setting.DailyBudgetUSD != nil {
		return *r.setting.DailyBudgetUSD
	}

	return r.env.DailyBudget
}

func (r *Resolved) RunBudget() float64 {
	if r.setting != nil && r.setting.RunBudgetUSD != nil {
		return *r.setting.RunBudgetUSD
	}

	return r.env.RunBudget
}

// EnvironmentKey is the provider's key in the environment, empty for none.
func (r *Resolved) EnvironmentKey(provider string) string {
	if !filled(r.env.Providers[provider].Key) {
		return ""
	}

	return r.env.Providers[provider].Key
}

// Key is the provider's key: the saved one, else the environment's; empty for none.
func (r *Resolved) Key(provider string) string {
	if saved, has := r.keys[provider]; has && filled(saved.APIKey) {
		return saved.APIKey
	}

	return r.EnvironmentKey(provider)
}

// Configured is whether the assistant is on and its provider has a key.
func (r *Resolved) Configured() bool {
	return r.on && r.Key(r.Provider()) != ""
}

// HasKey is whether the provider in effect has a key this server can use, whether the
// assistant is on or not.
func HasKey(ctx context.Context) (bool, error) {
	resolved, err := Resolve(ctx)
	if errors.Is(err, errUnreadable) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	return resolved.Key(resolved.Provider()) != "", nil
}

// Redact takes every saved and environment key out of a provider's message before it
// is logged or shown.
func (r *Resolved) Redact(message string) string {
	var keys []string
	for _, provider := range Providers {
		if saved, has := r.keys[provider.ID]; has && saved.APIKey != "" {
			keys = append(keys, saved.APIKey)
		}
	}
	for _, provider := range Providers {
		if key := r.EnvironmentKey(provider.ID); key != "" {
			keys = append(keys, key)
		}
	}
	// str_replace with a list replaces each in turn.
	for _, key := range keys {
		message = strings.ReplaceAll(message, key, "[redacted]")
	}

	return message
}

func (r *Resolved) effective() map[string]any {
	return map[string]any{"provider": r.Provider(), "model": r.Model(), "daily_budget_usd": r.DailyBudget(), "run_budget_usd": r.RunBudget()}
}

// filledValue is Laravel's `required` of a decoded value: not null, blank or empty.
func filledValue(value php.Value) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return filled(value)
	case php.List:
		return len(value) > 0
	case *php.Object:
		return len(value.Keys) > 0
	}

	return true
}

// filled is Laravel's filled() of text: not blank.
func filled(text string) bool { return strings.TrimSpace(text) != "" }

// stamp is how Laravel writes a time in a resource (toIso8601String).
func stamp(at *time.Time) any {
	if at == nil {
		return nil
	}

	return at.UTC().Format("2006-01-02T15:04:05-07:00")
}

// inspection is AssistantSettings::inspection through AssistantSettingsResource.
func inspection(ctx context.Context) (*php.Object, error) {
	resolved, err := Resolve(ctx)
	if err != nil {
		return nil, err
	}
	today, err := db.Select[struct {
		Spent    float64
		Reserved float64
	}](ctx, `select spent_usd::float8 as spent, reserved_usd::float8 as reserved from public.assistant_budgets where day = ?`,
		date.Now(ctx).UTC().Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	spent, reserved := 0.0, 0.0
	if len(today) > 0 {
		spent, reserved = today[0].Spent, today[0].Reserved
	}
	source := func(saved bool) string {
		if saved {
			return "saved"
		}

		return "environment"
	}
	setting := resolved.setting
	revision := 0
	var updatedAt *time.Time
	if setting != nil {
		revision, updatedAt = setting.Revision, setting.UpdatedAt
	}

	providers := php.List{}
	for _, provider := range Providers {
		models := php.List{}
		for _, model := range provider.Models {
			models = append(models, object("id", model.ID, "label", model.Label,
				"input_usd_per_million", php.Float(model.InputUSD), "output_usd_per_million", php.Float(model.OutputUSD)))
		}
		saved, has := resolved.keys[provider.ID]
		key := resolved.EnvironmentKey(provider.ID)
		if has {
			key = saved.APIKey
		}
		var keySource, lastFour, keyUpdated any
		switch {
		case has:
			keySource = "saved"
		case key != "":
			keySource = "environment"
		}
		if has || key != "" {
			lastFour = lastRunes(key, 4)
		}
		if has {
			keyUpdated = stamp(saved.UpdatedAt)
		}
		providers = append(providers, object("id", provider.ID, "label", provider.Label, "default_model", provider.DefaultModel,
			"models", models, "key", object("source", keySource, "last_four", lastFour, "updated_at", keyUpdated)))
	}

	return object(
		"enabled", resolved.on,
		"help_enabled", resolved.help,
		"configured", resolved.Configured(),
		"provider", resolved.Provider(),
		"model", resolved.Model(),
		"daily_budget_usd", php.Float(resolved.DailyBudget()),
		"run_budget_usd", php.Float(resolved.RunBudget()),
		"sources", object(
			"provider", source(setting != nil && setting.Provider != nil),
			"daily_budget_usd", source(setting != nil && setting.DailyBudgetUSD != nil),
			"run_budget_usd", source(setting != nil && setting.RunBudgetUSD != nil)),
		"revision", php.Int(revision),
		"updated_at", stamp(updatedAt),
		"today", object("spent_usd", php.Float(spent), "reserved_usd", php.Float(reserved)),
		"providers", providers,
	), nil
}

// lastRunes is mb_substr($text, -n): its last n characters.
func lastRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}

	return string(runes[len(runes)-n:])
}

// object is a PHP array with string keys, in the order given.
func object(pairs ...any) *php.Object {
	out := php.NewObject()
	for i := 0; i < len(pairs); i += 2 {
		value := pairs[i+1]
		switch v := value.(type) {
		case int:
			value = php.Int(v)
		case int64:
			value = php.Int(v)
		case float64:
			value = php.Float(v)
		case *int64:
			value = nil
			if v != nil {
				value = php.Int(*v)
			}
		case *string:
			value = nil
			if v != nil {
				value = *v
			}
		}
		out.Set(pairs[i].(string), value)
	}

	return out
}

func respond(ctx context.Context) *web.Response {
	data, err := inspection(ctx)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(phpJSON{object("data", data)})
}

// phpJSON writes a PHP value as the PHP application's response does.
type phpJSON struct{ value php.Value }

func (p phpJSON) MarshalJSON() ([]byte, error) { return php.Encode(p.value), nil }

// superAdministrator answers anyone else as the PHP application's `abort_unless(... 403)`
// does, or its form request's authorize() with `unauthorized`.
func superAdministrator(r *web.Request, formRequest bool) (*authentication.User, *web.Response) {
	user := authentication.Current(r)
	if user.IsSuperAdmin {
		return user, nil
	}
	if formRequest {
		return nil, api.Message(http.StatusForbidden, "This action is unauthorized.")
	}

	return nil, api.Message(http.StatusForbidden, "")
}

// Settings is `v1.admin.assistant-settings.show`.
func Settings(r *web.Request) *web.Response {
	if _, refused := superAdministrator(r, false); refused != nil {
		return refused
	}

	return respond(r)
}

var whitespace = regexp.MustCompile(`\s`)

// validateKey is the key's rules (`sometimes|nullable|string|min:20|max:500|not_regex:/\s/`)
// with the form request's own message for its spaces.
func validateKey(fields *php.Object, invalid *api.Invalid) {
	invalid.Merge(rules.Validate(fields, [][2]string{{"api_key", "sometimes|nullable|string|min:20|max:500"}}))
	value, present := fields.Get("api_key")
	if !present || value == nil {
		return
	}
	text, isText := value.(string)
	if _, isNumber := rules.Numeric(value); !isText && !isNumber {
		invalid.Add("api_key", "The API key cannot contain spaces or line breaks.")

		return
	}
	if !isText {
		text = rules.String(value)
	}
	if whitespace.MatchString(text) {
		invalid.Add("api_key", "The API key cannot contain spaces or line breaks.")
	}
}

// validateChoice is the provider and model's rules: the model must be one the chosen
// provider lists ("model.in" has the form request's own message).
func validateChoice(fields *php.Object, invalid *api.Invalid) {
	ids := make([]string, len(Providers))
	for i, provider := range Providers {
		ids[i] = provider.ID
	}
	invalid.Merge(rules.Validate(fields, [][2]string{{"provider", "required|string|in:" + strings.Join(ids, ",")}, {"model", "required|string"}}))
	model, _ := fields.Get("model")
	if !filledValue(model) {
		return
	}
	provider, _ := fields.Get("provider")
	text, isText := model.(string)
	// $this->string('provider'): text, or nothing.
	name, _ := provider.(string)
	if !isText || !providerOf(name).lists(text) {
		invalid.Add("model", "Choose one of the listed models for this provider.")
	}
}

// UpdateSettings is `v1.admin.assistant-settings.update`.
func UpdateSettings(r *web.Request) *web.Response {
	actor, refused := superAdministrator(r, true)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	invalid := &api.Invalid{}
	validateChoice(fields, invalid)
	invalid.Merge(rules.Validate(fields, [][2]string{
		{"daily_budget_usd", "present|nullable|numeric|min:0.01|max:10000"},
		{"run_budget_usd", "present|nullable|numeric|min:0.001|max:1000"},
		{"revision", "required|integer|min:0"},
	}))
	validateKey(fields, invalid)
	env := settings.From(r).Assistant
	daily, dailyNumeric := limitOf(fields, "daily_budget_usd", env.DailyBudget)
	run, runNumeric := limitOf(fields, "run_budget_usd", env.RunBudget)
	if dailyNumeric && runNumeric && run > daily {
		invalid.Add("run_budget_usd", "The per-reply limit cannot be larger than the daily limit.")
	}
	if invalid.Any() {
		return invalid.Response()
	}

	provider := fields.Values["provider"].(string)
	model := fields.Values["model"].(string)
	revision, _ := rules.Numeric(fields.Values["revision"])
	var key string
	if value, isText := fields.Values["api_key"].(string); isText && filled(value) {
		key = strings.TrimSpace(value)
	}
	resolved, err := Resolve(r)
	if err != nil {
		return web.Fail(err)
	}
	if key == "" && resolved.Key(provider) == "" {
		return api.Refused("api_key", "Add an API key for "+label(provider)+" before switching to it.")
	}
	dailyStored, runStored := storedLimit(fields, "daily_budget_usd"), storedLimit(fields, "run_budget_usd")

	err = db.Transaction(r, func(ctx context.Context) error {
		setting, err := lockSetting(ctx)
		if err != nil {
			return err
		}
		if setting.Revision != int(revision) {
			return input.Refuse(api.Message(http.StatusConflict, "Assistant settings changed since you opened them. Load the saved settings before saving."))
		}
		before, err := Resolve(ctx)
		if err != nil {
			return err
		}
		savedKey, hasKey := before.keys[provider]
		replacesKey := key != "" && (!hasKey || savedKey.APIKey != key)
		same := equalText(setting.Provider, provider) && equalText(setting.Model, model) &&
			equalLimit(setting.DailyBudgetUSD, dailyStored) && equalLimit(setting.RunBudgetUSD, runStored)
		if !replacesKey && same {
			return nil
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if replacesKey {
			sealed, err := crypt.EncryptString(ctx, key)
			if err != nil {
				return err
			}
			if _, err := db.Exec(ctx, `insert into public.assistant_provider_keys (provider, api_key, updated_by, created_at, updated_at)
				values (?, ?, ?, ?, ?) on conflict (provider) do update set api_key = excluded.api_key, updated_by = excluded.updated_by,
				updated_at = excluded.updated_at`, provider, sealed, actor.ID, now, now); err != nil {
				return err
			}
		}
		if _, err := db.Exec(ctx, `update public.assistant_settings set provider = ?, model = ?, daily_budget_usd = ?, run_budget_usd = ?,
			revision = ?, updated_by = ?, updated_at = ? where scope_key = ?`,
			provider, model, dailyStored, runStored, setting.Revision+1, actor.ID, now, platform); err != nil {
			return err
		}
		after, err := Resolve(ctx)
		if err != nil {
			return err
		}
		var replaced any
		if replacesKey {
			replaced = provider
		}

		return audit.Record(ctx, audit.Entry{Action: "assistant.settings.updated", Actor: &actor.ID,
			Details: map[string]any{"before": before.effective(), "after": after.effective(), "key_replaced": replaced}})
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return respond(r)
}

// limitOf is a limit as the form request's after() reads it: the field, or the
// environment's when it is null; numeric is false for anything is_numeric refuses.
func limitOf(fields *php.Object, field string, fallback float64) (float64, bool) {
	value, _ := fields.Get(field)
	if value == nil {
		return fallback, true
	}

	return rules.Numeric(value)
}

// storedLimit is the limit to save: nil for the environment's.
func storedLimit(fields *php.Object, field string) *float64 {
	value := fields.Values[field]
	if value == nil {
		return nil
	}
	number, _ := rules.Numeric(value)

	return &number
}

func equalText(stored *string, value string) bool { return stored != nil && *stored == value }

func equalLimit(stored, value *float64) bool {
	if stored == nil || value == nil {
		return stored == nil && value == nil
	}

	return *stored == *value
}

// lockSetting is the platform's row, made if missing and locked for the transaction.
func lockSetting(ctx context.Context) (*saved, error) {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `insert into public.assistant_settings (scope_key, revision, created_at, updated_at)
		values (?, 0, ?, ?) on conflict do nothing`, platform, now, now); err != nil {
		return nil, err
	}
	setting, err := savedSettings(ctx, true)
	if err == nil && setting == nil {
		err = errors.New("assistant: the platform's settings row is missing")
	}

	return setting, err
}

// DestroyKey is `v1.admin.assistant-settings.keys.destroy`.
func DestroyKey(r *web.Request) *web.Response {
	// The route takes only a listed provider (routes/api.go's shapes).
	provider := r.PathValue("provider")
	actor, refused := superAdministrator(r, false)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		// Serialized with saves, which may switch the active provider.
		if _, err := lockSetting(ctx); err != nil {
			return err
		}
		found, err := db.Select[struct{ ID int64 }](ctx, `select id from public.assistant_provider_keys where provider = ? for update`, provider)
		if err != nil || len(found) == 0 {
			return err
		}
		resolved, err := Resolve(ctx)
		if err != nil {
			return err
		}
		if provider == resolved.Provider() && resolved.EnvironmentKey(provider) == "" {
			return input.Refuse(api.Refused("provider", "This is the only key for the active provider. Switch to another provider before removing it."))
		}
		if _, err := db.Exec(ctx, `delete from public.assistant_provider_keys where id = ?`, found[0].ID); err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: "assistant.provider_key.removed", Actor: &actor.ID,
			Details: map[string]any{"provider": provider}})
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return respond(r)
}

// TestConnection is `v1.admin.assistant-settings.test`: one short prompt with the
// given (or stored) key. Nothing is saved or charged to the allowance.
func TestConnection(r *web.Request) *web.Response {
	if _, refused := superAdministrator(r, true); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	invalid := &api.Invalid{}
	validateChoice(fields, invalid)
	validateKey(fields, invalid)
	if invalid.Any() {
		return invalid.Response()
	}
	provider := fields.Values["provider"].(string)
	model := fields.Values["model"].(string)
	resolved, err := Resolve(r)
	if err != nil {
		return web.Fail(err)
	}
	key := resolved.Key(provider)
	if value, isText := fields.Values["api_key"].(string); isText && filled(value) {
		key = strings.TrimSpace(value)
	}
	if key == "" {
		return web.JSON(phpJSON{object("data", object("ok", false, "latency_ms", nil,
			"error", "There is no API key for "+label(provider)+". Enter one to test it."))})
	}
	started := time.Now()
	failure := Prompt(r, Request{Provider: provider, Model: model, Key: key, Timeout: 20 * time.Second,
		Instructions: "You confirm that a connection works.", Prompt: "Reply with the single word OK."})
	latency := php.Int(time.Since(started).Round(time.Millisecond) / time.Millisecond)
	if failure == nil {
		return web.JSON(phpJSON{object("data", object("ok", true, "latency_ms", latency, "error", nil))})
	}
	message := resolved.Redact(strings.ReplaceAll(firstRunes(failure.Error(), 600), key, "[redacted]"))
	if message == "" {
		message = "The provider did not respond."
	}

	return web.JSON(phpJSON{object("data", object("ok", false, "latency_ms", latency, "error", message))})
}

// firstRunes is mb_substr($text, 0, n).
func firstRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}

	return string(runes[:n])
}
