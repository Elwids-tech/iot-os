package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"go.laravel.com/web"
)

// Errors rewords the answers the framework gives before any handler runs, where the
// PHP application's wording differs and a client could be reading it.
type Errors struct{}

func (Errors) Handle(r *web.Request, next web.Next) *web.Response {
	res := next(r)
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
