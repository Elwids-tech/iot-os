// Package settings reads the deployment's switches, by the names and the rules the
// PHP application reads them with, so one environment means the same to both builds.
package settings

import (
	"cmp"
	"context"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"app/support/passport"
	"app/support/stripe"
	"app/support/webpush"
)

// Settings is what the application reads from the environment beyond the framework's
// own configuration.
type Settings struct {
	// Stateful lists the hosts whose pages are the application's own: a request that
	// names one in Referer or Origin gets a session (Sanctum's `stateful`).
	Stateful []string
	// Server are the values of the platform's features where none was saved in the admin app.
	Server Server
	// Adapters is whether the deployment runs device adapters (IOT_ADAPTERS_ENABLED); an
	// organization's clients hide the feature when it does not.
	Adapters bool
	// ProductAnalyticsHost is where product analytics is sent instead of PostHog
	// (IOT_PRODUCT_ANALYTICS_HOST), for the local stack and tests; empty everywhere else.
	ProductAnalyticsHost string
	// PlatformRanges are the platform's own networks, which no organization's
	// connections may reach (IOT_ADAPTER_PLATFORM_RANGES, spec 038).
	PlatformRanges []string
	// AdapterPortBase and AdapterPortLimit bound the ports tenant MQTT endpoints listen
	// on (IOT_ADAPTER_PORT_BASE, IOT_ADAPTER_PORT_LIMIT).
	AdapterPortBase, AdapterPortLimit int
	// AdapterManagerURL and AdapterManagerToken reach the adapter manager, which runs
	// each organization's adapters (`adapters.manager_url`, `adapters.manager_token`).
	// With no token it is not configured.
	AdapterManagerURL, AdapterManagerToken string
	// AdapterQueueConnection is the queue connection adapter jobs go on
	// (`adapters.queue_connection`).
	AdapterQueueConnection string
	// DeviceQueueConnection is the queue connection device jobs such as a bulk
	// onboarding run go on (`devices.queue_connection`).
	DeviceQueueConnection string
	// SessionDomain is the domain the session's cookies are for (SESSION_DOMAIN), or
	// none for the host alone. The framework is given none: branding.ApplyAddress puts
	// it on each cookie, except at an address that is a site of its own.
	SessionDomain string
	// Passkeys can be a second step only where a browser offers them.
	PasskeyRelyingParty string
	PasskeyOrigins      []string
	// PasskeyUserHandleSecret derives the handle a passkey knows its person by
	// (PASSKEYS_USER_HANDLE_SECRET, or APP_KEY as it is written).
	PasskeyUserHandleSecret string
	// Portal addresses (spec 036): on only with a domain to claim names under.
	AddressesEnabled bool
	AddressesDomain  string
	// AddressesAskToken is what the proxy asking whether a host is in use must send
	// (`branding.ask_token`, PORTAL_ADDRESSES_TOKEN).
	AddressesAskToken string
	// Access requests from the public site (`access_requests`): the address each is
	// mailed to (ACCESS_REQUEST_EMAIL; none, and the form is not there) and where a
	// browser goes back to after posting it (ACCESS_REQUEST_RETURN_URL).
	AccessRequestTo, AccessRequestReturn string
	// SigningKeys sign and check signed URLs as Laravel's URL generator does: APP_KEY as
	// it is written, then APP_PREVIOUS_KEYS.
	SigningKeys []string
	// Locale is `app.locale` (APP_LOCALE).
	Locale string
	// AddressesDNSCheck looks a custom domain's CNAME record up; off only in
	// development, where a made-up domain has no DNS (PORTAL_ADDRESSES_DNS_CHECK).
	AddressesDNSCheck bool
	// CertificateProbe is where a serving domain's certificate is read, `host:port` of
	// the deployment's proxy; empty reads nothing (PORTAL_ADDRESSES_CERTIFICATE_PROBE).
	CertificateProbe string
	// SameOriginNames: a name's portal calls the API on the name itself, through the
	// portal's proxy; development only (PORTAL_ADDRESSES_SAME_ORIGIN).
	SameOriginNames bool
	// AppEnv is APP_ENV; StagingDemo and RecoveryMode are config/deployment.php's
	// `demo_enabled` (IOT_STAGING_DEMO_ENABLED) and `recovery_mode` (IOT_RECOVERY_MODE),
	// which the deployment and fixture commands check.
	AppEnv                    string
	StagingDemo, RecoveryMode bool
	// Environment is what a portal address's runtime-config.js calls the deployment
	// (DEPLOY_ENVIRONMENT).
	Environment string
	// AllowedOrigins and AllowedOriginPatterns are the pages on other origins that may
	// call the API from a browser, with cookies (CORS_ALLOWED_ORIGINS).
	AllowedOrigins        []string
	AllowedOriginPatterns []*regexp.Regexp
	// RuntimeURL and RuntimeToken reach the device runtime's internal API
	// (DEVICE_RUNTIME_URL, DEVICE_RUNTIME_TOKEN). With no token it is not configured.
	RuntimeURL   string
	RuntimeToken string
	// WritesPerSecond and WriteBurst are how fast one OPC UA connection writes to its
	// server (IOT_OPCUA_WRITES_PER_SECOND, IOT_OPCUA_WRITE_BURST, spec 040), as written.
	WritesPerSecond, WriteBurst int
	// OPCUAConnections is how many OPC UA connections an organization may save
	// (IOT_OPCUA_MAX_CONNECTIONS, spec 038).
	OPCUAConnections int
	// OPCUAPoints is how many points an organization's running OPC UA data sources may
	// read (IOT_OPCUA_MAX_POINTS, spec 038 FR-037).
	OPCUAPoints int
	// WebhookPublicURL is the public address of the webhook receiver
	// (IOT_WEBHOOK_PUBLIC_URL, ADR-022); with none, adapters take no webhooks.
	WebhookPublicURL string
	// ReceiverToken is what the webhook receiver signs its reports with
	// (IOT_WEBHOOK_RECEIVER_TOKEN). With none it reports to nobody.
	ReceiverToken string
	// WebhookHosts are the hosts an application's webhook may name
	// (IOT_WEBHOOK_ALLOWED_HOSTS, comma separated).
	WebhookHosts []string
	// WebhookLocalSink lets a webhook name the local verification sink, in a local or
	// testing environment only (IOT_WEBHOOK_LOCAL_SINK_ENABLED).
	WebhookLocalSink bool
	// StreamLifetime is how long an application's telemetry stream stays open
	// (IOT_STREAM_LIFETIME_SECONDS); StreamsMaxOpen, StreamsPerApplication and
	// StreamsPerOrganization are the open streams allowed (IOT_STREAMS_MAX_OPEN,
	// IOT_STREAMS_PER_APPLICATION, IOT_STREAMS_PER_ORGANIZATION).
	StreamLifetime                                                time.Duration
	StreamsMaxOpen, StreamsPerApplication, StreamsPerOrganization int
	// BrokerURL is where the runtime reaches the MQTT broker (`devices.broker_url`).
	BrokerURL string
	// AdapterPrivateEndpoints lets data sources reach private addresses
	// (IOT_ADAPTER_ALLOW_PRIVATE_BROKERS, `adapters.allow_private_endpoints`).
	AdapterPrivateEndpoints bool
	// FirmwarePath holds firmware/sdk and firmware/starters (IOT_FIRMWARE_PATH,
	// `firmware.path`): the repository's checkout locally, /var/firmware in images.
	// ContractsPath is the repository's contracts/ likewise (IOT_CONTRACTS_PATH,
	// `devices.contracts_path`).
	FirmwarePath, ContractsPath string
	// BrokerAdminURL and BrokerAdminToken reach broker-admin, which gives a gateway its
	// broker access (DEVICE_BROKER_ADMIN_URL, DEVICE_BROKER_ADMIN_TOKEN). BrokerPublicURL
	// and CAFile are the MQTT TLS endpoint and CA devices connect with
	// (DEVICE_MQTT_PUBLIC_URL, DEVICE_MQTT_CA_FILE).
	BrokerAdminURL, BrokerAdminToken, BrokerPublicURL, CAFile string
	// Portal is the platform's portal, links in mail start with it (FRONTEND_URL).
	Portal string
	// Admin is the platform team's admin app, as written (ADMIN_FRONTEND_URL,
	// `app.admin_url`): the support team's ticket links start with it.
	Admin string
	// AppName and AppURL are what mail shows of the application (APP_NAME, APP_URL).
	AppName, AppURL string
	// MailFrom is the address every mail is sent from (MAIL_FROM_ADDRESS); a brand
	// changes only the name beside it.
	MailFrom string
	// Push is on while the deployment has its VAPID key pair (WEBPUSH_VAPID_PUBLIC_KEY
	// and WEBPUSH_VAPID_PRIVATE_KEY, the PHP WebPush::enabled).
	Push bool
	// VAPID is that pair and the contact push services may reach (WEBPUSH_VAPID_SUBJECT,
	// else APP_URL), which pushes are signed with.
	VAPID webpush.VAPID
	// Operations: a worker beats in `operation_heartbeats` under its name while
	// IOT_OPS_ENABLED is on and IOT_WORKER_NAME names it (the PHP Operations::heartbeat).
	OpsEnabled bool
	WorkerName string
	// AgentActivityDays is how long an agent's activity is kept (IOT_AGENTS_ACTIVITY_DAYS,
	// config/agents.php activity_days).
	AgentActivityDays int
	// MetricsToken is the bearer the operations metrics ask for, 32 characters or more
	// (IOT_METRICS_TOKEN); ExpectedWorkers are the workers whose heartbeats they report
	// (IOT_OPS_WORKERS, among the known ones) and ExpectedSimulators the simulated
	// devices the deployment runs (IOT_OPS_EXPECTED_SIMULATORS).
	MetricsToken       string
	ExpectedWorkers    []string
	ExpectedSimulators int
	// IngestToken is the bearer Alertmanager and the host watchdog send with what they
	// report (NOTIFICATION_INGEST_TOKEN), and OperatorEmail the super administrator
	// their emails go to (NOTIFICATION_OPERATOR_EMAIL, else ALERT_EMAIL).
	IngestToken   string
	OperatorEmail string
	// PassportPublicKey checks the signature of a person's token that a partner
	// application sends (PASSPORT_PUBLIC_KEY, ADR-033). Empty: no such token is valid.
	PassportPublicKey string
	// PassportPrivateKey signs the access tokens this build issues (PASSPORT_PRIVATE_KEY).
	// Empty: no token can be issued.
	PassportPrivateKey string
	// AppKey is the application's key as its encrypter holds it, which seals OAuth
	// codes and refresh tokens (APP_KEY).
	AppKey []byte
	// Billing is config/billing.php and Stripe's keys (config/cashier.php).
	Billing Billing
	// Assistant is config/assistant.php and the providers of config/ai.php.
	Assistant Assistant
}

