package agents

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/web"

	"app/domain/signin"
	"app/support/api"
	"app/support/passport"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/settings"
)

// Lifetimes the PHP application gives Passport (AgentsServiceProvider) and league's
// authorization code lifetime (PassportServiceProvider).
const (
	accessLifetime  = time.Hour
	refreshLifetime = 90 * 24 * time.Hour
	codeLifetime    = 10 * time.Minute
)

// tokenLimit is the token endpoint's `throttle:60,1`: counted for each address, with
// every other limit written on a route.
var tokenLimit = api.Throttle{Rules: []api.Rule{api.PerMinute(60, "ip", func(r *web.Request) string { return r.IP() })}}

// signInTokenLimit counts a sign-in application apart from the rest: its server asks for
// every person who signs in to it, from one address.
var signInTokenLimit = api.Throttle{Name: "sign-in-token", Rules: []api.Rule{api.PerMinute(300, "client", func(r *web.Request) string {
	return strings.ToLower(clientNamed(r)) + "|" + r.IP()
})}}

// TokenLimit is the token endpoint's limit for the client a request names.
type TokenLimit struct{}

func (TokenLimit) Handle(r *web.Request, next web.Next) *web.Response {
	r = withInput(r)
	if client := clientNamed(r); platformsettings.Effective(r.Context()).SignInApps && api.IsUUID(client) {
		kind, err := signin.KindOf(r.Context(), client)
		if err != nil {
			return web.Fail(err)
		}
		if kind == signin.Application {
			return signInTokenLimit.Handle(r, next)
		}
	}

	return tokenLimit.Handle(r, next)
}

// clientNamed is the client a token request says it is from.
func clientNamed(r *web.Request) string {
	if named, _ := inputOf(r).body.Values["client_id"].(string); named != "" {
		return named
	}
	request := &grantRequest{fields: inputOf(r), header: r.Header.Values("Authorization")}
	if user, _ := request.basic(); user != nil {
		return *user
	}

	return ""
}

// Token answers `POST /oauth/token` as Passport's AccessTokenController does: an
// authorization code, a refresh token or a client's own credentials for an access
// token. Passport's password, implicit and device grants are off in the PHP
// application.
func Token(r *web.Request) *web.Response {
	ctx := r.Context()
	key := passport.PrivateKey(settings.From(ctx).PassportPrivateKey)
	if key == nil {
		// Passport cannot build its server without the key, whatever is asked.
		return api.ServerError()
	}
	grants := map[string]func(*web.Request, *grantRequest) (*web.Response, error){
		"authorization_code": authorizationCode,
		"refresh_token":      refreshToken,
		"client_credentials": clientCredentials,
	}
	request := &grantRequest{fields: inputOf(r), header: r.Header.Values("Authorization"), key: key}
	grantType, _ := request.fields.body.Get("grant_type")
	name, isText := grantType.(string)
	grant, found := grants[name]
	if !isText || !found {
		return unsupportedGrantType().response()
	}
	on := platformsettings.Effective(ctx)
	if client := clientNamed(r); api.IsUUID(client) {
		kind, err := signin.KindOf(ctx, client)
		if err != nil {
			return web.Fail(err)
		}
		request.signIn, request.partner = kind == signin.Application, kind == signin.Partner
	}
	switch {
	case request.signIn && !on.SignInApps:
		return signin.NotOffered()
	case !request.signIn && !on.Agents && !on.Partners && on.SignInApps:
		// Nobody's here, such as an application that was removed.
		return invalidClient(request.header).response()
	case !request.signIn && !on.Agents && !on.Partners:
		return notAvailable()
	}
	res, err := grant(r, request)
	if failure, isOAuth := err.(*oauthError); isOAuth {
		return failure.response()
	}
	if err != nil {
		return web.Fail(err)
	}

	return res
}

type grantRequest struct {
	fields *fields
	header []string
	key    *rsa.PrivateKey
	// signIn is whether the client is a sign-in application's (ADR-079).
	signIn bool
	// partner is whether it acts for people (ADR-033); it may also learn who they are.
	partner bool
}

// oauthError is league's OAuthServerException as Passport renders it.
type oauthError struct {
	status       int
	kind         string
	message      string
	hint         *string
	authenticate string
	// redirect is where an authorization request's error goes back to the client, as
	// a 302 with the error in the query; empty answers it as JSON.
	redirect string
}

