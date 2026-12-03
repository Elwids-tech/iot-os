package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"
)

// API registers the operations this build serves, under /api. None is ported yet: the
// gate answers every operation of the contract before a route is looked for.
func API(route *routing.Router, cfg *config.Config) {}
