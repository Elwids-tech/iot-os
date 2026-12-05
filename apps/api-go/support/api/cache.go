package api

import (
	"strings"

	"go.laravel.com/web"
)

// CacheControl gives every response the header the PHP application's responses carry
// when nothing chose one: `no-cache, private`.
type CacheControl struct{}

func (CacheControl) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if res.Header.Get("Cache-Control") == "" {
		res.Header.Set("Cache-Control", "no-cache, private")
	}

	return res
}

// NoStore keeps a signed-in person's responses out of the browser's HTTP cache, so
// nothing of an organization's stays on a shared phone after sign-out (spec 033,
// SC-005). A response that chose its own lifetime keeps it. SignedIn says whether
// someone is signed in when the response is ready: after sign-in yes, after sign-out
// no.
type NoStore struct {
	SignedIn func(r *web.Request) bool
}

func (m NoStore) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	if m.SignedIn(r) && !strings.Contains(res.Header.Get("Cache-Control"), "max-age") {
		res.Header.Set("Cache-Control", "no-store, private")
	}

	return res
}
