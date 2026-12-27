package agents

import (
	"crypto/rand"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/branding"
	"app/domain/signin"
	"app/support/api"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/settings"
)

// The session keys Passport keeps a waiting request under. Sessions are not shared
// with the PHP application, so only this build reads them.
const (
	tokenKey    = "authToken"
	requestKey  = "authRequest"
	promptedKey = "promptedForLogin"
)

// pending is an authorization request waiting for the person's answer: what league's
// AuthorizationRequest holds once validated, as Passport serializes it into the session.
type pending struct {
	Client string `json:"client"`
	// Registered is the client's return addresses when the request was made.
	Registered []string `json:"registered"`
	// Redirect is the return address the request named, if it named one.
	Redirect  *string  `json:"redirect"`
	State     *string  `json:"state"`
	Scopes    []string `json:"scopes"`
	Challenge *string  `json:"challenge"`
	Method    *string  `json:"method"`
	// User is the person who started it, as Passport's bridge user has their id.
	User string `json:"user"`
	// Nonce is what the ID token repeats, for whoever asks who the person is. Refusal and
	// Again are a sign-in application's only: why the person is not let in, and the
	// request's own address.
	Nonce   *string `json:"nonce,omitempty"`
	Refusal string  `json:"refusal,omitempty"`
	Again   string  `json:"again,omitempty"`
}

// final is where the answer goes: the address the request named, else the client's
// first (AuthCodeGrant::completeAuthorizationRequest).
func (p *pending) final() string {
	if p.Redirect != nil {
		return *p.Redirect
	}
	if len(p.Registered) > 0 {
		return p.Registered[0]
	}

	return ""
}

// stateOf is the `state` to send back, when the request had one.
func (p *pending) stateOf() *php.Object {
	if p.State == nil {
		return php.NewObject()
	}

	return ordered("state", *p.State)
}

var challengeShape = regexp.MustCompile(`^[A-Za-z0-9-._~]{43,128}$`)

// Authorize is `GET /oauth/authorize` (`passport.authorizations.authorize`, the PHP
// application's AuthorizationController over Passport's): the request is checked as
// league checks it, a person who is not signed in is sent to sign in on the portal,
// and a signed-in person's request is kept in their session while the portal's
// /connect page asks them (consent.current, consent.approve, consent.deny). Nothing is
// approved here: the PHP application never treats scopes as granted before.
func Authorize(r *web.Request) *web.Response {
	if res := authorizeSignIn(r); res != nil {
		return res
	}
	request, failure, err := validateAuthorization(r)
	if err != nil {
		return web.Fail(err)
	}
	if failure != nil {
		return failure.response()
	}

	prompt := promptsOf(inputOf(r).value("prompt"))
	user := authentication.Current(r)
	if user == nil {
		if slices.Contains(prompt, "none") {
			failure := &oauthError{http.StatusBadRequest, "login_required", "The authorization server requires end-user authentication.", hint("The user is not authenticated"), "", ""}
			failure.redirect = makeRedirect(request.final(), request.stateOf())

			return failure.response()
		}

		return promptForLogin(r)
	}
	if slices.Contains(prompt, "login") {
		if prompted, _ := r.Session().Value[bool](promptedKey); !prompted {
			if err := auth.Logout(r); err != nil {
				return web.Fail(err)
			}

			return promptForLogin(r)
		}
	}
	r.Session().Forget(promptedKey)

	if slices.Contains(prompt, "none") {
		failure := &oauthError{http.StatusBadRequest, "consent_required", "The authorization server requires end-user consent.", nil, "", ""}
		failure.redirect = makeRedirect(request.final(), request.stateOf())

		return failure.response()
	}

	token, err := randomText(16)
	if err != nil {
		return web.Fail(err)
	}
	request.User = strconv.FormatInt(user.ID, 10)
	r.Session().Put(tokenKey, token)
	r.Session().Put(requestKey, request)

	return redirectPage(portalPage(r, "/connect"), true)
}

// AuthorizePosted answers `POST /oauth/authorize`, which OpenID Connect requires beside
// GET (Core, 3.1.2.1).
func AuthorizePosted(r *web.Request) *web.Response {
	return askAgain(r, "response_type", "client_id", "redirect_uri", "scope", "state", "nonce", "code_challenge", "code_challenge_method",
		"prompt", "max_age", "login_hint", "id_token_hint", "response_mode", "request", "request_uri", "resource")
}

