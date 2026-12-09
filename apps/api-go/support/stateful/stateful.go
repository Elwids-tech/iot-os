// Package stateful gives a session to requests from the application's own pages and
// to no other, as Laravel Sanctum does for the PHP application: the portal and the
// admin app sign in with a cookie, and a script that names no page of ours gets no
// session at all (spec 041, research R12).
package stateful

import (
	"context"
	"regexp"
	"strings"

	"go.laravel.com/web"

	"app/support/settings"
)

type marked struct{}

// Is reports whether the request came from one of the application's own pages, and so
// has a session.
func Is(ctx context.Context) bool {
	is, _ := ctx.Value(marked{}).(bool)

	return is
}

// Frontend runs Stack around a request from one of the application's own pages:
// cookie encryption, the session, the anti-forgery check and the session's sign-in.
// Any other request goes on without them.
type Frontend struct {
	Stack web.Stack
}

func (m Frontend) Handle(r *web.Request, next web.Next) *web.Response {
	if !FromFrontend(r.Header.Get("Referer"), r.Header.Get("Origin"), settings.From(r).Stateful) {
		return next(r)
	}

	return run(r, m.Stack, next)
}

// Web is the application's `web` middleware stack as the bootstrap builds it, for a
// route that runs middleware of its own before the session starts.
var Web web.Stack

// Session runs the `web` stack on every request: a route of the PHP application's
// `web` group that checks something first, with no session, and then has one.
type Session struct{}

func (Session) Handle(r *web.Request, next web.Next) *web.Response {
	return run(r, Web, next)
}

func run(r *web.Request, stack web.Stack, next web.Next) *web.Response {
	// Marked before the stack runs, so its own middleware can tell too.
	r = r.WithContext(context.WithValue(r.Context(), marked{}, true))
	handler := web.Next(next)
	for i := len(stack) - 1; i >= 0; i-- {
		middleware, inner := stack[i], handler
		handler = func(r *web.Request) *web.Response { return middleware.Handle(r, inner) }
	}

	return handler(r)
}

// FromFrontend is Sanctum's test: the page the request names, in Referer or else in
// Origin, is on one of the stateful hosts. A host may carry `*`.
func FromFrontend(referer, origin string, hosts []string) bool {
	page := referer
	if page == "" {
		page = origin
	}
	if page == "" {
		return false
	}
	page = strings.Replace(page, "https://", "", 1)
	page = strings.Replace(page, "http://", "", 1)
	if !strings.HasSuffix(page, "/") {
		page += "/"
	}

	for _, host := range hosts {
		if host = strings.TrimSpace(host); host != "" && matches(host+"/*", page) {
			return true
		}
	}

	return false
}

// matches is Laravel's `Str::is`: `*` stands for any run of characters.
func matches(pattern, value string) bool {
	if pattern == value {
		return true
	}
	quoted := strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, ".*")
	matched, err := regexp.MatchString(`(?s)\A`+quoted+`\z`, value)

	return err == nil && matched
}