func (e *oauthError) Error() string { return e.kind }

func (e *oauthError) response() *web.Response {
	payload := ordered("error", e.kind, "error_description", e.message)
	if e.hint != nil {
		payload.Set("hint", *e.hint)
	}
	if e.redirect != "" {
		// OAuthServerException::generateHttpResponse, which Passport answers with an empty
		// page.
		separator := "?"
		if strings.Contains(e.redirect, "?") {
			separator = "&"
		}

		return redirectPage(e.redirect+separator+buildQuery(payload, false), false)
	}
	res := phpJSON(e.status, payload)
	if e.authenticate != "" {
		res = res.WithHeader("WWW-Authenticate", e.authenticate)
	}

	return res
}

func hint(text string) *string { return &text }

func unsupportedGrantType() *oauthError {
	return &oauthError{http.StatusBadRequest, "unsupported_grant_type", "The authorization grant type is not supported by the authorization server.",
		hint("Check that all required parameters have been provided"), "", ""}
}

func invalidRequest(parameter string, why ...string) *oauthError {
	text := fmt.Sprintf("Check the `%s` parameter", parameter)
	if len(why) > 0 {
		text = why[0]
	}

	return &oauthError{http.StatusBadRequest, "invalid_request", "The request is missing a required parameter, includes an invalid parameter value, " +
		"includes a parameter more than once, or is otherwise malformed.", hint(text), "", ""}
}

// invalidClient says how the client may authenticate when the request tried to.
func invalidClient(header []string) *oauthError {
	failure := &oauthError{http.StatusUnauthorized, "invalid_client", "Client authentication failed", nil, "", ""}
	if len(header) > 0 && header[0] != "" {
		failure.authenticate = `Basic realm="OAuth"`
		if strings.HasPrefix(header[0], "Bearer") {
			failure.authenticate = `Bearer realm="OAuth"`
		}
	}

	return failure
}

func invalidScope(scope string) *oauthError {
	text := fmt.Sprintf("Check the `%s` scope", specialChars(scope))
	if scope == "" {
		text = "Specify a scope in the request or set a default scope"
	}

	return &oauthError{http.StatusBadRequest, "invalid_scope", "The requested scope is invalid, unknown, or malformed", hint(text), "", ""}
}

func serverError(why string) *oauthError {
	return &oauthError{http.StatusInternalServerError, "server_error",
		"The authorization server encountered an unexpected condition which prevented it from fulfilling the request: " + why, nil, "", ""}
}

func invalidRefreshToken(why string) *oauthError {
	return &oauthError{http.StatusBadRequest, "invalid_grant", "The refresh token is invalid.", hint(why), "", ""}
}

func invalidGrant(why string) *oauthError {
	return &oauthError{http.StatusBadRequest, "invalid_grant", "The provided authorization grant (e.g., authorization code, resource owner credentials) or refresh token " +
		"is invalid, expired, revoked, does not match the redirection URI used in the authorization request, or was issued to another client.", hint(why), "", ""}
}

func unauthorizedClient() *oauthError {
	return &oauthError{http.StatusBadRequest, "unauthorized_client", "The authenticated client is not authorized to use this authorization grant type.", nil, "", ""}
}

// specialChars is htmlspecialchars with ENT_QUOTES that leaves entities alone.
var entity = regexp.MustCompile(`^&(?:#\d+|#[xX][0-9a-fA-F]+|[A-Za-z][A-Za-z0-9]*);`)

func specialChars(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '&':
			if entity.MatchString(text[i:]) {
				out.WriteByte(c)
			} else {
				out.WriteString("&amp;")
			}
		case '"':
			out.WriteString("&quot;")
		case '\'':
			out.WriteString("&#039;")
		case '<':
			out.WriteString("&lt;")
		case '>':
			out.WriteString("&gt;")
		default:
			out.WriteByte(c)
		}
	}

	return out.String()
}

// param is AbstractGrant::parseParam over the body: a scalar as text, trimmed, and the
// fallback when that leaves nothing. An array is an invalid request.
func (g *grantRequest) param(name string, fallback *string) (*string, *oauthError) {
	return parseParam(g.fields.body, name, fallback)
}

