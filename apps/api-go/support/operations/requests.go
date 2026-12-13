package operations

import (
	"log/slog"
	"math"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/support/settings"
)

// RequestLog is the PHP application's OperationRequestLog: while operations are on,
// each response carries a request ID made here (a caller's is never trusted), and each
// request outside the probes is logged without its path, query or body and counted in
// `public.operation_http_buckets`, a minute and a status class at a time, for the
// metrics' HTTP window.
type RequestLog struct{}

func (RequestLog) Handle(r *web.Request, next web.Next) *web.Response {
	if !settings.From(r.Context()).OpsEnabled {
		return next(r)
	}
	started := time.Now()
	id := str.UUID()
	res := next(r)
	status := res.Status
	if status == 0 {
		status = 200
	}
	if !probe(r.URL.Path) {
		duration := time.Since(started).Seconds()
		slog.Info("http_request", "request_id", id, "service", "api", "method", r.Method, "status", status,
			"duration_seconds", math.Round(duration*10000)/10000)
		// An observability failure must not change the response.
		if _, err := db.Exec(r.Context(), `insert into public.operation_http_buckets (minute, status_class, requests, duration_seconds) values (?, ?, 1, ?)
			on conflict (minute, status_class) do update set requests = operation_http_buckets.requests + 1,
				duration_seconds = operation_http_buckets.duration_seconds + excluded.duration_seconds`,
			started.Unix()/60*60, status/100, max(0, duration)); err != nil {
			slog.Warn("HTTP metric recording unavailable", "service", "api")
		}
	}
	res.Header.Set("X-Request-ID", id)

	return res
}

// probe is `$request->is('internal/*', 'health/*', 'up')`: the operations endpoints
// and the probes, which are not counted. The device runtime's routes under /api are.
func probe(path string) bool {
	path = strings.Trim(path, "/")

	return path == "up" || strings.HasPrefix(path, "internal/") || strings.HasPrefix(path, "health/")
}