// Server is what the server's environment says of the platform's features that a super
// administrator can set in the admin app (spec 049, ADR-075). Only the package
// support/platformsettings reads it: everything else asks that package for the value in
// effect, or what an administrator saved would be ignored.
type Server struct {
	// Agents and Partners are the switches for AI agents and for partner applications
	// (IOT_AGENTS_ENABLED, IOT_PARTNER_CONNECTIONS_ENABLED).
	Agents, Partners bool
	// SignInApps is the switch for other applications signing people in with their account
	// here (IOT_SIGN_IN_APPLICATIONS_ENABLED, spec 052).
	SignInApps bool
	// Assistant and AssistantHelp are the switches for the assistant and for its answers
	// about the portal (IOT_ASSISTANT_ENABLED, IOT_HELP_AI_ENABLED).
	Assistant, AssistantHelp bool
	// BuildingWrites is the switch for writing to a building's server
	// (IOT_BUILDING_WRITES_ENABLED, spec 040).
	BuildingWrites bool
	// PlatformName is what the product is called where no brand is in effect
	// (PLATFORM_NAME).
	PlatformName string
	// PlatformSite is the platform's own site, which the Powered by line links to
	// (PLATFORM_URL): a web address, or empty where the deployment names none.
	PlatformSite string
	// AgentRedirectDomains are the return addresses an agent may register, as URL
	// prefixes, or `*` for any (IOT_AGENTS_REDIRECT_DOMAINS).
	AgentRedirectDomains []string
	// MapStyleURL is the map's style, empty for the built-in one (PUBLIC_MAP_STYLE_URL).
	MapStyleURL string
}