// parseParam is AbstractGrant::parseParam over one source of parameters.
func parseParam(source *php.Object, name string, fallback *string) (*string, *oauthError) {
	value, _ := source.Get(name)
	var text string
	switch value := value.(type) {
	case nil:
	case string:
		text = value
	case bool:
		if value {
			text = "1"
		}
	case php.Int:
		text = strconv.FormatInt(int64(value), 10)
	case php.Float:
		text = php.FormatFloat(float64(value))
	default:
		return nil, invalidRequest(name)
	}
	if text = phpTrim(text); text != "" {
		return &text, nil
	}
	if fallback == nil {
		return nil, nil
	}
	if text = phpTrim(*fallback); text == "" {
		return nil, nil
	}

	return &text, nil
}

func phpTrim(text string) string { return strings.Trim(text, " \t\n\r\x00\x0B") }

// basic is AbstractGrant::getBasicAuthCredentials, and what that leaves out: a client may
// send its id and secret form-encoded, "-" as "%2D" (RFC 6749, 2.3.1). Neither ever holds
// a "%" or "+" of its own.
func (g *grantRequest) basic() (user, password *string) {
	if len(g.header) == 0 || len(g.header[0]) < 6 || !strings.EqualFold(g.header[0][:6], "Basic ") {
		return nil, nil
	}
	decoded, ok := strictBase64(g.header[0][6:])
	if !ok {
		return nil, nil
	}
	name, secret, found := strings.Cut(decoded, ":")
	if !found || name == "" {
		return nil, nil
	}
	for _, text := range []*string{&name, &secret} {
		if plain, err := url.QueryUnescape(*text); err == nil {
			*text = plain
		}
	}

	return &name, &secret
}

// strictBase64 is base64_decode($text, true): whitespace skipped, anything else outside
// the alphabet refused.
func strictBase64(text string) (string, bool) {
	cleaned := strings.Map(func(c rune) rune {
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			return -1
		}

		return c
	}, text)
	trimmed := strings.TrimRight(cleaned, "=")
	if decoded, err := base64.RawStdEncoding.DecodeString(trimmed); err == nil {
		return string(decoded), true
	}

	return "", false
}

// client is an oauth_clients row as league's ClientRepository gives it.
type client struct {
	ID           string
	Name         string
	Secret       *string
	RedirectURIs string `db:"redirect_uris"`
	GrantTypes   string
}

func (c *client) grants() []string {
	var grants []string
	_ = json.Unmarshal([]byte(c.GrantTypes), &grants)

	return grants
}

func (c *client) supports(grant string) bool { return slices.Contains(c.grants(), grant) }

// confidential is a client with a secret (`! empty($secret)`).
func (c *client) confidential() bool { return c.Secret != nil && *c.Secret != "" && *c.Secret != "0" }

func (c *client) redirects() []string {
	var uris []string
	_ = json.Unmarshal([]byte(c.RedirectURIs), &uris)

	return uris
}

