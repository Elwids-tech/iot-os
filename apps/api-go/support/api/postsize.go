package api

import (
	"net/http"

	"go.laravel.com/web"
)

// PostMaxSize is the PHP image's post_max_size (deploy/docker/api/uploads.ini).
const PostMaxSize = 26 << 20

// PostSize is Laravel's ValidatePostSize: a request that says its body is over
// post_max_size is refused with 413 before anything reads it, on every route and
// whoever sends it (signed in, with a token or neither). Every other request may send a
// body up to that size, as PHP takes it; the framework's 2 MiB is not PHP's limit.
type PostSize struct{}

func (PostSize) Handle(r *web.Request, next web.Next) *web.Response {
	if r.ContentLength > PostMaxSize {
		return Message(http.StatusRequestEntityTooLarge, "The POST data is too large.")
	}
	limits := r.Limits()
	limits.Body = PostMaxSize
	r.SetLimits(limits)

	return next(r)
}
