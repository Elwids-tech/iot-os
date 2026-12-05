package services

import (
	"context"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	"app/support/settings"
)

type Services struct {
	settings.Settings
}

func New(env *config.Env, app *laravel.App) Services {
	return Services{Settings: settings.Read(env)}
}

func From(ctx context.Context) *Services {
	return laravel.ServicesOf[*Services](ctx)
}