// activeClient is Passport's findActive: a client by a well-formed id, not revoked.
func activeClient(ctx context.Context, id string) (*client, error) {
	if !api.IsUUID(id) {
		return nil, nil
	}
	found, err := db.Select[client](ctx, `select id::text, name, secret, redirect_uris, grant_types from public.oauth_clients where id = ? and revoked = false`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// clientFor is getClientEntityOrFail: the client, which must handle the grant.
func clientFor(ctx context.Context, id string, header []string, grant string) (*client, error) {
	found, err := activeClient(ctx, id)
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, invalidClient(header)
	}
	if !found.supports(grant) {
		return nil, unauthorizedClient()
	}

	return found, nil
}

// validateClient is AbstractGrant::validateClient: the client named in the body or by
// basic authentication, with its secret checked when it has one.
func (g *grantRequest) validateClient(ctx context.Context, grant string) (*client, error) {
	user, password := g.basic()
	id, failure := g.param("client_id", user)
	if failure != nil {
		return nil, failure
	}
	if id == nil {
		return nil, invalidRequest("client_id")
	}
	secret, failure := g.param("client_secret", password)
	if failure != nil {
		return nil, failure
	}
	found, err := clientFor(ctx, *id, g.header, grant)
	if err != nil {
		return nil, err
	}
	if found.confidential() {
		if secret == nil {
			return nil, invalidRequest("client_secret")
		}
		if *secret == "0" || !hash.Check(*secret, *found.Secret) {
			return nil, invalidClient(g.header)
		}
	}

	return found, nil
}

// scopesOf is validateScopes: each scope Passport knows of, from the text split on
// spaces or a list.
func (g *grantRequest) scopesOf(text *string) ([]string, error) {
	if text == nil {
		return []string{}, nil
	}

	return g.knownScopes(strings.Split(strings.TrimSpace(*text), " "))
}

func (g *grantRequest) knownScopes(requested []string) ([]string, error) {
	if g.signIn {
		return signin.Scopes(requested), nil
	}
	scopes := []string{}
	for _, scope := range requested {
		if scope == "" {
			continue
		}
		if !g.knows(scope) {
			return nil, invalidScope(scope)
		}
		scopes = append(scopes, scope)
	}

	return scopes, nil
}

// finalized is the ScopeRepository's finalizeScopes: `*` only for a client's own
// token, every other scope one Passport knows of. Clients here have no scopes of their
// own, so they hold every scope.
func (g *grantRequest) finalized(scopes []string, grant string) []string {
	if g.signIn {
		return scopes
	}
	kept := []string{}
	for _, scope := range scopes {
		if scope == "*" && grant != "client_credentials" {
			continue
		}
		if g.knows(scope) {
			kept = append(kept, scope)
		}
	}

	return kept
}

// knows is whether the client may hold a scope. A partner keeps an identity scope while
// the platform's sign-in is off, so its connection goes on working; it learns nothing then.
func (g *grantRequest) knows(scope string) bool {
	return knownScope(scope) || g.partner && len(signin.Scopes([]string{scope})) > 0
}

// authorizationCode is league's AuthCodeGrant::respondToAccessTokenRequest.
func authorizationCode(r *web.Request, g *grantRequest) (*web.Response, error) {
	ctx := r.Context()
	found, err := g.validateClient(ctx, "authorization_code")
	if err != nil {
		return nil, err
	}
	sealed, failure := g.param("code", nil)
	if failure != nil {
		return nil, failure
	}
	if sealed == nil {
		return nil, invalidRequest("code")
	}
	opened, err := passport.Open(*sealed, settings.From(ctx).AppKey)
	if err != nil {
		// Defuse calls every code it cannot open a wrong key or a changed text, which
		// league answers as a grant it cannot validate.
		return nil, invalidGrant("Cannot validate the provided authorization code")
	}
	decoded, isJSON := php.Decode(opened)
	code, isObject := decoded.(*php.Object)
	if !isJSON || !isObject {
		return nil, fmt.Errorf("agents: an authorization code sealed with this key holds no object")
	}
	if _, has := code.Get("auth_code_id"); !has {
		return nil, invalidRequest("code", "Authorization code malformed")
	}
	if expires, _ := code.Get("expire_time"); float64(date.Now(ctx).Unix()) > number(expires) {
		return nil, invalidGrant("Authorization code has expired")
	}
	codeID := textOf(code.Values["auth_code_id"])
	live, err := db.Select[int](ctx, `select 1 from public.oauth_auth_codes where id = ? and revoked = false`, codeID)
	if err != nil {
		return nil, err
	}
	issuedTo, isText := code.Values["client_id"].(string)
	user := textOf(code.Values["user_id"])
	// reused is a code offered twice: whoever has it may have it from the person or the
	// application, so a sign-in application loses what it holds for that person.
	reused := func() error {
		if id, err := strconv.ParseInt(user, 10, 64); g.signIn && issuedTo == found.ID && err == nil {
			if err := revokeTokens(ctx, id, found.ID); err != nil {
				return err
			}
		}

		return invalidGrant("Authorization code has been revoked")
	}
	if len(live) == 0 {
		return nil, reused()
	}
	if !isText || issuedTo != found.ID {
		return nil, invalidRequest("code", "Authorization code was not issued to this client")
	}
	redirect, failure := g.param("redirect_uri", nil)
	if failure != nil {
		return nil, failure
	}
	stored := code.Values["redirect_uri"]
	if stored != nil && redirect == nil {
		return nil, invalidRequest("redirect_uri")
	}
	if redirect != nil {
		if storedText, isText := stored.(string); !isText || storedText != *redirect {
			return nil, invalidRequest("redirect_uri", "Invalid redirect URI")
		}
	}
	requested := []string{}
	if list, isList := code.Values["scopes"].(php.List); isList {
		for _, scope := range list {
			requested = append(requested, textOf(scope))
		}
	}
	scopes, err := g.knownScopes(requested)
	if err != nil {
		return nil, err
	}
	scopes = g.finalized(scopes, "authorization_code")

	verifier, failure := g.param("code_verifier", nil)
	if failure != nil {
		return nil, failure
	}
	challenge, hasChallenge := code.Values["code_challenge"].(string)
	if code.Values["code_challenge"] == nil {
		hasChallenge = false
	}
	if !hasChallenge && verifier != nil {
		return nil, invalidRequest("code_challenge", "code_verifier received when no code_challenge is present")
	}
	if hasChallenge {
		if err := checkVerifier(code, challenge, verifier); err != nil {
			return nil, err
		}
	}

	spent := invalidGrant("Authorization code has been revoked")
	res, err := redeem(ctx, `update public.oauth_auth_codes set revoked = true where id = ? and revoked = false`, codeID,
		spent, func(ctx context.Context) (*web.Response, error) {
			if g.signIn {
				return issueIdentity(ctx, g, found, user, scopes, textOf(code.Values["sid"]), textOf(code.Values["nonce"]))
			}
			if g.partner && slices.Contains(scopes, signin.OpenID) {
				var signedIn *time.Time
				if seconds := number(code.Values["auth_time"]); seconds > 0 {
					at := time.Unix(int64(seconds), 0)
					signedIn = &at
				}

				return issueToPartner(ctx, g, found, user, scopes, signin.Session{AuthTime: signedIn}, textOf(code.Values["nonce"]))
			}

			return issue(ctx, g, found, &user, scopes)
		})
	if err == error(spent) {
		return nil, reused()
	}

	return res, err
}

// noIdentity refuses a sign-in application that may no longer know the person.
func noIdentity() *oauthError {
	return invalidGrant("The person may no longer sign in to this application.")
}

// issueIdentity is issue for a sign-in application, with who the person is, while it may
// still know (signin.Continue).
func issueIdentity(ctx context.Context, g *grantRequest, to *client, user string, scopes []string, sid, nonce string) (*web.Response, error) {
	id, err := strconv.ParseInt(user, 10, 64)
	if err != nil {
		return nil, noIdentity()
	}
	app, err := signin.ByClient(ctx, to.ID)
	if err != nil {
		return nil, err
	}
	if app == nil {
		return nil, noIdentity()
	}
	session, err := signin.Continue(ctx, app, id, sid, scopes)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, noIdentity()
	}
	identity := &identity{sid: sid}
	if slices.Contains(scopes, signin.OpenID) {
		if identity.token, err = signin.IdentityToken(ctx, g.key, to.ID, id, *session, nonce, scopes); err != nil {
			return nil, err
		}
	}

	return issueWith(ctx, g, to, &user, scopes, true, identity)
}