// validateAuthorization is AuthorizationServer::validateAuthorizationRequest with the
// authorization code grant, the only one that answers an authorization request here.
func validateAuthorization(r *web.Request) (*pending, *oauthError, error) {
	ctx := r.Context()
	query := inputOf(r).query
	kind, given := query.Get("response_type")
	if !given {
		return nil, invalidRequest("response_type"), nil
	}
	if _, named := query.Get("client_id"); kind != php.Value("code") || !named {
		return nil, unsupportedGrantType(), nil
	}

	request := &grantRequest{fields: inputOf(r), header: r.Header["Authorization"]}
	basicUser, _ := request.basic()
	id, failure := parseParam(query, "client_id", basicUser)
	if failure != nil {
		return nil, failure, nil
	}
	if id == nil {
		return nil, invalidRequest("client_id"), nil
	}
	found, err := activeClient(ctx, *id)
	if err != nil {
		return nil, nil, err
	}
	if found == nil {
		return nil, invalidClient(request.header), nil
	}
	if !found.supports("authorization_code") {
		return nil, unauthorizedClient(), nil
	}

	registered := found.redirects()
	redirect, failure := parseParam(query, "redirect_uri", nil)
	if failure != nil {
		return nil, failure, nil
	}
	if redirect != nil {
		if !returnAllowed(*redirect, registered) {
			return nil, invalidClient(request.header), nil
		}
	} else if len(registered) != 1 {
		return nil, invalidClient(request.header), nil
	}

	state, failure := parseParam(query, "state", nil)
	if failure != nil {
		return nil, failure, nil
	}
	held := &pending{Client: found.ID, Registered: registered, Redirect: redirect, State: state, Scopes: []string{}}

	scope, failure := parseParam(query, "scope", nil)
	if failure != nil {
		return nil, failure, nil
	}
	if scope != nil {
		partner := false
		if platformsettings.Effective(ctx).SignInApps {
			kind, err := signin.KindOf(ctx, found.ID)
			if err != nil {
				return nil, nil, err
			}
			partner = kind == signin.Partner
		}
		for _, item := range strings.Split(*scope, " ") {
			if item == "" {
				continue
			}
			if partner {
				// It acts for the person, and may also learn who they are (spec 052). Renewal,
				// which `offline_access` asks for, is always given.
				if len(signin.Scopes([]string{item})) > 0 && !slices.Contains(held.Scopes, item) {
					held.Scopes = append(held.Scopes, item)
				}
				if item == "offline_access" || slices.Contains(held.Scopes, item) {
					continue
				}
			}
			if !knownScope(item) {
				failure := invalidScope(item)
				failure.redirect = makeRedirect(held.final(), held.stateOf())

				return nil, failure, nil
			}
			held.Scopes = append(held.Scopes, item)
		}
	}

	if nonce, _ := query.Values["nonce"].(string); nonce != "" && slices.Contains(held.Scopes, signin.OpenID) {
		held.Nonce = &nonce
	}

	challenge, failure := parseParam(query, "code_challenge", nil)
	if failure != nil {
		return nil, failure, nil
	}
	if challenge == nil {
		if !found.confidential() {
			return nil, invalidRequest("code_challenge", "Code challenge must be provided for public clients"), nil
		}

		return held, nil, nil
	}
	plain := "plain"
	method, failure := parseParam(query, "code_challenge_method", &plain)
	if failure != nil {
		return nil, failure, nil
	}
	if *method != "S256" && *method != "plain" {
		return nil, invalidRequest("code_challenge_method", "Code challenge method must be one of `S256`, `plain`"), nil
	}
	if !challengeShape.MatchString(*challenge) {
		return nil, invalidRequest("code_challenge", "Code challenge must follow the specifications of RFC-7636."), nil
	}
	held.Challenge, held.Method = challenge, method

	return held, nil, nil
}

// returnAllowed is league's RedirectUriValidator: a loopback address (RFC 8252, 7.3)
// matches a registered one on any port; any other must be registered exactly.
func returnAllowed(given string, registered []string) bool {
	parsed, err := url.Parse(given)
	if err != nil || parsed.Scheme != "http" || (parsed.Hostname() != "127.0.0.1" && parsed.Hostname() != "::1") {
		return slices.Contains(registered, given)
	}
	without := portless(parsed)
	for _, address := range registered {
		if other, err := url.Parse(address); err == nil && portless(other) == without {
			return true
		}
	}

	return false
}

func portless(address *url.URL) string {
	copied := *address
	copied.Host = copied.Hostname()
	if strings.Contains(copied.Host, ":") {
		copied.Host = "[" + copied.Host + "]"
	}

	return copied.String()
}

// promptsOf is Passport's reading of `prompt`: the words it lists, and only `none` when
// it lists that.
func promptsOf(value php.Value) []string {
	text, _ := value.(string)
	prompts := []string{}
	for _, word := range strings.Split(text, " ") {
		if word = strings.TrimSpace(word); word != "" {
			prompts = append(prompts, word)
		}
	}
	if slices.Contains(prompts, "none") {
		return []string{"none"}
	}

	return prompts
}

// promptForLogin marks the session and sends a person who is not signed in to the
// portal, which brings them back here once they are (redirectGuestsTo); a request for
// JSON is answered as any other unauthenticated one.
func promptForLogin(r *web.Request) *web.Response {
	r.Session().Put(promptedKey, true)
	if r.ExpectsJSON() {
		return api.Message(http.StatusUnauthorized, "Unauthenticated.")
	}

	return redirectPage(portalPage(r, "/connect")+"?"+buildQuery(ordered("return", fullURL(r)), false), true)
}

