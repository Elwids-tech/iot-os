// Package platformsettings answers the platform's features as they are in effect: the value
// a super administrator saved in the admin app, else the server's (spec 049, ADR-075). It
// is the only reader of settings.Server; anything else that read it would ignore what an
// administrator saved.
package platformsettings

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/support/settings"
)

// The settings' keys in public.platform_settings.
const (
	Agents               = "agents"
	PartnerConnections   = "partner_connections"
	SignInApps           = "sign_in_apps"
	Assistant            = "assistant"
	AssistantHelp        = "assistant_help"
	BuildingWrites       = "building_writes"
	PlatformName         = "platform_name"
	PlatformURL          = "platform_url"
	AgentRedirectDomains = "agent_redirect_domains"
	MapStyleURL          = "map_style_url"

	ProductAnalytics       = "product_analytics"
	ProductAnalyticsKey    = "product_analytics_key"
	ProductAnalyticsRegion = "product_analytics_region"
	PrivacyNoticeURL       = "privacy_notice_url"
)

// Product analytics has no server value: it starts off, without a key, in the EU, whatever
// the environment says. A copied environment file must not send anybody's activity
// (ADR-085).
const regionAtFirst = "eu"

// keptFor is how long a process goes on using the rows it read. A change is in effect
// everywhere within 10 seconds (FR-009).
const keptFor = 5 * time.Second

// Values are the settings in effect. Whether one can work (a signing key, a provider's
// key) is not in them: the application's processes do not all have the same environment.
// Writing to buildings is not here either, since it is never read from what was kept.
type Values struct {
	Agents, Partners, SignInApps bool
	// AssistantHelp counts only while Assistant is on.
	Assistant, AssistantHelp bool
	// PlatformName is what the product is called where no brand is in effect, and
	// PlatformSite the site the Powered by line links to, empty for none.
	PlatformName, PlatformSite string
	// AgentRedirectDomains are the return addresses an agent may register, as URL
	// prefixes, or `*` for any.
	AgentRedirectDomains []string
	// MapStyleURL is the map's style, empty for the built-in one.
	MapStyleURL string
	// ProductAnalytics is the switch alone: nothing is recorded without PostHog's project
	// key and the address of the privacy notice people are sent to, empty for none.
	ProductAnalytics                      bool
	ProductAnalyticsKey, PrivacyNoticeURL string
	// ProductAnalyticsRegion is where PostHog keeps it: eu or us.
	ProductAnalyticsRegion string
}

// Kept is what one process read of the saved values. The application's services hold it,
// so each application has its own, in a test as well.
type Kept struct {
	mu    sync.Mutex
	saved map[string]json.RawMessage
	at    time.Time
	// reading changes when the kept rows are dropped: a read that began before is stale.
	reading int
}

// Source is how the kept values are reached: the application's services embed them.
type Source interface{ PlatformSettings() *Kept }

func (k *Kept) PlatformSettings() *Kept { return k }

// Effective is the platform's settings in effect, at most 5 seconds old. When the saved
// values cannot be read, every switch is off and the rest is the server's: an old "on" is
// never used for one that may have been turned off since.
func Effective(ctx context.Context) Values {
	server := settings.From(ctx).Server
	saved, err := kept(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "The saved platform settings cannot be read: the platform's switches are off until they can.", "error", err.Error())
		}

		return Values{PlatformName: server.PlatformName, PlatformSite: server.PlatformSite,
			AgentRedirectDomains: server.AgentRedirectDomains, MapStyleURL: server.MapStyleURL, ProductAnalyticsRegion: regionAtFirst}
	}

	return inEffect(saved, server)
}

// Unsaved is what is in effect where nothing was ever saved, and whether the platform then
// writes to buildings. Only the release checks ask for it: they run before a deploy too, on
// a database that may not have the table yet.
func Unsaved(ctx context.Context) (values Values, buildingWrites bool) {
	server := settings.From(ctx).Server

	return inEffect(nil, server), server.BuildingWrites
}