// Assistant is what the AI assistant reads from the environment (spec 010): the
// defaults the admin page's saved settings override.
type Assistant struct {
	// Provider is IOT_ASSISTANT_PROVIDER; Model is IOT_ASSISTANT_MODEL, empty for the
	// provider's default.
	Provider, Model string
	// DailyBudget and RunBudget are the spend limits in USD (IOT_ASSISTANT_DAILY_BUDGET_USD,
	// IOT_ASSISTANT_RUN_BUDGET_USD).
	DailyBudget, RunBudget float64
	// Providers are config/ai.php's providers the assistant may use, by name.
	Providers map[string]AIProvider
}

// AIProvider is one provider of config/ai.php.
type AIProvider struct {
	// Key is the environment's API key, empty for none (OPENAI_API_KEY, ANTHROPIC_API_KEY).
	Key string
	// URL is the API's address, without the slash at its end (OPENAI_URL, ANTHROPIC_URL).
	URL string
	// Config is the provider's configuration as PHP's json_encode writes it with the
	// key in its place: Laravel AI names a provider it builds by its hash.
	Config []ConfigEntry
}

// ConfigEntry is one entry of a provider's configuration, in order.
type ConfigEntry struct {
	Name  string
	Value any
}

// Billing is what billing reads from the environment (specs 028 and 029).
type Billing struct {
	// Currency is the deployment's one currency, upper case (BILLING_CURRENCY).
	Currency string
	// StripeSecret and StripeWebhookSecret: card payments are on when both are set.
	StripeSecret, StripeWebhookSecret string
	// StripeWebhookTolerance is how many seconds old an event's signature may be
	// (STRIPE_WEBHOOK_TOLERANCE), and StripeURL is Stripe's API: another address only
	// where a test stands in for it (STRIPE_API_URL, which PHP has not).
	StripeWebhookTolerance int
	StripeURL              string
	// RetentionGraceDays is how long cleanup keeps the previous period after a billing
	// change shortens an organization's retention (BILLING_RETENTION_GRACE_DAYS).
	RetentionGraceDays int
	// DefaultSMS is the SMS allowance of an account no plan or override sets
	// (BILLING_DEFAULT_SMS_ALLOWANCE).
	DefaultSMS int
	// UsageStaleSeconds: an open month not reported for longer shows as stale.
	UsageStaleSeconds int
	// InvoiceDueDays after issue, InvoiceWaitDays after a month ends before an account
	// whose usage is not final is listed anyway, and CardMinimum, the least Stripe charges.
	InvoiceDueDays, InvoiceWaitDays, CardMinimum int
	// TwilioAccountSID and TwilioFrom: the deployment sends SMS when both are set
	// (TWILIO_ACCOUNT_SID, TWILIO_FROM).
	TwilioAccountSID, TwilioFrom string
}

