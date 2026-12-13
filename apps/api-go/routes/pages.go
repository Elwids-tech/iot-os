package routes

import (
	_ "embed"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/web"

	"app/internal/buildinfo"
	"app/support/api"
	"app/support/settings"
)

// The pages the PHP application renders outside `api/`, as it renders them: Laravel's
// welcome view (resources/views/welcome.blade.php) and its minimal error page, each
// with the values Blade fills in left as {{name}}.
var (
	//go:embed pages/welcome.html
	welcomePage string
	//go:embed pages/error.html
	errorPage string
)

// escaped is Blade's `{{ }}`: htmlspecialchars with ENT_QUOTES.
var escaped = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;")

// welcome answers `GET /`: Laravel's welcome view, under the application's name, in its
// locale, with the PHP application's Laravel version. No route is named login, so the
// page has no links to sign in.
func welcome(r *web.Request) *web.Response {
	app := config.From(r).App
	locale := settings.From(r).Locale
	page := strings.NewReplacer(
		"{{locale}}", escaped.Replace(strings.ReplaceAll(locale, "_", "-")),
		"{{name}}", escaped.Replace(app.Name),
		"{{version}}", escaped.Replace(buildinfo.Load().Laravel),
	).Replace(welcomePage)

	return web.HTML(page)
}

// statusTitles are the error pages' titles, Laravel's views' defaults.
var statusTitles = map[int]string{http.StatusForbidden: "Forbidden", http.StatusNotFound: "Not Found"}

// abort is `abort($status)` outside `api/`: the error as JSON to a request that expects
// it, else Laravel's error page.
func abort(r *web.Request, status int) *web.Response {
	if api.ExpectsJSON(r) {
		return api.Message(status, "")
	}
	title := statusTitles[status]
	page := strings.NewReplacer("{{title}}", title, "{{code}}", strconv.Itoa(status), "{{message}}", title).Replace(errorPage)
	res := web.HTML(page)
	res.Status = status

	return res
}
