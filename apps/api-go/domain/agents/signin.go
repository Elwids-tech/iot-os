package agents

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/signin"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
	"app/support/stateful"
)

// A sign-in application at the authorization endpoint (spec 052, ADR-079): OpenID
// Connect's authorization code flow. The person signs in on the portal, agrees once on
// its /authorize page, and from then on goes straight back to the application. Who is
// admitted, and what was agreed, is domain/signin's to say.

// The session keys a sign-in application's request waits under, and the sign-ins this
// browser made.
const (
	signInTokenKey   = "signInToken"
	signInRequestKey = "signInRequest"
	signInAskedKey   = "signInAsked"
	signInsKey       = "signIns"
)

const (
	nothingToSignIn = "No sign-in is waiting for approval."
	signInExpired   = "This sign-in was replaced or has expired. Start it again from the application."
)

// asked is a request the person was sent to prove who they are for, and when.
type asked struct {
	For string `json:"for"`
	At  int64  `json:"at"`
}

// authorizeSignIn answers an authorization request of a sign-in application, or nil when
// it is another kind of client's.
func authorizeSignIn(r *web.Request) *web.Response {
	ctx := r.Context()
	on := settings.From(ctx)
	query := inputOf(r).query
	client, _ := query.Values["client_id"].(string)
	var app *signin.App
	var err error
	if api.IsUUID(client) {
		if app, err = signin.ByClient(ctx, client); err != nil {
			return web.Fail(err)
		}
	}
	if app == nil {
		// Its own refusals are the agents' as before; a person sent here by an application
		// that was removed gets a page that says so.
		scope, _ := query.Values["scope"].(string)
		if on.SignInApps && !r.ExpectsJSON() && slices.Contains(strings.Fields(scope), signin.OpenID) {
			found, err := activeClient(ctx, client)
			if err != nil {
				return web.Fail(err)
			}
			if found == nil {
				return signInProblem(r, "unknown_application")
			}
		}
		if !on.Agents && !on.Partners {
			return notAvailable()
		}

		return nil
	}
	if !on.SignInApps {
		return signin.NotOffered()
	}
	if app.Off {
		return signInProblem(r, signin.ApplicationOff)
	}
	registered, err := activeClient(ctx, client)
	if err != nil {
		return web.Fail(err)
	}
	if registered == nil {
		return signInProblem(r, signin.ApplicationOff)
	}

	// Until the return address is known to be the application's, nothing is sent to it.
	redirect, _ := query.Values["redirect_uri"].(string)
	if redirect == "" || !returnAllowed(redirect, registered.redirects()) {
		return signInProblem(r, "return_address")
	}
	request := &pending{Client: registered.ID, Registered: registered.redirects(), Redirect: &redirect}
	if state, given := query.Values["state"].(string); given {
		request.State = &state
	}
	if refused := request.readSignIn(query, registered); refused != nil {
		return redirectPage(request.failed(refused[0], refused[1]), false)
	}
	maxAge, limited := int64(0), false
	if text, given := query.Values["max_age"].(string); given {
		if maxAge, err = strconv.ParseInt(text, 10, 64); err != nil || maxAge < 0 {
			return redirectPage(request.failed("invalid_request", "max_age must be a number of seconds."), false)
		}
		limited = true
	}

	prompt := promptsOf(query.Values["prompt"])
	silent := slices.Contains(prompt, "none")
	user := authentication.Current(r)
	if user == nil {
		if silent {
			return redirectPage(request.failed("login_required", "The person is not signed in."), false)
		}
		rememberAsking(r)

		return redirectPage(portalPage(r, "/authorize")+"?"+buildQuery(ordered("return", fullURL(r)), false), true)
	}
	if silent {
		// Everyone else was sent to set it up before this was reached (SetUpFirst).
		owed, err := authentication.SetUpRequired(ctx, user)
		if err != nil {
			return web.Fail(err)
		}
		if owed {
			return redirectPage(request.failed("interaction_required", "The person must set up two-step sign-in first."), false)
		}
	}

	proved := authentication.ProvedAt(r)
	again := slices.Contains(prompt, "login") || limited && (proved.IsZero() || date.Now(ctx).Unix()-proved.Unix() > maxAge)
	if held, _ := r.Session().Value[asked](signInAskedKey); again && held.For == fullURL(r) && held.At > 0 && proved.Unix() >= held.At {
		again = false
	}
	if again {
		if silent {
			return redirectPage(request.failed("login_required", "The person must sign in again."), false)
		}
		rememberAsking(r)

		return redirectPage(portalPage(r, "/authorize")+"?"+buildQuery(ordered("again", "1", "return", fullURL(r)), false), true)
	}
	r.Session().Forget(signInAskedKey)

	request.User = strconv.FormatInt(user.ID, 10)
	if request.Refusal, err = signin.Refusal(ctx, app, user.ID); err != nil {
		return web.Fail(err)
	}
	if request.Refusal != "" {
		if err := app.Record(ctx, "sign_in.refused", user.ID, map[string]any{"reason": request.Refusal}); err != nil {
			return web.Fail(err)
		}
		if silent {
			return redirectPage(request.failed("access_denied", "The person may not sign in to this application."), false)
		}

		return askSignIn(r, request)
	}
	approved := app.Trusted
	if !approved {
		if approved, err = signin.Approved(ctx, app, user.ID, request.Scopes); err != nil {
			return web.Fail(err)
		}
	}
	if approved && !slices.Contains(prompt, "consent") && !slices.Contains(prompt, "select_account") {
		location, err := signInTo(r, app, user, request, app.Trusted)
		if err != nil {
			return web.Fail(err)
		}

		return redirectPage(location, false)
	}
	if silent {
		return redirectPage(request.failed("consent_required", "The person has not approved this application."), false)
	}

	return askSignIn(r, request)
}