// SMSAvailable is Usage::smsAvailable: owners and managers see SMS usage only when the
// deployment can send SMS.
func (b Billing) SMSAvailable() bool {
	return strings.TrimSpace(b.TwilioAccountSID) != "" && strings.TrimSpace(b.TwilioFrom) != ""
}

// PaymentsEnabled is Payments::enabled.
func (b Billing) PaymentsEnabled() bool {
	return strings.TrimSpace(b.StripeSecret) != "" && strings.TrimSpace(b.StripeWebhookSecret) != ""
}

// Source is how the settings reach a request: the application's services embed it.
type Source interface{ ApplicationSettings() *Settings }

func (s *Settings) ApplicationSettings() *Settings { return s }

// From returns the running application's settings, or the request's own where one
// set them with For.
func From(ctx context.Context) *Settings {
	if own, set := ctx.Value(forRequest{}).(*Settings); set {
		return own
	}

	return laravel.ServicesOf[Source](ctx).ApplicationSettings()
}

type forRequest struct{}

// For gives one request settings of its own, as the PHP application's `config([...])`
// does for the rest of a request: a portal address changes whose pages are the
// application's own and where passkeys belong (spec 036, research R6).
func For(ctx context.Context, change func(*Settings)) context.Context {
	own := *From(ctx)
	change(&own)

	return context.WithValue(ctx, forRequest{}, &own)
}

