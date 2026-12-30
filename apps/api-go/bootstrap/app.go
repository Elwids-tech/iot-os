package bootstrap

import (
	"app/domain/adapters"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/mail"
	fw "go.laravel.com/middleware"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/commands"
	"app/database/migrations"
	"app/database/schema"
	"app/domain/assistant"
	"app/domain/authentication"
	"app/domain/billing"
	"app/domain/branding"
	"app/domain/devices"
	"app/domain/geospatial"
	"app/domain/moves"
	"app/domain/reports"
	"app/domain/tickets"
	"app/routes"
	"app/services"
	"app/support/api"
	"app/support/build"
	"app/support/conformance"
	"app/support/input"
	"app/support/operations"
	"app/support/smtp"
	"app/support/stateful"
)

func Options() laravel.Options {
	// The proxies whose X-Forwarded-* headers are believed, as the PHP application's
	// TrustDeploymentProxies. The framework reads no setting for them. Without it every
	// caller of a deployment has the proxy's address, so all share one sign-in limit.
	var proxies []string

	return laravel.Options{
		Configure: func(cfg *config.Config, env *config.Env) {
			configure(cfg, env)
			proxies = trustedProxies(env.String("TRUSTED_PROXIES", ""))
		},
		Routes: laravel.Routes{
			Web:  routes.Web,
			API:  routes.API,
			Bare: routes.Bare,
		},
		Middleware: func(m *laravel.Middleware, cfg *config.Config) {
			middleware(m, cfg)
			m.Proxies = proxies
		},
		Users: []laravel.UserProvider{laravel.Users[authentication.User](authentication.Users{})},

		Drivers:    []db.Driver{postgres.Driver},
		Migrations: migrations.All,
		Schema:     schema.Dumps,

		Commands: commands.All,
		Jobs:     []any{devices.DeliverAlertEmail{}, devices.DeliverAlertPush{}, devices.DeliverPushSummary{}, billing.DeliverBillingEmail{}, billing.ChargeInvoice{}, tickets.DeliverTicketEmail{}, devices.DeliverNotificationEmail{}, assistant.RunAssistant{}, adapters.SyncWebhookRoute{}, adapters.DeployAdapter{}, adapters.ActivateSources{}, adapters.FollowWriteSwitches{}, devices.OnboardDiscoveredSources{}, devices.MigrateProfileDevices{}, moves.ContinueDeviceMove{}, geospatial.AskGeofenceActivation{}, reports.Calculate{}, reports.Tell{}, reports.Deliver{}, reports.SendItself{}},
		Schedule: commands.Schedule,
		Ticks:    []laravel.Tick{build.Tick, operations.Tick},

		Services: laravel.BuildServices(services.New),

		// The PHP application's `smtp` mailer, with its settings (research R14).
		Mailers: map[string]mail.Transport{"smtp": &smtp.Transport{}},
	}
}

// trustedProxies are the addresses and networks of TRUSTED_PROXIES, separated by commas.
func trustedProxies(listed string) []string {
	return strings.FieldsFunc(listed, func(r rune) bool { return r == ',' || r == ' ' })
}

func middleware(m *laravel.Middleware, cfg *config.Config) {
	// A write is finished even when its sender left, so that is outermost. The mark goes
	// on every response; the default Cache-Control goes on whatever chose none. The gate
	// sits inside the CORS middleware, so a browser can read the not-available response.
	m.Global.Prepend(api.FinishWrites{}, conformance.Mark{}, operations.RequestLog{}, api.CacheControl{}, api.Errors{})
	replace(&m.Global, fw.HandleCORS{}, api.CORS{})
	// Any host is answered, as on PHP. The proxy in front decides which names reach the
	// API: its own, portal addresses and customers' domains. The runtime, adapters and
	// health checks call it by its name on the private network. The framework checks only
	// outside development, so a development stack never showed the difference.
	replace(&m.Global, fw.TrustHosts{}, fw.TrustHosts{Hosts: []string{"*"}})
	// Laravel's ValidatePostSize comes right after its CORS middleware.
	after(&m.Global, api.CORS{}, api.PostSize{})
	// The address a request came from is found before anything reads it, and every
	// cookie leaves through it (the PHP application's ApplyPortalAddress).
	m.Global.Append(conformance.Gate{}, branding.ApplyAddress{}, routes.WellFormed{})

	// Routes that always have a session sign the person in from it.
	m.Web.Append(auth.Session[authentication.User]{})
	stateful.Web = slices.Clone(m.Web)

	// An API request has a session only when it comes from one of the application's own
	// pages; then it runs the session stack too, and a signed-in person's answers are
	// kept out of the browser's cache. A browser kept signed in is signed back in first.
	// A session works only at the address it was started at.
	session := append(slices.Clone(m.Web), authentication.ResumeKept{}, authentication.SessionBelongs{}, api.NoStore{SignedIn: authentication.SignedIn})
	m.API.Append(input.UnreadUploads{}, api.BrokenJSON{}, stateful.Frontend{Stack: session})
}

// The PHP migrations own the schema `public`. This application's own tables (its
// sessions, queue, cache and migration records) live in `api_go`, which comes first on
// the search path so their unqualified names resolve there (spec 041, research R6).
//
// The session cookie has the PHP application's name (`SESSION_COOKIE`, else the slug
// of `APP_NAME` and `-session`), so a browser holds one session cookie whichever build
// set it; the other build finds no session under it and starts a new one.
func configure(cfg *config.Config, env *config.Env) {
	cfg.Database.Init = []string{"set search_path to api_go, public"}
	cfg.Session.Cookie = env.String("SESSION_COOKIE", str.Slug(cfg.App.Name)+"-session")
	// The framework puts the session's domain on every cookie that names none, and a
	// custom domain's cookies must name none (spec 036, research R6). So it is given no
	// domain, and branding.ApplyAddress adds SESSION_DOMAIN wherever it belongs.
	cfg.Session.Domain = ""
	// Every container of this build reads and writes the same cache table, `api_go.cache`,
	// which is this application's alone. The framework's default prefix follows `APP_NAME`,
	// which the workers' containers do not set, so a lock or a batch's results kept by a
	// worker would be under a key the API never reads.
	cfg.Cache.Prefix = env.String("CACHE_PREFIX", "api_")
	// The PHP application serves no disk at /storage but the local one's signed URLs
	// (`storage.local`, routes/storage.go): the public disk is not mounted there.
	if public, isLocal := cfg.Filesystems.Disks["public"].(config.LocalDisk); isLocal {
		public.Mount = ""
		cfg.Filesystems.Disks["public"] = public
	}
}

// replace puts a middleware of ours where one of the framework's stands.
// after puts ours right after a middleware already in the stack.
func after(stack *web.Stack, there, ours web.Middleware) {
	position := slices.Index(stack.Names(), (&web.Stack{there}).Names()[0])
	if position < 0 {
		panic("the middleware stack has no " + (&web.Stack{there}).Names()[0])
	}
	*stack = slices.Insert(*stack, position+1, web.Middleware(ours))
}

func replace(stack *web.Stack, theirs, ours web.Middleware) {
	position := slices.Index(stack.Names(), (&web.Stack{theirs}).Names()[0])
	if position < 0 {
		panic("the framework's middleware stack has no " + (&web.Stack{theirs}).Names()[0])
	}
	(*stack)[position] = ours
}