func inEffect(saved map[string]json.RawMessage, server settings.Server) Values {
	return Values{
		Agents:               On(saved[Agents], server.Agents),
		Partners:             On(saved[PartnerConnections], server.Partners),
		SignInApps:           On(saved[SignInApps], server.SignInApps),
		Assistant:            On(saved[Assistant], server.Assistant),
		AssistantHelp:        On(saved[AssistantHelp], server.AssistantHelp),
		PlatformName:         preferred(saved[PlatformName], server.PlatformName),
		PlatformSite:         preferred(saved[PlatformURL], server.PlatformSite),
		AgentRedirectDomains: preferred(saved[AgentRedirectDomains], server.AgentRedirectDomains),
		MapStyleURL:          preferred(saved[MapStyleURL], server.MapStyleURL),

		ProductAnalytics:       On(saved[ProductAnalytics], false),
		ProductAnalyticsKey:    preferred(saved[ProductAnalyticsKey], ""),
		ProductAnalyticsRegion: preferred(saved[ProductAnalyticsRegion], regionAtFirst),
		PrivacyNoticeURL:       preferred(saved[PrivacyNoticeURL], ""),
	}
}

// WritesToBuildings is the platform's switch for writing to a building's server, read from
// the database every time: no command may leave after it is turned off (SC-006). An error is
// no permission to write; a caller that deploys fails, rather than take a sign-in away.
func WritesToBuildings(ctx context.Context) (bool, error) {
	saved, err := db.Select[*string](ctx, `select value::text from public.platform_settings where key = ?`, BuildingWrites)
	if err != nil {
		return false, err
	}
	var value json.RawMessage
	if len(saved) > 0 && saved[0] != nil {
		value = json.RawMessage(*saved[0])
	}

	return On(value, settings.From(ctx).Server.BuildingWrites), nil
}

// Forget drops what this process kept, so that it uses a value it saved at once. Call it
// after the change is committed.
func Forget(ctx context.Context) {
	k := laravel.ServicesOf[Source](ctx).PlatformSettings()
	k.mu.Lock()
	defer k.mu.Unlock()
	k.saved, k.reading = nil, k.reading+1
}

// kept is the saved values by key, without those that follow the server.
func kept(ctx context.Context) (map[string]json.RawMessage, error) {
	k := laravel.ServicesOf[Source](ctx).PlatformSettings()
	now := date.Now(ctx)
	k.mu.Lock()
	saved, age, reading := k.saved, now.Sub(k.at), k.reading
	k.mu.Unlock()
	// A clock that was set back makes the age negative.
	if saved != nil && age >= 0 && age < keptFor {
		return saved, nil
	}

	// Read without the lock: one request could hold the last database connection while it
	// waits for another that holds the lock and waits for a connection.
	rows, err := db.Select[struct{ Key, Value string }](ctx, `select key, value::text as value from public.platform_settings where value is not null`)
	if err != nil {
		return nil, err
	}
	saved = make(map[string]json.RawMessage, len(rows))
	for _, row := range rows {
		saved[row.Key] = json.RawMessage(row.Value)
	}
	// A transaction can see its own change, and roll it back.
	if !db.InTransaction(ctx) {
		k.mu.Lock()
		if k.reading == reading {
			k.saved, k.at = saved, now
		}
		k.mu.Unlock()
	}

	return saved, nil
}

// ServerValues are the server's values of the settings an administrator can change, by key:
// true or false for a switch, text or a list of texts for the others. Product analytics has
// fixed ones.
func ServerValues(ctx context.Context) map[string]any {
	server := settings.From(ctx).Server

	return map[string]any{Agents: server.Agents, PartnerConnections: server.Partners, SignInApps: server.SignInApps,
		Assistant: server.Assistant, AssistantHelp: server.AssistantHelp, BuildingWrites: server.BuildingWrites,
		PlatformName: server.PlatformName, PlatformURL: server.PlatformSite, AgentRedirectDomains: server.AgentRedirectDomains,
		MapStyleURL:      server.MapStyleURL,
		ProductAnalytics: false, ProductAnalyticsKey: "", ProductAnalyticsRegion: regionAtFirst, PrivacyNoticeURL: ""}
}

// InEffect is a setting's value by the rules of its kind, which is the server value's.
func InEffect(saved json.RawMessage, server any) any {
	switch server := server.(type) {
	case bool:
		return On(saved, server)
	case string:
		return preferred(saved, server)
	case []string:
		return preferred(saved, server)
	}

	return server
}

// On is a switch's value: the saved one, else the server's. One saved as anything but true
// or false is off.
func On(saved json.RawMessage, server bool) bool {
	if saved == nil {
		return server
	}

	return string(saved) == "true"
}

// preferred is another setting's value: the saved one, else the server's, also where the
// saved one is of another kind.
func preferred[T any](saved json.RawMessage, server T) T {
	var value T
	if saved == nil || json.Unmarshal(saved, &value) != nil {
		return server
	}

	return value
}