// Read builds the settings from the environment.
func Read(env *config.Env) Settings {
	frontend := env.String("FRONTEND_URL", "http://localhost:5173")
	origins := []string{frontend, env.String("ADMIN_FRONTEND_URL", "http://localhost:5174")}
	if listed := env.String("PASSKEYS_ALLOWED_ORIGINS", ""); listed != "" {
		origins = strings.Split(listed, ",")
	}
	for i, origin := range origins {
		origins[i] = strings.TrimRight(strings.TrimSpace(origin), "/")
	}
	origins = compact(origins)

	relyingParty := env.String("PASSKEYS_RP_ID", "")
	if relyingParty == "" {
		if parsed, err := url.Parse(frontend); err == nil {
			relyingParty = parsed.Hostname()
		}
	}

	domain := strings.ToLower(strings.Trim(env.String("PORTAL_ADDRESSES_DOMAIN", ""), " \t\n."))

	// config/cors.php: the origins listed, and every name under the portal addresses'
	// domain while those are on.
	allowed := compact(strings.Split(env.String("CORS_ALLOWED_ORIGINS",
		"http://localhost:5173,http://127.0.0.1:5173,http://localhost:5174,http://localhost:5175,http://127.0.0.1:5174,http://127.0.0.1:5175"), ","))
	var allowedPatterns []*regexp.Regexp
	if on(env.String("PORTAL_ADDRESSES", "off")) && domain != "" {
		allowedPatterns = append(allowedPatterns, regexp.MustCompile(`^https?://[a-z0-9-]+\.`+regexp.QuoteMeta(domain)+`(:\d+)?$`))
	}

	return Settings{
		Portal:   strings.TrimRight(frontend, "/"),
		Admin:    env.String("ADMIN_FRONTEND_URL", "http://localhost:5174"),
		AppName:  env.String("APP_NAME", "Laravel"),
		AppURL:   env.String("APP_URL", "http://localhost"),
		MailFrom: env.String("MAIL_FROM_ADDRESS", "hello@example.com"),
		Server: Server{
			Agents:         truthy(env.String("IOT_AGENTS_ENABLED", "")),
			Partners:       truthy(env.String("IOT_PARTNER_CONNECTIONS_ENABLED", "")),
			SignInApps:     truthy(env.String("IOT_SIGN_IN_APPLICATIONS_ENABLED", "")),
			Assistant:      truthy(env.String("IOT_ASSISTANT_ENABLED", "")),
			AssistantHelp:  truthy(env.String("IOT_HELP_AI_ENABLED", "")),
			BuildingWrites: truthy(env.String("IOT_BUILDING_WRITES_ENABLED", "")),
			// `env('PLATFORM_NAME') ?: 'IoT OS'`: an empty or "0" name is no name.
			PlatformName:         orDefault(phpEnv(env.String("PLATFORM_NAME", "")), "IoT OS"),
			PlatformSite:         webAddress(phpEnv(env.String("PLATFORM_URL", ""))),
			AgentRedirectDomains: compact(strings.Split(env.String("IOT_AGENTS_REDIRECT_DOMAINS", "*"), ",")),
			MapStyleURL:          phpEnv(env.String("PUBLIC_MAP_STYLE_URL", "")),
		},
		Push: env.String("WEBPUSH_VAPID_PUBLIC_KEY", "") != "" && env.String("WEBPUSH_VAPID_PRIVATE_KEY", "") != "",
		VAPID: webpush.VAPID{
			Public:  env.String("WEBPUSH_VAPID_PUBLIC_KEY", ""),
			Private: env.String("WEBPUSH_VAPID_PRIVATE_KEY", ""),
			Subject: cmp.Or(env.String("WEBPUSH_VAPID_SUBJECT", ""), env.String("APP_URL", "http://localhost")),
		},
		AllowedOrigins:         allowed,
		AllowedOriginPatterns:  allowedPatterns,
		Stateful:               stateful(env),
		SessionDomain:          env.String("SESSION_DOMAIN", ""),
		Adapters:               truthy(env.String("IOT_ADAPTERS_ENABLED", "")),
		ProductAnalyticsHost:   strings.TrimRight(env.String("IOT_PRODUCT_ANALYTICS_HOST", ""), "/"),
		WebhookPublicURL:       env.String("IOT_WEBHOOK_PUBLIC_URL", ""),
		WritesPerSecond:        phpInt(env.String("IOT_OPCUA_WRITES_PER_SECOND", "10")),
		WriteBurst:             phpInt(env.String("IOT_OPCUA_WRITE_BURST", "20")),
		OPCUAConnections:       phpInt(env.String("IOT_OPCUA_MAX_CONNECTIONS", "10")),
		OPCUAPoints:            phpInt(env.String("IOT_OPCUA_MAX_POINTS", "10000")),
		PlatformRanges:         nonEmpty(strings.Split(env.String("IOT_ADAPTER_PLATFORM_RANGES", ""), ",")),
		AdapterPortBase:        phpInt(env.String("IOT_ADAPTER_PORT_BASE", "19000")),
		AdapterPortLimit:       phpInt(env.String("IOT_ADAPTER_PORT_LIMIT", "19999")),
		AdapterManagerURL:      env.String("IOT_ADAPTER_MANAGER_URL", "http://adapter-manager:8090"),
		AdapterManagerToken:    env.String("IOT_ADAPTER_MANAGER_TOKEN", ""),
		AdapterQueueConnection: env.String("IOT_ADAPTER_QUEUE_CONNECTION", "database"),
		DeviceQueueConnection:  env.String("IOT_DEVICE_QUEUE_CONNECTION", "database"),
		PasskeyRelyingParty:    relyingParty,
		PasskeyOrigins:         origins,
		PasskeyUserHandleSecret: func() string {
			if secret := env.String("PASSKEYS_USER_HANDLE_SECRET", ""); secret != "" {
				return secret
			}

			return env.String("APP_KEY", "")
		}(),
		AddressesEnabled:  on(env.String("PORTAL_ADDRESSES", "off")) && domain != "",
		AddressesAskToken: env.String("PORTAL_ADDRESSES_TOKEN", ""),
		AccessRequestTo:   strings.TrimSpace(env.String("ACCESS_REQUEST_EMAIL", "")),
		Locale:            env.String("APP_LOCALE", "en"),
		SigningKeys: func() []string {
			keys := []string{env.String("APP_KEY", "")}
			for _, key := range strings.Split(env.String("APP_PREVIOUS_KEYS", ""), ",") {
				if key != "" {
					keys = append(keys, key)
				}
			}

			return keys
		}(),
		AccessRequestReturn: strings.TrimSpace(env.String("ACCESS_REQUEST_RETURN_URL", "")),
		AddressesDomain:     domain,
		AddressesDNSCheck:   !slices.Contains([]string{"off", "false", "0"}, strings.ToLower(env.String("PORTAL_ADDRESSES_DNS_CHECK", "on"))),
		CertificateProbe:    env.String("PORTAL_ADDRESSES_CERTIFICATE_PROBE", ""),
		SameOriginNames:     on(env.String("PORTAL_ADDRESSES_SAME_ORIGIN", "off")),
		AppEnv:              env.String("APP_ENV", "production"),
		StagingDemo:         truthy(env.String("IOT_STAGING_DEMO_ENABLED", "")),
		RecoveryMode:        truthy(env.String("IOT_RECOVERY_MODE", "")),
		Environment:         phpEnv(env.String("DEPLOY_ENVIRONMENT", "local")),
		RuntimeURL:          strings.TrimRight(env.String("DEVICE_RUNTIME_URL", "http://runtime:8081"), "/"),
		RuntimeToken:        runtimeToken(env.String("DEVICE_RUNTIME_TOKEN", "")),
		ReceiverToken:       env.String("IOT_WEBHOOK_RECEIVER_TOKEN", ""),
		WebhookHosts:        nonEmpty(trimmed(strings.Split(env.String("IOT_WEBHOOK_ALLOWED_HOSTS", ""), ","))),
		WebhookLocalSink: truthy(env.String("IOT_WEBHOOK_LOCAL_SINK_ENABLED", "")) &&
			slices.Contains([]string{"local", "testing"}, env.String("APP_ENV", "production")),
		StreamLifetime:         time.Duration(phpInt(env.String("IOT_STREAM_LIFETIME_SECONDS", "3600"))) * time.Second,
		StreamsMaxOpen:         phpInt(env.String("IOT_STREAMS_MAX_OPEN", "10")),
		StreamsPerApplication:  phpInt(env.String("IOT_STREAMS_PER_APPLICATION", "2")),
		StreamsPerOrganization: phpInt(env.String("IOT_STREAMS_PER_ORGANIZATION", "10")),
		BrokerURL:              env.String("DEVICE_MQTT_URL", "ssl://mqtt:8883"),
		FirmwarePath:           checkoutOr(env.String("IOT_FIRMWARE_PATH", ""), "firmware", "/var/firmware"),
		ContractsPath:          checkoutOr(env.String("IOT_CONTRACTS_PATH", ""), "contracts", "/var/contracts"),
		BrokerAdminURL:         env.String("DEVICE_BROKER_ADMIN_URL", "http://broker-admin:8082"),
		BrokerAdminToken:       env.String("DEVICE_BROKER_ADMIN_TOKEN", ""),
		BrokerPublicURL:        env.String("DEVICE_MQTT_PUBLIC_URL", "ssl://localhost:8883"),
		CAFile:                 env.String("DEVICE_MQTT_CA_FILE", "/certs/ca.crt"),
		OpsEnabled:             truthy(env.String("IOT_OPS_ENABLED", "")),
		WorkerName:             env.String("IOT_WORKER_NAME", ""),
		AgentActivityDays:      phpInt(env.String("IOT_AGENTS_ACTIVITY_DAYS", "90")),
		MetricsToken:           env.String("IOT_METRICS_TOKEN", ""),
		ExpectedWorkers: func() []string {
			named := strings.Split(env.String("IOT_OPS_WORKERS", "default,alerts,assistant,reports,webhooks,scheduler,automation"), ",")
			var workers []string
			for _, worker := range []string{"default", "alerts", "assistant", "reports", "webhooks", "scheduler", "automation"} {
				if slices.Contains(named, worker) {
					workers = append(workers, worker)
				}
			}

			return workers
		}(),
		ExpectedSimulators:      phpInt(env.String("IOT_OPS_EXPECTED_SIMULATORS", "0")),
		AdapterPrivateEndpoints: truthy(env.String("IOT_ADAPTER_ALLOW_PRIVATE_BROKERS", "")),
		IngestToken:             env.String("NOTIFICATION_INGEST_TOKEN", ""),
		OperatorEmail:           env.String("NOTIFICATION_OPERATOR_EMAIL", env.String("ALERT_EMAIL", "")),
		// Passport reads a key written on one line with `\n` for its line breaks too.
		PassportPublicKey:  strings.ReplaceAll(env.String("PASSPORT_PUBLIC_KEY", ""), `\n`, "\n"),
		PassportPrivateKey: strings.ReplaceAll(env.String("PASSPORT_PRIVATE_KEY", ""), `\n`, "\n"),
		AppKey:             passport.Key(env.String("APP_KEY", "")),
		Billing: Billing{
			Currency:               strings.ToUpper(env.String("BILLING_CURRENCY", "USD")),
			StripeSecret:           env.String("STRIPE_SECRET", ""),
			StripeWebhookSecret:    env.String("STRIPE_WEBHOOK_SECRET", ""),
			StripeWebhookTolerance: phpInt(env.String("STRIPE_WEBHOOK_TOLERANCE", "300")),
			StripeURL:              env.String("STRIPE_API_URL", stripe.DefaultURL),
			RetentionGraceDays:     phpInt(env.String("BILLING_RETENTION_GRACE_DAYS", "30")),
			DefaultSMS:             phpInt(env.String("BILLING_DEFAULT_SMS_ALLOWANCE", "0")),
			UsageStaleSeconds:      phpInt(env.String("BILLING_USAGE_REPORT_STALE_SECONDS", "300")),
			InvoiceDueDays:         phpInt(env.String("BILLING_INVOICE_DUE_DAYS", "14")),
			InvoiceWaitDays:        phpInt(env.String("BILLING_INVOICE_WAIT_DAYS", "3")),
			CardMinimum:            phpInt(env.String("BILLING_CARD_MINIMUM", "50")),
			TwilioAccountSID:       env.String("TWILIO_ACCOUNT_SID", ""),
			TwilioFrom:             env.String("TWILIO_FROM", ""),
		},
		Assistant: Assistant{
			Provider:    env.String("IOT_ASSISTANT_PROVIDER", "openai"),
			Model:       phpEnv(env.String("IOT_ASSISTANT_MODEL", "")),
			DailyBudget: phpFloat(env.String("IOT_ASSISTANT_DAILY_BUDGET_USD", "5")),
			RunBudget:   phpFloat(env.String("IOT_ASSISTANT_RUN_BUDGET_USD", "0.25")),
			Providers: map[string]AIProvider{
				"openai":    aiProvider(env, "openai", "OPENAI", "https://api.openai.com/v1", true),
				"anthropic": aiProvider(env, "anthropic", "ANTHROPIC", "https://api.anthropic.com/v1", false),
			},
		},
	}
}

