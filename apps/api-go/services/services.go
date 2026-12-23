package services

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/web"

	"app/support/settings"
)

type Services struct {
	settings.Settings
	// Routes are the application's routes, which deployment:probe is asked about.
	Routes func() []web.Route
}

func New(env *config.Env, app *laravel.App) Services {
	return Services{Settings: settings.Read(env), Routes: app.Routes}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
