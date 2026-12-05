package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Web registers the routes that always have a session.
func Web(route *routing.Router, cfg *config.Config) {
	// What the portal and the admin app ask for before they sign in: the session and
	// the anti-forgery cookie, which the session middleware sets on the way out
	// (Laravel Sanctum's route in the PHP application).
	route.Get("/sanctum/csrf-cookie", func(r *web.Request) *web.Response { return web.NoContent() })
}