// signInSilently is a sign-in application's request that may show no page.
func signInSilently(r *web.Request) bool {
	if !slices.Contains(promptsOf(inputOf(r).query.Values["prompt"]), "none") {
		return false
	}
	client, _ := inputOf(r).query.Values["client_id"].(string)
	if !api.IsUUID(client) {
		return false
	}
	kind, err := signin.KindOf(r.Context(), client)

	return err == nil && kind == signin.Application
}

// readSignIn reads what the application asks, or answers the error and its reason to send
// back to it.
func (p *pending) readSignIn(query *php.Object, registered *client) []string {
	text := func(name string) string {
		value, _ := query.Values[name].(string)

		return value
	}
	switch {
	case text("request") != "":
		return []string{"request_not_supported", "The request parameter is not supported."}
	case text("request_uri") != "":
		return []string{"request_uri_not_supported", "The request_uri parameter is not supported."}
	case text("response_type") == "":
		return []string{"invalid_request", "response_type is required."}
	case text("response_type") != "code":
		return []string{"unsupported_response_type", "Only the code response type is supported."}
	case text("response_mode") != "" && text("response_mode") != "query":
		return []string{"invalid_request", "Only the query response mode is supported."}
	}
	if p.Scopes = signin.Scopes(strings.Fields(text("scope"))); !slices.Contains(p.Scopes, signin.OpenID) {
		return []string{"invalid_scope", "The openid scope is required."}
	}
	if nonce := text("nonce"); nonce != "" {
		p.Nonce = &nonce
	}
	challenge, method := text("code_challenge"), text("code_challenge_method")
	switch {
	case challenge == "" && method != "":
		return []string{"invalid_request", "code_challenge is required with code_challenge_method."}
	case challenge == "" && !registered.confidential():
		return []string{"invalid_request", "code_challenge is required for an application without a secret."}
	case challenge == "":
		return nil
	case method != "S256":
		return []string{"invalid_request", "code_challenge_method must be S256."}
	case !challengeShape.MatchString(challenge):
		return []string{"invalid_request", "code_challenge is not a valid S256 challenge."}
	}
	p.Challenge, p.Method = &challenge, &method

	return nil
}

// failed is the application's return address with an error.
func (p *pending) failed(kind, why string) string {
	params := ordered("error", kind, "error_description", why)
	if p.State != nil {
		params.Set("state", *p.State)
	}

	return makeRedirect(p.final(), params)
}

// signInProblem is the portal's page for a request that has nowhere to go back to.
func signInProblem(r *web.Request, problem string) *web.Response {
	return redirectPage(portalPage(r, "/authorize")+"?"+buildQuery(ordered("problem", problem), false), true)
}

// rememberAsking notes that the person is sent to prove who they are for this request, so
// coming back having done so is not asked again.
func rememberAsking(r *web.Request) {
	r.Session().Put(signInAskedKey, asked{For: fullURL(r), At: date.Now(r).Unix()})
}

// askSignIn keeps the request for the portal's page and sends the person there.
func askSignIn(r *web.Request, request *pending) *web.Response {
	token, err := randomText(32)
	if err != nil {
		return web.Fail(err)
	}
	request.Again = againURL(r)
	r.Session().Put(signInTokenKey, token)
	r.Session().Put(signInRequestKey, request)

	return redirectPage(portalPage(r, "/authorize"), true)
}

// againURL is the request's own address for someone else to start it with: whoever signs
// in has just proved who they are and chosen their account.
func againURL(r *web.Request) string {
	address := fullURL(r)
	base, query, _ := strings.Cut(address, "?")
	kept := []string{}
	for _, pair := range strings.Split(query, "&") {
		if pair != "prompt=login" && pair != "prompt=select_account" {
			kept = append(kept, pair)
		}
	}

	return base + "?" + strings.Join(kept, "&")
}