// issueToPartner is issue for a partner application that also asked who the person is. It
// is told while it is connected; without that its tokens are as any partner's.
func issueToPartner(ctx context.Context, g *grantRequest, to *client, user string, scopes []string, session signin.Session, nonce string) (*web.Response, error) {
	who := &identity{}
	id, err := strconv.ParseInt(user, 10, 64)
	if err != nil {
		return nil, err
	}
	connected, err := signin.Connected(ctx, to.ID, id)
	if err != nil {
		return nil, err
	}
	if connected {
		if who.token, err = signin.IdentityToken(ctx, g.key, to.ID, id, session, nonce, scopes); err != nil {
			return nil, err
		}
	}

	return issueWith(ctx, g, to, &user, scopes, to.supports("refresh_token"), who)
}

// identity is what the answer to whoever learns who the person is has besides the tokens.
type identity struct{ sid, token string }

// redeem spends a code or refresh token and issues for it in one transaction. Of two
// requests that both found it live, `spend` lets one through; the other is answered
// `spent`. A failure to issue leaves it unspent.
func redeem(ctx context.Context, spend, id string, spent *oauthError, issue func(context.Context) (*web.Response, error)) (*web.Response, error) {
	var res *web.Response
	err := db.Transaction(ctx, func(ctx context.Context) error {
		result, err := db.Exec(ctx, spend, id)
		if err != nil {
			return err
		}
		if rows, err := result.RowsAffected(); err != nil {
			return err
		} else if rows == 0 {
			return spent
		}
		res, err = issue(ctx)

		return err
	})
	if err != nil {
		return nil, err
	}

	return res, nil
}

var verifierShape = regexp.MustCompile(`^[A-Za-z0-9-._~]{43,128}$`)