// aiProvider is config/ai.php's entry for a provider: its driver, key and address,
// and OpenAI's `store` (OPENAI_STORE, false when unset).
func aiProvider(env *config.Env, driver, prefix, address string, store bool) AIProvider {
	key, keySet := env.Lookup(prefix + "_API_KEY")
	url := address
	if value, set := env.Lookup(prefix + "_URL"); set {
		url = value
	}
	entries := []ConfigEntry{{"driver", driver}, {"key", envValue(key, keySet)}, {"url", envValue(url, true)}}
	if store {
		value, set := env.Lookup("OPENAI_STORE")
		stored := any(false)
		if set {
			stored = envValue(value, true)
		}
		entries = append(entries, ConfigEntry{"store", stored})
	}

	return AIProvider{Key: phpEnv(key), URL: strings.TrimRight(url, "/"), Config: entries}
}

// envValue is Laravel's env() of a variable: the words for true, false, empty and
// null are those values, and an unset variable is null.
func envValue(value string, set bool) any {
	if !set {
		return nil
	}
	switch strings.ToLower(value) {
	case "true", "(true)":
		return true
	case "false", "(false)":
		return false
	case "empty", "(empty)":
		return ""
	case "null", "(null)":
		return nil
	}

	return value
}

// phpEnv is a variable PHP reads as text: the words for null and empty are nothing.
func phpEnv(value string) string {
	switch strings.ToLower(value) {
	case "null", "(null)", "empty", "(empty)", "false", "(false)":
		return ""
	}

	return value
}

