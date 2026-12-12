package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"go.laravel.com/middleware"
	"go.laravel.com/web"
)

// Errors rewords the answers the framework gives before any handler runs, where the
// PHP application's wording differs and a client could be reading it.
type Errors struct{}

func (Errors) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
	// The framework answers a missing or stale CSRF token with 403 and an
	// X-CSRF-Error header since v0.3.0; the PHP application answers 419, which the
	// portal reads as "sign in again".
	if errors.Is(res.Cause(), middleware.ErrCSRFTokenMismatch) {
		res.Status = 419
		res.Header.Del("X-Csrf-Error")
	}
	if allowed := res.Header.Get("Allow"); res.Status == http.StatusMethodNotAllowed && allowed != "" && strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		methods := strings.Split(allowed, ",")
		for i, method := range methods {
			methods[i] = strings.TrimSpace(method)
		}
		body, err := json.Marshal(map[string]string{
			"message": "The " + r.Method + " method is not supported for route " + strings.TrimPrefix(r.URL.Path, "/") +
				". Supported methods: " + strings.Join(methods, ", ") + ".",
		})
		if err == nil {
			res.Body = body
		}
	}

	return res
}
