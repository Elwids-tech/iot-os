// Package agents is the platform's OAuth server for AI agents and for partner
// applications acting for a person (spec 004, ADR-018, ADR-033): discovery, client
// registration and the token endpoint, as laravel/mcp and laravel/passport over
// league/oauth2-server serve them in the PHP application (routes/ai.php).
package agents

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"go.laravel.com/web"

	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/settings"
)

// Deployment is RequireAgentAccess: a route answers 404 while the deployment's switch
// is off. Any lets the routes partner applications share pass while either switch is on,
// and SignIn those that sign-in applications share too (ADR-079); such a route answers
// for each kind of client by that kind's own switch.
type Deployment struct{ Any, SignIn bool }

func (d Deployment) Handle(r *web.Request, next web.Next) *web.Response {
	on := platformsettings.Effective(r.Context())
	if !on.Agents && !(d.Any && on.Partners) && !(d.SignIn && on.SignInApps) {
		return notAvailable()
	}

	return next(r)
}

func notAvailable() *web.Response {
	return api.Message(http.StatusNotFound, "Agent access is not available on this platform.")
}

// mcpScope is laravel/mcp's scope (Registrar::OAUTH_SCOPE), the one scope Passport is
// told of; `*` is always known to it too.
const mcpScope = "mcp:use"

func knownScope(scope string) bool { return scope == "*" || scope == mcpScope }

// resource is the MCP endpoint, the address agents' tokens are for (`agents.resource`).
func resource(ctx context.Context) string {
	return strings.TrimRight(settings.From(ctx).AppURL, "/") + "/mcp"
}

// partnerResource is the integration API, the address partner applications' tokens are
// for (`agents.partner_resource`).
func partnerResource(ctx context.Context) string {
	return strings.TrimRight(settings.From(ctx).AppURL, "/") + "/api/integration/v1"
}

// Resource is RequireMcpResource (RFC 8707): a `resource` that names anything but the
// MCP endpoint or the integration API is refused with invalid_target; a missing one is
// accepted.
type Resource struct{}

func (Resource) Handle(r *web.Request, next web.Next) *web.Response {
	r = withInput(r)
	ctx := r.Context()
	value := inputOf(r).value("resource")
	if value == nil {
		return next(r)
	}
	given, isText := value.(string)
	if isText {
		given = strings.TrimRight(given, "/")
		for _, known := range []string{resource(ctx), partnerResource(ctx)} {
			if given == strings.TrimRight(known, "/") {
				return next(r)
			}
		}
	}

	return phpJSON(http.StatusBadRequest, ordered("error", "invalid_target", "error_description", "This server only issues tokens for "+resource(ctx)+"."))
}

// fields is a request's input as the PHP application reads it after TrimStrings and
// ConvertEmptyStringsToNull: the body (the PSR request's parsed body, which league
// reads) and the query.
type fields struct {
	body  *php.Object
	query *php.Object
}

type fieldsKey struct{}

// withInput reads the request's fields, once, and carries them on.
func withInput(r *web.Request) *web.Request {
	if _, ok := r.Context().Value(fieldsKey{}).(*fields); ok {
		return r
	}

	return r.WithContext(context.WithValue(r.Context(), fieldsKey{}, &fields{body: bodyOf(r), query: formOf(r.URL.RawQuery)}))
}

// inputOf is the request's fields as withInput read them.
func inputOf(r *web.Request) *fields {
	if found, ok := r.Context().Value(fieldsKey{}).(*fields); ok {
		return found
	}

	return &fields{body: bodyOf(r), query: formOf(r.URL.RawQuery)}
}

// value is `$request->input($name)`: the body's, else the query's.
func (f *fields) value(name string) php.Value {
	if value, found := f.body.Get(name); found {
		return value
	}
	value, _ := f.query.Get(name)

	return value
}

// bodyOf is Laravel's input source: the JSON body for a JSON request, else the form
// PHP parsed for a urlencoded or multipart body.
func bodyOf(r *web.Request) *php.Object {
	if r.IsJSON() {
		return input.JSON(r)
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/x-www-form-urlencoded" || r.Body == nil {
		return php.NewObject()
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return php.NewObject()
	}

	return formOf(string(raw))
}

// formOf reads a urlencoded form as PHP does, then as the middleware leaves it: a
// name with brackets is an array, every other name keeps its last value.
func formOf(raw string) *php.Object {
	form := php.NewObject()
	for _, pair := range strings.Split(raw, "&") {
		if pair == "" {
			continue
		}
		name, value, _ := strings.Cut(pair, "=")
		name, value = unescape(name), unescape(value)
		if open := strings.IndexByte(name, '['); open > 0 {
			name = name[:open]
			listed, _ := form.Values[name].(php.List)
			form.Set(name, append(listed, input.Trimmed(value)))

			continue
		}
		form.Set(name, input.Trimmed(value))
	}

	return form
}

func unescape(escaped string) string {
	plain, err := url.QueryUnescape(escaped)
	if err != nil {
		return escaped
	}

	return plain
}

// ordered is a PHP array with string keys in the order given.
func ordered(pairs ...php.Value) *php.Object {
	object := php.NewObject()
	for i := 0; i+1 < len(pairs); i += 2 {
		object.Set(pairs[i].(string), pairs[i+1])
	}

	return object
}

// phpJSON answers with a body as `json_encode` writes it.
func phpJSON(status int, value php.Value) *web.Response {
	return web.Text(php.EncodeStored(value, false)).WithStatus(status).WithHeader("Content-Type", "application/json")
}
