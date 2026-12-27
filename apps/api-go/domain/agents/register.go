package agents

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
)

// RegisterLimit is `throttle:10,1` on dynamic registration: counted for each address,
// with every other limit written on a route.
var RegisterLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(10, "ip", func(r *web.Request) string { return r.IP() })}}

// Register answers `POST /oauth/register` as laravel/mcp's OAuthRegisterController
// does (RFC 7591): an agent registers a public client with its return addresses and
// gets the client's id. Only an agent registers itself; a partner application's
// client is made with its integration application.
func Register(r *web.Request) *web.Response {
	ctx := r.Context()
	fields := all(inputOf(r))

	failures := registrationFailures(ctx, fields)
	if len(failures) > 0 {
		for _, failure := range failures {
			if failure.field == "redirect_uris" || strings.HasPrefix(failure.field, "redirect_uris") {
				return phpJSON(http.StatusBadRequest, ordered("error", "invalid_redirect_uri", "error_description", failure.message))
			}
		}

		return phpJSON(http.StatusBadRequest, ordered("error", "invalid_client_metadata", "error_description", failures[0].message))
	}

	returns := php.List{}
	listed, _ := php.ObjectOf(fields.Values["redirect_uris"])
	for _, key := range listed.Keys {
		returns = append(returns, listed.Values[key])
	}
	now := date.Now(ctx).UTC()
	id := uuid7(now)
	grants := php.List{"authorization_code", "refresh_token"}
	if _, err := db.Exec(ctx, `insert into public.oauth_clients (name, secret, provider, revoked, redirect_uris, grant_types, id, updated_at, created_at)
		values (?, null, null, false, ?, ?, ?, ?, ?)`,
		clientName(fields, returns), php.EncodeStored(redirectsStored(fields), false), php.EncodeStored(grants, false), id,
		now.Format(time.DateTime), now.Format(time.DateTime)); err != nil {
		return web.Fail(err)
	}

	return phpJSON(http.StatusCreated, ordered("client_id", id, "grant_types", grants, "response_types", php.List{"code"},
		"redirect_uris", redirectsStored(fields), "scope", mcpScope, "token_endpoint_auth_method", "none"))
}

// redirectsStored is the return addresses as the client's array cast keeps them.
func redirectsStored(fields *php.Object) php.Value { return fields.Values["redirect_uris"] }

// all is `$request->all()`: the body's fields over the query's.
func all(f *fields) *php.Object {
	merged := php.NewObject()
	for _, key := range f.body.Keys {
		merged.Set(key, f.body.Values[key])
	}
	for _, key := range f.query.Keys {
		if _, found := merged.Get(key); !found {
			merged.Set(key, f.query.Values[key])
		}
	}

	return merged
}

type registrationFailure struct{ field, message string }

// registrationFailures are the controller's rules in the order Laravel reports them:
// the named fields first, then each return address.
func registrationFailures(ctx context.Context, fields *php.Object) []registrationFailure {
	var failures []registrationFailure
	for _, written := range [][2]string{
		{"client_name", "nullable|string|min:1|max:255"},
		{"name", "nullable|string|min:1|max:255"},
		{"redirect_uris", "required|array|min:1|max:10"},
		{"logo_uri", "nullable|string|url:http,https|max:2048"},
		{"client_uri", "nullable|string|url:http,https|max:2048"},
	} {
		if invalid := rules.Validate(fields, [][2]string{written}); invalid.Any() {
			failures = append(failures, registrationFailure{written[0], invalid.First()})
		}
	}
	listed, isArray := php.ObjectOf(fields.Values["redirect_uris"])
	if !isArray {
		return failures
	}
	for _, key := range listed.Keys {
		row := php.NewObject()
		one := php.NewObject()
		one.Set(key, listed.Values[key])
		row.Set("redirect_uris", one)
		if invalid := rules.Validate(row, [][2]string{{"redirect_uris.*", "required|string|max:1024"}}); invalid.Any() {
			failures = append(failures, registrationFailure{"redirect_uris." + key, invalid.First()})

			continue
		}
		if message := returnAddressFailure(ctx, "redirect_uris."+key, listed.Values[key].(string)); message != "" {
			failures = append(failures, registrationFailure{"redirect_uris." + key, message})
		}
	}

	return failures
}

// returnAddressFailure is the controller's own check of a return address: a URL with
// no user or password, http or https (no other scheme is allowed here), under a
// permitted domain unless any is.
func returnAddressFailure(ctx context.Context, attribute, value string) string {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.User != nil || !strings.Contains(value, ":") {
		return attribute + " is not a valid URL."
	}
	scheme := parsed.Scheme
	if scheme != "http" && scheme != "https" {
		// config('mcp.custom_schemes') is empty: no other scheme is a valid address.
		return attribute + " is not a valid URL."
	}
	if !rules.IsURL(value, []string{"http", "https"}) {
		return attribute + " is not a valid URL."
	}
	domains := platformsettings.Effective(ctx).AgentRedirectDomains
	if slices.Contains(domains, "*") {
		return ""
	}
	if hasLocalDomain(domains) && localAddress(parsed) {
		return ""
	}
	for _, domain := range domains {
		if !strings.HasSuffix(domain, "/") {
			domain += "/"
		}
		if strings.HasPrefix(value, domain) {
			return ""
		}
	}

	return attribute + " is not a permitted redirect domain."
}

func localAddress(parsed *url.URL) bool {
	if parsed.Scheme != "http" || parsed.User != nil {
		return false
	}
	host := hostOf(parsed)

	return host == "localhost" || host == "127.0.0.1" || host == "[::1]"
}

// hostOf is parse_url's host: an IPv6 address keeps its brackets.
func hostOf(parsed *url.URL) string {
	host := parsed.Host
	if port := parsed.Port(); port != "" {
		host = strings.TrimSuffix(host, ":"+port)
	}

	return host
}

func hasLocalDomain(domains []string) bool {
	for _, domain := range domains {
		if _, after, found := strings.Cut(domain, "://"); found {
			domain = after
		}
		switch strings.TrimRight(domain, "/") {
		case "localhost", "127.0.0.1", "[::1]":
			return true
		}
	}

	return false
}

// clientName is the name given, else the first return address's host, else
// "MCP Client".
func clientName(fields *php.Object, returns php.List) string {
	for _, key := range []string{"client_name", "name"} {
		if name, isText := fields.Values[key].(string); isText {
			return name
		}
	}
	if len(returns) > 0 {
		if first, isText := returns[0].(string); isText {
			if parsed, err := url.Parse(first); err == nil && hostOf(parsed) != "" {
				return hostOf(parsed)
			}
		}
	}

	return "MCP Client"
}

// uuid7 is Str::uuid7, the id Passport's clients are made with.
func uuid7(at time.Time) string {
	var id [16]byte
	_, _ = rand.Read(id[6:])
	ms := uint64(at.UnixMilli())
	for i := 5; i >= 0; i-- {
		id[i] = byte(ms)
		ms >>= 8
	}
	id[6] = id[6]&0x0f | 0x70
	id[8] = id[8]&0x3f | 0x80
	text := hex.EncodeToString(id[:])

	return text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:]
}

// uuid4 is Str::uuid: random, version 4.
func uuid4() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	text := hex.EncodeToString(id[:])

	return text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:]
}
