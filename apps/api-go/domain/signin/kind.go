// Package signin lets other applications sign people in with their account here
// (spec 052, ADR-079): an application learns who the person is, and nothing it is given
// opens anything on the platform. The OAuth server itself is domain/agents.
package signin

import (
	"context"

	"go.laravel.com/db"
)

// Kind is what an OAuth client is for. Every client is exactly one.
type Kind string

const (
	// Agent is an AI agent's client, which registered itself (ADR-018).
	Agent Kind = "agent"
	// Partner is an integration application's client, which acts for a person (ADR-033).
	Partner Kind = "partner"
	// Application is a sign-in application's client, which only learns who the person is.
	Application Kind = "sign_in"
)

// KindOf says what a client is for, by who points at it. A client nobody points at is an
// agent's, so whatever makes a client of another kind points at it in the same
// transaction.
func KindOf(ctx context.Context, client string) (Kind, error) {
	return db.SelectOne[Kind](ctx, `select case
		when exists (select 1 from public.sign_in_applications where oauth_client_id = ?) then 'sign_in'
		when exists (select 1 from public.integration_applications where oauth_client_id = ?) then 'partner'
		else 'agent' end`, client, client)
}