// checkVerifier is AuthCodeGrant::validateCodeChallenge.
func checkVerifier(code *php.Object, challenge string, verifier *string) error {
	if verifier == nil {
		return invalidRequest("code_verifier")
	}
	if !verifierShape.MatchString(*verifier) {
		return invalidRequest("code_verifier", "Code Verifier must follow the specifications of RFC-7636.")
	}
	method, has := code.Get("code_challenge_method")
	if !has {
		return nil
	}
	var expected string
	switch textOf(method) {
	case "S256":
		digest := sha256.Sum256([]byte(*verifier))
		expected = base64.RawURLEncoding.EncodeToString(digest[:])
	case "plain":
		expected = *verifier
	default:
		return serverError(fmt.Sprintf("Unsupported code challenge method `%s`", textOf(method)))
	}
	if subtle.ConstantTimeCompare([]byte(expected), []byte(challenge)) != 1 {
		return invalidGrant("Failed to verify `code_verifier`.")
	}

	return nil
}

// refreshToken is league's RefreshTokenGrant::respondToAccessTokenRequest. The old
// access and refresh tokens are revoked (Passport's revokeRefreshTokenAfterUse).
func refreshToken(r *web.Request, g *grantRequest) (*web.Response, error) {
	ctx := r.Context()
	found, err := g.validateClient(ctx, "refresh_token")
	if err != nil {
		return nil, err
	}
	sealed, failure := g.param("refresh_token", nil)
	if failure != nil {
		return nil, failure
	}
	if sealed == nil {
		return nil, invalidRequest("refresh_token")
	}
	opened, err := passport.Open(*sealed, settings.From(ctx).AppKey)
	if err != nil {
		return nil, invalidRefreshToken("Cannot decrypt the refresh token")
	}
	decoded, _ := php.Decode(opened)
	old, _ := decoded.(*php.Object)
	if old == nil {
		old = php.NewObject()
	}
	if issuedTo, isText := old.Values["client_id"].(string); !isText || issuedTo != found.ID {
		return nil, invalidRefreshToken("Token is not linked to client")
	}
	if number(old.Values["expire_time"]) < float64(date.Now(ctx).Unix()) {
		return nil, invalidRefreshToken("Token has expired")
	}
	refreshID := textOf(old.Values["refresh_token_id"])
	live, err := db.Select[int](ctx, `select 1 from public.oauth_refresh_tokens where id = ? and revoked = false`, refreshID)
	if err != nil {
		return nil, err
	}
	if len(live) == 0 {
		return nil, invalidRefreshToken("Token has been revoked")
	}
	held := []string{}
	if list, isList := old.Values["scopes"].(php.List); isList {
		for _, scope := range list {
			held = append(held, textOf(scope))
		}
	}
	joined := strings.Join(held, " ")
	asked, failure := g.param("scope", &joined)
	if failure != nil {
		return nil, failure
	}
	scopes, err := g.scopesOf(asked)
	if err != nil {
		return nil, err
	}
	for _, scope := range scopes {
		if !slices.Contains(held, scope) {
			return nil, invalidScope(scope)
		}
	}
	scopes = g.finalized(scopes, "refresh_token")
	var user *string
	if id := old.Values["user_id"]; id != nil {
		text := textOf(id)
		user = &text
	}

	return redeem(ctx, `update public.oauth_refresh_tokens set revoked = true where id = ? and revoked = false`, refreshID,
		invalidRefreshToken("Token has been revoked"), func(ctx context.Context) (*web.Response, error) {
			if _, err := db.Exec(ctx, `update public.oauth_access_tokens set revoked = true where id = ?`, textOf(old.Values["access_token_id"])); err != nil {
				return nil, err
			}
			if g.signIn {
				if user == nil {
					return nil, noIdentity()
				}

				return issueIdentity(ctx, g, found, *user, scopes, textOf(old.Values["sid"]), "")
			}
			if g.partner && user != nil && slices.Contains(scopes, signin.OpenID) {
				return issueToPartner(ctx, g, found, *user, scopes, signin.Session{}, "")
			}

			return issue(ctx, g, found, user, scopes)
		})
}

// clientCredentials is league's ClientCredentialsGrant: a confidential client's own
// token, with no refresh token.
func clientCredentials(r *web.Request, g *grantRequest) (*web.Response, error) {
	ctx := r.Context()
	found, err := g.validateClient(ctx, "client_credentials")
	if err != nil {
		return nil, err
	}
	if !found.confidential() {
		return nil, invalidClient(g.header)
	}
	asked, failure := g.param("scope", nil)
	if failure != nil {
		return nil, failure
	}
	scopes, err := g.scopesOf(asked)
	if err != nil {
		return nil, err
	}

	return issueOnly(ctx, g, found, nil, g.finalized(scopes, "client_credentials"))
}