// signInTo gives the application a code for the person, in the sign-in this browser has
// with it or a new one, and says where the browser goes back to.
func signInTo(r *web.Request, app *signin.App, user *authentication.User, request *pending, agree bool) (string, error) {
	held, _ := r.Session().Value[[]string](signInsKey)
	var location string
	var session signin.Session
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		if agree {
			if err := signin.Approve(ctx, app, user.ID, request.Scopes); err != nil {
				return err
			}
			// Nobody is asked about an application the platform trusts.
			if !app.Trusted {
				if err := app.Record(ctx, "sign_in.approved", user.ID, map[string]any{"scopes": request.Scopes}); err != nil {
					return err
				}
			}
		}
		var begun bool
		var err error
		if session, begun, err = signin.Begin(ctx, app, user.ID, held, authentication.ProvedAt(r), authentication.KeptSignInOf(r)); err != nil {
			return err
		}
		if begun {
			if err := app.Record(ctx, "sign_in.signed_in", user.ID, nil); err != nil {
				return err
			}
		}
		with := []php.Value{"sid", session.SID}
		if request.Nonce != nil {
			with = append(with, "nonce", *request.Nonce)
		}
		location, err = issueCode(ctx, request, with...)

		return err
	})
	if err != nil {
		return "", err
	}
	if !slices.Contains(held, session.SID) {
		r.Session().Put(signInsKey, append(held, session.SID))
	}

	return location, nil
}

// SignInCurrent answers `GET /v1/sign-in-authorizations/current`
// (`signInAuthorization.current`): the application waiting in this browser, and what it
// will learn, or why the person is not let in.
func SignInCurrent(r *web.Request) *web.Response {
	ctx := r.Context()
	if !settings.From(ctx).SignInApps {
		return signin.NotOffered()
	}
	user := authentication.Current(r)
	if !stateful.Is(ctx) {
		return api.Message(http.StatusNotFound, nothingToSignIn)
	}
	token, hasToken := r.Session().Value[string](signInTokenKey)
	request, hasRequest := r.Session().Value[pending](signInRequestKey)
	if !hasToken || !hasRequest || request.User != strconv.FormatInt(user.ID, 10) {
		return api.Message(http.StatusNotFound, nothingToSignIn)
	}
	app, err := signin.ByClient(ctx, request.Client)
	if err != nil {
		return web.Fail(err)
	}
	if app == nil {
		return api.Message(http.StatusNotFound, nothingToSignIn)
	}
	refusal, err := signin.Refusal(ctx, app, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	var reason *string
	if refusal != "" {
		reason = &refusal
	}

	return web.JSON(map[string]any{"data": map[string]any{
		"auth_token": token,
		"application": map[string]any{
			"name": app.Name,
			// Null for an application of the platform.
			"organization": app.Organization,
		},
		"redirect_host": returnHost(&request),
		"scopes":        request.Scopes,
		"refusal":       reason,
		"again_url":     request.Again,
	}})
}

// SignInApprove answers `POST /v1/sign-in-authorizations/approve`
// (`signInAuthorization.approve`): the person agrees, and goes back with a code.
func SignInApprove(r *web.Request) *web.Response {
	user, request, refused := waitingSignIn(r)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	app, err := signin.ByClient(ctx, request.Client)
	if err != nil {
		return web.Fail(err)
	}
	if app == nil {
		return api.Message(http.StatusConflict, signInExpired)
	}
	refusal, err := signin.Refusal(ctx, app, user.ID)
	switch {
	case err != nil:
		return web.Fail(err)
	case refusal == signin.ApplicationOff:
		return api.Message(http.StatusForbidden, "This application is turned off.")
	case refusal != "":
		return api.Message(http.StatusForbidden, "Only members of its organization can sign in to this application.")
	}
	location, err := signInTo(r, app, user, request, true)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]string{"redirect_to": location}})
}

// SignInDeny answers `POST /v1/sign-in-authorizations/deny` (`signInAuthorization.deny`):
// the person goes back with access_denied.
func SignInDeny(r *web.Request) *web.Response {
	_, request, refused := waitingSignIn(r)
	if refused != nil {
		return refused
	}

	return web.JSON(map[string]any{"data": map[string]string{"redirect_to": request.failed("access_denied", "The person did not sign in.")}})
}

// waitingSignIn takes the request this browser is holding, which the page's token must
// name; it is used up either way.
func waitingSignIn(r *web.Request) (*authentication.User, *pending, *web.Response) {
	if !settings.From(r.Context()).SignInApps {
		return nil, nil, signin.NotOffered()
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"auth_token", "required|string"}}); invalid.Any() {
		return nil, nil, invalid.Response()
	}
	if !stateful.Is(r.Context()) {
		return nil, nil, api.Message(http.StatusNotFound, nothingToSignIn)
	}
	user := authentication.Current(r)
	token, hasToken := r.Session().Pull[string](signInTokenKey)
	request, hasRequest := r.Session().Pull[pending](signInRequestKey)
	switch {
	case !hasRequest:
		return nil, nil, api.Message(http.StatusNotFound, nothingToSignIn)
	case !hasToken || php.Value(token) != fields.Values["auth_token"], request.User != strconv.FormatInt(user.ID, 10):
		return nil, nil, api.Message(http.StatusConflict, signInExpired)
	}

	return user, &request, nil
}