// phpFloat is PHP's (float) cast of text: its leading number, else 0.
func phpFloat(text string) float64 {
	text = strings.TrimLeft(text, " \t\n\r\v\f")
	number := floatPrefix.FindString(text)
	value, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return 0
	}

	return value
}

var floatPrefix = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?`)

// trimmed is each value without the spaces around it.
func trimmed(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, strings.TrimSpace(value))
	}

	return out
}

// runtimeToken is PHP's `env('DEVICE_RUNTIME_TOKEN')` where the PHP application asks
// whether it is set: the words for false, empty and null are no token.
func runtimeToken(value string) string {
	if !truthy(value) {
		return ""
	}

	return value
}

// stateful is SANCTUM_STATEFUL_DOMAINS, or the PHP application's default: the
// development hosts and the application's own.
func stateful(env *config.Env) []string {
	if listed := env.String("SANCTUM_STATEFUL_DOMAINS", ""); listed != "" {
		return compact(strings.Split(listed, ","))
	}
	hosts := []string{
		"localhost", "localhost:3000", "localhost:5173", "127.0.0.1:5173", "localhost:5174", "localhost:5175",
		"127.0.0.1", "127.0.0.1:5174", "127.0.0.1:5175", "127.0.0.1:8000", "::1",
	}
	if parsed, err := url.Parse(env.String("APP_URL", "http://localhost")); err == nil && parsed.Host != "" {
		hosts = append(hosts, parsed.Host)
	}

	return hosts
}

// truthy is PHP's `(bool) env(...)`: the words for true and false, then any text but
// "" and "0".
func truthy(value string) bool {
	switch strings.ToLower(value) {
	case "true", "(true)":
		return true
	case "false", "(false)", "empty", "(empty)", "null", "(null)", "", "0":
		return false
	}

	return true
}

// on is the PHP application's reading of an on/off switch.
func on(value string) bool {
	switch strings.ToLower(value) {
	case "on", "true", "1":
		return true
	}

	return false
}

func compact(values []string) []string {
	kept := values[:0]
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			kept = append(kept, value)
		}
	}

	return kept
}

// nonEmpty is PHP's array_filter over strings: the empty ones dropped, nothing trimmed.
func nonEmpty(values []string) []string {
	kept := []string{}
	for _, value := range values {
		if value != "" && value != "0" {
			kept = append(kept, value)
		}
	}

	return kept
}

// phpInt is PHP's (int) cast of text: its leading whole number, else 0.
func phpInt(text string) int {
	text = strings.TrimLeft(text, " \t\n\r\v\f")
	end := 0
	if end < len(text) && (text[end] == '-' || text[end] == '+') {
		end++
	}
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	value, err := strconv.Atoi(text[:end])
	if err != nil {
		return 0
	}

	return value
}

// orDefault is PHP's `?:`: text that is empty or "0" gives way to the fallback.
// aWebAddress is what PortalBootstrap::platformSite takes for a site.
var aWebAddress = regexp.MustCompile(`(?i)^https?://[^ \t\n\r\f\v/][^ \t\n\r\f\v]*\z`)

// webAddress is PortalBootstrap::platformSite: the value when it is an http or https
// address, else nothing.
func webAddress(value string) string {
	value = strings.Trim(value, " \t\n\r\f\v\x00")
	if !aWebAddress.MatchString(value) {
		return ""
	}

	return value
}

func orDefault(value, fallback string) string {
	if value == "" || value == "0" {
		return fallback
	}

	return value
}

// checkoutOr is `env(name, is_dir(base_path('../../<folder>')) ? ... : fallback)`: the
// variable when set, else the repository's folder beside apps/ when the application
// runs from a checkout, else the image's copy.
func checkoutOr(set, folder, fallback string) string {
	if set != "" {
		return set
	}
	if working, err := os.Getwd(); err == nil {
		inCheckout := filepath.Join(working, "..", "..", folder)
		if info, err := os.Stat(inCheckout); err == nil && info.IsDir() {
			return filepath.Clean(inCheckout)
		}
	}

	return fallback
}