// SetUpFirst is RequireTwoStep on the authorize route: a signed-in person who owes a
// second step and has none sets it up first, on the portal, and comes back.
type SetUpFirst struct{}

func (SetUpFirst) Handle(r *web.Request, next web.Next) *web.Response {
	user := authentication.Current(r)
	// A request that may show no page is told so by its own answer (authorizeSignIn).
	if user == nil || signInSilently(r) {
		return next(r)
	}
	owed, err := authentication.SetUpRequired(r.Context(), user)
	if err != nil {
		return web.Fail(err)
	}
	if owed {
		// The set-up page of the portal the request came from (PortalLinks::forRequest).
		return redirectPage(branding.PortalAt(r.Context())+"/account/security/setup?"+buildQuery(ordered("return", fullURL(r)), false), true)
	}

	return next(r)
}

// portalPage is a page of the platform's portal (FRONTEND_URL).
func portalPage(r *web.Request, path string) string {
	return strings.TrimRight(settings.From(r.Context()).Portal, "/") + path
}

// fullURL is Laravel's `$request->fullUrl()`: the address, and the query as Symfony
// normalizes it, its keys sorted and encoded by RFC 3986.
func fullURL(r *web.Request) string {
	path := address(r, r.URL.Path)
	query := formOf(r.URL.RawQuery)
	if len(query.Keys) == 0 {
		return path
	}
	sorted := php.NewObject()
	keys := slices.Clone(query.Keys)
	sort.Strings(keys)
	for _, key := range keys {
		sorted.Set(key, query.Values[key])
	}
	built := buildQuery(sorted, true)
	if built == "" {
		return path
	}
	if r.URL.Path == "/" {
		return path + "/?" + built
	}

	return path + "?" + built
}

// makeRedirect is AbstractAuthorizeGrant::makeRedirectUri.
func makeRedirect(address string, params *php.Object) string {
	if strings.Contains(address, "?") {
		address += "&"
	} else {
		address += "?"
	}

	return address + buildQuery(params, false)
}

// redirectPage is a 302 as the PHP application answers it: Symfony's RedirectResponse
// with its page, or league's with none.
func redirectPage(location string, page bool) *web.Response {
	res := web.Redirect(location).WithHeader("Content-Type", "text/html; charset=utf-8")
	if !page {
		return res
	}
	// htmlspecialchars with ENT_QUOTES.
	escaped := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;").Replace(location)

	return web.Text(`<!DOCTYPE html>
<html>
    <head>
        <meta charset="UTF-8" />
        <meta http-equiv="refresh" content="0;url='`+escaped+`'" />

        <title>Redirecting to `+escaped+`</title>
    </head>
    <body>
        Redirecting to <a href="`+escaped+`">`+escaped+`</a>.
    </body>
</html>`).WithStatus(http.StatusFound).WithHeader("Location", location).WithHeader("Content-Type", "text/html; charset=utf-8")
}

// buildQuery is PHP's http_build_query: nulls left out, arrays as key[index], encoded
// by RFC 1738 (urlencode) or RFC 3986 (rawurlencode).
func buildQuery(params *php.Object, rfc3986 bool) string {
	var pairs []string
	var walk func(prefix string, value php.Value)
	walk = func(prefix string, value php.Value) {
		switch value := value.(type) {
		case nil:
		case *php.Object:
			for _, key := range value.Keys {
				walk(prefix+"["+key+"]", value.Values[key])
			}
		case php.List:
			for i, item := range value {
				walk(prefix+"["+strconv.Itoa(i)+"]", item)
			}
		default:
			pairs = append(pairs, phpEncode(prefix, rfc3986)+"="+phpEncode(scalarText(value), rfc3986))
		}
	}
	for _, key := range params.Keys {
		walk(key, params.Values[key])
	}

	return strings.Join(pairs, "&")
}

func scalarText(value php.Value) string {
	switch value := value.(type) {
	case string:
		return value
	case bool:
		if value {
			return "1"
		}

		return "0"
	case php.Int:
		return strconv.FormatInt(int64(value), 10)
	case php.Float:
		return php.FormatFloat(float64(value))
	}

	return ""
}

// phpEncode is urlencode, or rawurlencode for RFC 3986.
func phpEncode(text string, rfc3986 bool) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			out.WriteByte(c)
		case c == '~' && rfc3986:
			out.WriteByte(c)
		case c == ' ' && !rfc3986:
			out.WriteByte('+')
		default:
			out.WriteString("%" + strings.ToUpper(strconv.FormatInt(int64(c)>>4, 16)) + strings.ToUpper(strconv.FormatInt(int64(c)&15, 16)))
		}
	}

	return out.String()
}

const alphanumeric = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// randomText is Str::random: letters and digits.
func randomText(length int) (string, error) {
	out := make([]byte, length)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphanumeric))))
		if err != nil {
			return "", err
		}
		out[i] = alphanumeric[n.Int64()]
	}

	return string(out), nil
}
