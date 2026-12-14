package api

import (
	"strings"

	"go.laravel.com/web"
)

// ExpectsJSON is Laravel's `$request->expectsJson()`, which reads the request alone:
// JSON first in its Accept header, or an AJAX request (not PJAX) that accepts anything.
// The framework's own ExpectsJSON is also true on every route that answers in JSON.
func ExpectsJSON(r *web.Request) bool {
	if r.WantsJSON() {
		return true
	}
	if !r.IsAJAX() || r.Header.Get("X-PJAX") != "" {
		return false
	}
	first, _, _ := strings.Cut(r.Header.Get("Accept"), ",")
	first, _, _ = strings.Cut(first, ";")
	first = strings.TrimSpace(first)

	return first == "" || first == "*/*" || first == "*"
}