// issue gives an access token and, when the client may refresh, a refresh token.
func issue(ctx context.Context, g *grantRequest, to *client, user *string, scopes []string) (*web.Response, error) {
	return issueWith(ctx, g, to, user, scopes, to.supports("refresh_token"), nil)
}

func issueOnly(ctx context.Context, g *grantRequest, to *client, user *string, scopes []string) (*web.Response, error) {
	return issueWith(ctx, g, to, user, scopes, false, nil)
}

// issueWith stores and signs the access token as Passport's repositories and
// league's BearerTokenResponse do, and seals the refresh token.
func issueWith(ctx context.Context, g *grantRequest, to *client, user *string, scopes []string, refresh bool, who *identity) (*web.Response, error) {
	now := date.Now(ctx).UTC()
	id, err := passport.Identifier()
	if err != nil {
		return nil, err
	}
	expires := now.Add(accessLifetime)
	stored := php.List{}
	for _, scope := range scopes {
		stored = append(stored, scope)
	}
	var userID any
	if user != nil {
		userID = *user
	}
	if _, err := db.Exec(ctx, `insert into public.oauth_access_tokens (id, user_id, client_id, scopes, revoked, expires_at, updated_at, created_at) values (?, ?, ?, ?, false, ?, ?, ?)`,
		id, userID, to.ID, php.EncodeStored(stored, false), expires.Format(time.DateTime), now.Format(time.DateTime), now.Format(time.DateTime)); err != nil {
		return nil, err
	}
	subject := to.ID
	if user != nil {
		subject = *user
	}
	signed, err := passport.Sign(passport.Token{Client: to.ID, ID: id, Issued: now, Expires: expires, Subject: subject, Scopes: scopes}, g.key)
	if err != nil {
		return nil, err
	}
	body := ordered("token_type", "Bearer", "expires_in", php.Int(expires.Unix()-now.Unix()), "access_token", signed)
	if who != nil {
		// It may be less than the application asked for, so it is told.
		body.Set("scope", strings.Join(scopes, " "))
		if who.token != "" {
			body.Set("id_token", who.token)
		}
	}
	if refresh {
		refreshID, err := passport.Identifier()
		if err != nil {
			return nil, err
		}
		refreshExpires := now.Add(refreshLifetime)
		if _, err := db.Exec(ctx, `insert into public.oauth_refresh_tokens (id, access_token_id, revoked, expires_at) values (?, ?, false, ?)`,
			refreshID, id, refreshExpires.Format(time.DateTime)); err != nil {
			return nil, err
		}
		payload := ordered("client_id", to.ID, "refresh_token_id", refreshID, "access_token_id", id, "scopes", stored, "user_id", nil, "expire_time", php.Int(refreshExpires.Unix()))
		if user != nil {
			payload.Set("user_id", *user)
		}
		if who != nil && who.sid != "" {
			payload.Set("sid", who.sid)
		}
		sealed, err := passport.Seal([]byte(php.EncodeStored(payload, false)), settings.From(ctx).AppKey)
		if err != nil {
			return nil, err
		}
		body.Set("refresh_token", sealed)
	}

	return web.Text(php.EncodeStored(body, false)).
		WithHeader("Pragma", "no-cache").
		// Symfony adds "private" to what league sends.
		WithHeader("Cache-Control", "no-store, private").
		WithHeader("Content-Type", "application/json; charset=UTF-8"), nil
}

// textOf is PHP's string of a scalar from a decoded payload.
func textOf(value php.Value) string {
	switch value := value.(type) {
	case string:
		return value
	case php.Int:
		return strconv.FormatInt(int64(value), 10)
	case php.Float:
		return php.FormatFloat(float64(value))
	case bool:
		if value {
			return "1"
		}
	}

	return ""
}

// number is a decoded payload's time as PHP compares it.
func number(value php.Value) float64 {
	switch value := value.(type) {
	case php.Int:
		return float64(value)
	case php.Float:
		return float64(value)
	case string:
		parsed, _ := strconv.ParseFloat(strings.TrimSpace(value), 64)

		return parsed
	}

	return 0
}
