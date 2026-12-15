package api

import (
	"context"
	"net/http"

	"go.laravel.com/web"
)

// FinishWrites lets a request that changes something run to its end when whoever sent it
// leaves: a page reloaded, a tab closed, a phone that lost its network. PHP works on
// until it has an answer; Go cancels the request's context at once, which would stop an
// action between its steps, the row saved and the broker never told. Reads still stop,
// since nobody waits for them.
type FinishWrites struct{}

func (FinishWrites) Handle(r *web.Request, next web.Next) *web.Response {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return next(r)
	}

	return next(r.WithContext(context.WithoutCancel(r.Context())))
}
