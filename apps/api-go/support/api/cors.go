package api

import (
	"net/http"
	"time"

	"go.laravel.com/middleware"
	"go.laravel.com/web"

	"app/support/platformsettings"
	"app/support/settings"
)

// CORS tells a browser which pages on other origins may call the API, as the PHP
// application's config/cors.php does: the portal and the admin app are on origins of
// their own and send the session cookie, so they are named one by one and never
// answered with `*`, which a browser refuses for a request with cookies.
//
// It stands in the framework's own HandleCORS's place, whose zero value opens /api to
// every origin.
type CORS struct{}

func (CORS) Handle(r *web.Request, next web.Next) *web.Response {
	app := settings.From(r)

	// An application that signs people in may run on any page (spec 052). These read no
	// cookie, so any origin may call them, and none with credentials. The path comes first:
	// any other request, a health check too, is answered without asking the database.
	if open := []string{".well-known/openid-configuration", "oauth/jwks", "oauth/token", "oauth/userinfo"}; r.Is(open...) && platformsettings.Effective(r).SignInApps {
		return middleware.HandleCORS{Paths: open, AllowedOrigins: []string{"*"}, ExposedHeaders: []string{"WWW-Authenticate"}}.Handle(r, next)
	}

	origins := app.AllowedOrigins
	if len(origins)+len(app.AllowedOriginPatterns) == 0 {
		// Nothing listed means nobody, where the framework would read it as everybody.
		origins = []string{"https://nobody.invalid"}
	}

	paths := []string{"api/*", "sanctum/csrf-cookie"}
	res := middleware.HandleCORS{
		Paths:                 paths,
		AllowedOrigins:        origins,
		AllowedOriginPatterns: app.AllowedOriginPatterns,
		AllowCredentials:      true,
		// PHP's `max_age` of 0: the browser is told not to keep the answer to a
		// preflight, which this spells as a negative age.
		MaxAge: -time.Second,
	}.Handle(r, next)

	// A preflight from an origin that is not allowed: PHP's answer varies by the two
	// headers it read, the framework's by a third it did not need.
	preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
	if preflight && r.Is(paths...) && res.Header.Get("Access-Control-Allow-Origin") == "" {
		res.Header["Vary"] = []string{"Origin, Access-Control-Request-Method"}
	}

	return res
}
