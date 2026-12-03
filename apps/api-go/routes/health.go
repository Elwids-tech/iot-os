package routes

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/support/build"
	"app/support/conformance"
)

// Health registers the probes, which need no session and no sign-in.
func Health(route *routing.Router, cfg *config.Config) {
	route.Get("/up", up)
	route.Get("/health/build", buildInformation)
}

// up is the liveness probe the stack's health check reads. It fails on a database the
// PHP application owns, as the PHP application's fails on one this application owns.
func up(r *web.Request) *web.Response {
	if owner := build.Probe(r); owner != "" {
		return web.Text(build.Refusal(owner)).WithStatus(http.StatusInternalServerError)
	}

	return web.Text("up")
}

// buildInformation says which application answers and whether it owns the database
// (contract api.build.v1): 503 while the PHP application owns it.
func buildInformation(r *web.Request) *web.Response {
	owner, err := build.Owner(r)
	if err != nil {
		return web.Fail(err)
	}
	status := http.StatusOK
	if owner != build.Implementation {
		status = http.StatusServiceUnavailable
	}

	return web.JSON(build.Inform(owner, conformance.OpenCount())).
		WithStatus(status).
		WithHeader("Cache-Control", "no-store")
}
