package agents

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/administration"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/organizations"
	"app/domain/signin"
	"app/support/api"
	"app/support/input"
	"app/support/passport"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
	"app/support/settings"
	"app/support/stateful"
)

// The PHP application's consent pages (ConsentController): the portal's /connect page reads the request the
// person's browser is holding, then approves it for one of their organizations at an
// access level, or denies it.

const (
	nothingWaiting = "No agent connection is waiting for approval."
	expired        = "This connection request was replaced or has expired. Start it again from your agent."
	// idleDays is how long an unused connection lasts (`agents.connection_idle_days`).
	idleDays = 90
)

// application is the integration application a partner client belongs to.
type application struct {
	ID             int64
	UUID           string
	Name           string
	OrganizationID int64
	RevokedAt      *time.Time
}

// ConsentCurrent answers `GET /v1/agent-authorizations/current` (`consent.current`):
// the request waiting in this browser, and where the person could connect it.
func ConsentCurrent(r *web.Request) *web.Response {
	ctx := r.Context()
	user := authentication.Current(r)
	// Passport keeps the request in the browser session; other clients have none.
	if !stateful.Is(ctx) {
		return api.Message(http.StatusNotFound, nothingWaiting)
	}
	token, hasToken := r.Session().Value[string](tokenKey)
	request, hasRequest := r.Session().Value[pending](requestKey)
	if !hasToken || !hasRequest || request.User != strconv.FormatInt(user.ID, 10) {
		return api.Message(http.StatusNotFound, nothingWaiting)
	}
	if refused, err := notHere(ctx, &request); err != nil {
		return web.Fail(err)
	} else if refused != nil {
		return refused
	}
	names, err := db.Select[string](ctx, `select name from public.oauth_clients where id = ?`, request.Client)
	if err != nil {
		return web.Fail(err)
	}
	partner, refused, err := partnerOf(ctx, &request)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}

	host := returnHost(&request)
	if host == "" {
		return api.Message(http.StatusConflict, "This connection request has no return address. Start it again from your agent.")
	}
	member, err := memberOf(ctx, user)
	if err != nil {
		return web.Fail(err)
	}
	listed, err := organizations.Openable(ctx, user.ID, user.IsSuperAdmin)
	if err != nil {
		return web.Fail(err)
	}
	type organization struct {
		UUID      string  `json:"uuid"`
		Name      string  `json:"name"`
		Available bool    `json:"available"`
		Reason    *string `json:"reason"`
		CanManage bool    `json:"can_manage"`
	}
	shown := []organization{}
	for _, each := range listed {
		if partner != nil && each.ID != partner.OrganizationID {
			continue
		}
		reason, err := unavailable(ctx, member, each, partner)
		if err != nil {
			return web.Fail(err)
		}
		shown = append(shown, organization{UUID: each.UUID, Name: each.Name, Available: reason == nil, Reason: reason,
			CanManage: member.ManageOrganizations || member.Held.In(each.ID, administration.OrganizationUpdate)})
	}

	name := ""
	if len(names) > 0 {
		name = names[0]
	}
	levels := []string{"read", "draft"}
	var shownApplication any
	if partner != nil {
		levels = []string{"operate"}
		shownApplication = map[string]string{"uuid": partner.UUID, "name": partner.Name}
	}

	data := map[string]any{
		"auth_token": token,
		"client": map[string]any{
			"name": name,
			// Registration is dynamic, so an agent's name is its own claim. A partner
			// application's client is named by the organization that made it.
			"self_declared": partner == nil,
			"client_uri":    nil,
		},
		"redirect_host": host,
		"organizations": shown,
		"access_levels": levels,
		"application":   shownApplication,
	}
	// What a partner application also learns of the person (spec 052).
	if learns := signin.Scopes(request.Scopes); slices.Contains(learns, signin.OpenID) {
		data["identity_scopes"] = learns
	}

	return web.JSON(map[string]any{"data": data})
}

// ConsentApprove answers `POST /v1/agent-authorizations/approve` (`consent.approve`):
// the person connects the request's client to one of their organizations, replacing
// any connection they had with it, and the browser is sent back with a code.
func ConsentApprove(r *web.Request) *web.Response {
	ctx := r.Context()
	user := authentication.Current(r)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"auth_token", "required|string"}, {"organization_uuid", "required|uuid"},
		{"access_level", "required|in:read,draft,operate"}}); invalid.Any() {
		return invalid.Response()
	}
	chosen, _ := fields.Get("organization_uuid")
	level, _ := fields.Get("access_level")
	var organization *organizations.Organization
	listed, err := organizations.Openable(ctx, user.ID, user.IsSuperAdmin)
	if err != nil {
		return web.Fail(err)
	}
	for i := range listed {
		if strings.EqualFold(listed[i].UUID, chosen.(string)) {
			organization = &listed[i]
		}
	}
	if organization == nil {
		return api.Message(http.StatusForbidden, "You are not a member of this organization.")
	}
	request, refused := retrieve(r, user, fields)
	if refused != nil {
		return refused
	}
	partner, refused, err := partnerOf(ctx, request)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	if partner == nil {
		if !platformsettings.Effective(ctx).Agents || !organization.AgentAccessEnabled {
			return api.Message(http.StatusForbidden, "Agent access is switched off for this organization.")
		}
		// An AI agent is never connected at a level that acts (ADR-033).
		if level != php.Value("read") && level != php.Value("draft") {
			return api.Refused("access_level", "An AI agent cannot be connected at this access level.")
		}
	} else {
		if partner.OrganizationID != organization.ID {
			return api.Message(http.StatusForbidden, "This application belongs to another organization.")
		}
		if level != php.Value("operate") {
			return api.Refused("access_level", "This application acts for you, at the access level operate.")
		}
		member, err := memberOf(ctx, user)
		if err != nil {
			return web.Fail(err)
		}
		reason, err := unavailable(ctx, member, *organization, partner)
		if err != nil {
			return web.Fail(err)
		}
		switch {
		case reason != nil && *reason == "switched_off":
			return api.Message(http.StatusForbidden, "Partner applications are switched off for this organization.")
		case reason != nil && *reason == "no_permission":
			return api.Message(http.StatusForbidden, "You may not command devices in this organization, so this application cannot act for you.")
		}
	}

	var applicationID *int64
	if partner != nil {
		applicationID = &partner.ID
	}
	err = connect(ctx, user, request, &organization.ID, reachOrganization, level.(string), applicationID, func(ctx context.Context) error {
		if partner == nil {
			return nil
		}

		return audit.Record(ctx, audit.Entry{Action: "partners.connected", Organization: &organization.ID, Actor: &user.ID, SubjectUUID: partner.UUID,
			Details: map[string]any{"application": map[string]any{"uuid": partner.UUID, "name": partner.Name}}})
	})
	if err != nil {
		return web.Fail(err)
	}

	request.User = strconv.FormatInt(user.ID, 10)
	with := []php.Value{}
	if slices.Contains(request.Scopes, signin.OpenID) {
		if at := authentication.ProvedAt(r); !at.IsZero() {
			with = append(with, "auth_time", php.Int(at.Unix()))
		}
		if request.Nonce != nil {
			with = append(with, "nonce", *request.Nonce)
		}
	}
	location, err := issueCode(ctx, request, with...)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]string{"redirect_to": location}})
}

// connect replaces the person's connection with the request's client by a new one, in
// one transaction with what then must be recorded, revoking the old one's tokens. A
// connection across organizations (spec 044) names none.
func connect(ctx context.Context, user *authentication.User, request *pending, organization *int64, reach, level string, application *int64,
	then func(context.Context) error) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).UTC()
		previous, err := db.Select[int64](ctx, `select id from public.agent_connections
			where revoked_at is null and user_id = ? and oauth_client_id = ? for update`, user.ID, request.Client)
		if err != nil {
			return err
		}
		for _, id := range previous {
			if _, err := db.Exec(ctx, `update public.agent_connections set revoked_at = ?, revoked_reason = 'replaced', revoked_by_user_id = ?, updated_at = ?
				where id = ? and revoked_at is null`, now.Format(time.DateTime), user.ID, now.Format(time.DateTime), id); err != nil {
				return err
			}
			if err := revokeTokens(ctx, user.ID, request.Client); err != nil {
				return err
			}
		}
		_, err = db.Exec(ctx, `insert into public.agent_connections
			(uuid, user_id, organization_id, oauth_client_id, access_level, integration_application_id, reach, expires_at, created_at, updated_at)
			values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, uuid4(), user.ID, organization, request.Client, level,
			application, reach, now.AddDate(0, 0, idleDays).Format(time.DateTime), now.Format(time.DateTime), now.Format(time.DateTime))
		if err != nil || then == nil {
			return err
		}

		return then(ctx)
	})
}

// ConsentApproveAll answers `POST /v1/agent-authorizations/approve-all`
// (`consent.approveAll`, spec 044): the person connects the request's agent to every
// organization they can open, now and later, at read or draft; every organization for a
// super administrator. A partner application connects one organization only.
func ConsentApproveAll(r *web.Request) *web.Response {
	ctx := r.Context()
	user := authentication.Current(r)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"auth_token", "required|string"}, {"access_level", "required|in:read,draft"}}); invalid.Any() {
		return invalid.Response()
	}
	level, _ := fields.Get("access_level")
	request, refused := retrieve(r, user, fields)
	if refused != nil {
		return refused
	}
	partner, refused, err := partnerOf(ctx, request)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	if partner != nil {
		return api.Message(http.StatusForbidden, "This application acts for you in one organization. Choose it to connect.")
	}
	reach := reachMember
	if user.IsSuperAdmin {
		reach = reachPlatform
	}
	if err := connect(ctx, user, request, nil, reach, level.(string), nil, nil); err != nil {
		return web.Fail(err)
	}
	request.User = strconv.FormatInt(user.ID, 10)
	location, err := issueCode(ctx, request)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": map[string]string{"redirect_to": location}})
}

// ConsentDeny answers `POST /v1/agent-authorizations/deny` (`consent.deny`): the
// browser is sent back with access_denied.
func ConsentDeny(r *web.Request) *web.Response {
	user := authentication.Current(r)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"auth_token", "required|string"}}); invalid.Any() {
		return invalid.Response()
	}
	request, refused := retrieve(r, user, fields)
	if refused != nil {
		return refused
	}
	denied := makeRedirect(request.final(), request.stateOf())
	separator := "?"
	if strings.Contains(denied, "?") {
		separator = "&"
	}
	location := denied + separator + buildQuery(ordered("error", "access_denied",
		"error_description", "The resource owner or authorization server denied the request.", "hint", "The user denied the request"), false)

	return web.JSON(map[string]any{"data": map[string]string{"redirect_to": location}})
}

// retrieve is Passport's getAuthRequestFromSession, as the PHP application answers its
// failures: the token must be the one this browser was given, and is used up either way.
func retrieve(r *web.Request, user *authentication.User, fields *php.Object) (*pending, *web.Response) {
	if !stateful.Is(r.Context()) {
		return nil, api.Message(http.StatusNotFound, nothingWaiting)
	}
	given, _ := fields.Get("auth_token")
	token, hasToken := r.Session().Pull[string](tokenKey)
	if text, isText := given.(string); !isText || text == "" || !hasToken || token != text {
		r.Session().Forget(tokenKey, requestKey)

		return nil, api.Message(http.StatusConflict, expired)
	}
	request, has := r.Session().Pull[pending](requestKey)
	if !has {
		return nil, api.Message(http.StatusNotFound, nothingWaiting)
	}
	if request.User != strconv.FormatInt(user.ID, 10) {
		return nil, api.Message(http.StatusConflict, "This connection request was started by someone else. Start it again from your agent.")
	}
	if refused, err := notHere(r.Context(), &request); err != nil {
		return nil, web.Fail(err)
	} else if refused != nil {
		return nil, refused
	}

	return &request, nil
}

// notHere refuses the request of a sign-in application (ADR-079): it only learns who the
// person is, so it is never connected as an agent or a partner application is.
func notHere(ctx context.Context, request *pending) (*web.Response, error) {
	kind, err := signin.KindOf(ctx, request.Client)
	if err != nil || kind != signin.Application {
		return nil, err
	}

	return api.Message(http.StatusNotFound, nothingWaiting), nil
}

// partnerOf is the integration application whose client the request is for, if any,
// refusing what the deployment does not offer.
func partnerOf(ctx context.Context, request *pending) (*application, *web.Response, error) {
	found, err := db.Select[application](ctx, `select id, uuid::text as uuid, name, organization_id, revoked_at
		from public.integration_applications where oauth_client_id = ? limit 1`, request.Client)
	if err != nil {
		return nil, nil, err
	}
	deployment := platformsettings.Effective(ctx)
	if len(found) == 0 {
		if !deployment.Agents {
			return nil, api.Message(http.StatusNotFound, "Agent access is not available on this platform."), nil
		}

		return nil, nil, nil
	}
	if !deployment.Partners {
		return nil, api.Message(http.StatusNotFound, "Partner applications are not available on this platform."), nil
	}
	if found[0].RevokedAt != nil {
		return nil, api.Message(http.StatusConflict, "This application was revoked by its organization and can no longer be connected."), nil
	}

	return &found[0], nil, nil
}

// unavailable says why the person cannot connect the request in an organization they
// belong to, or nil.
func unavailable(ctx context.Context, member organizations.Member, organization organizations.Organization, partner *application) (*string, error) {
	reason := func(text string) (*string, error) { return &text, nil }
	if partner == nil {
		if organization.AgentAccessEnabled {
			return nil, nil
		}

		return reason("switched_off")
	}
	enabled, err := db.Select[bool](ctx, `select partner_connections_enabled from public.organizations where id = ?`, organization.ID)
	if err != nil {
		return nil, err
	}
	switch {
	case !platformsettings.Effective(ctx).Partners || len(enabled) == 0 || !enabled[0]:
		return reason("switched_off")
	case !member.Super && !member.Held.In(organization.ID, authorization.DeviceCommand):
		return reason("no_permission")
	}

	return nil, nil
}

// memberOf is the person as the consent page weighs them: whether they administer any
// organization, and what they hold in each of theirs.
func memberOf(ctx context.Context, user *authentication.User) (organizations.Member, error) {
	member := organizations.Member{Super: user.IsSuperAdmin, ManageOrganizations: user.IsSuperAdmin}
	if !user.IsSuperAdmin {
		platform, err := authorization.Platform(ctx, user.ID)
		if err != nil {
			return member, err
		}
		member.ManageOrganizations = platform[authorization.PlatformManageOrganizations]
	}
	held, err := authorization.HeldBy(ctx, user.ID)
	member.Held = held

	return member, err
}

// returnHost is the host the person will be sent back to.
func returnHost(request *pending) string {
	parsed, err := url.Parse(request.final())
	if err != nil {
		return ""
	}

	return parsed.Hostname()
}

// revokeTokens is AgentConnection::revokeTokens: every token the person holds for the
// client, and their refresh tokens.
func revokeTokens(ctx context.Context, user int64, client string) error {
	if _, err := db.Exec(ctx, `update public.oauth_refresh_tokens set revoked = true
		where access_token_id in (select id from public.oauth_access_tokens where user_id = ? and client_id = ?)`, user, client); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `update public.oauth_access_tokens set revoked = true where user_id = ? and client_id = ?`, user, client)

	return err
}

// issueCode is AuthCodeGrant::completeAuthorizationRequest for an approved request: a
// code stored as Passport stores it, sealed as league seals it, and the address the
// browser goes back to with it. with is what a sign-in application's code carries besides.
func issueCode(ctx context.Context, request *pending, with ...php.Value) (string, error) {
	id, err := passport.Identifier()
	if err != nil {
		return "", err
	}
	now := date.Now(ctx).UTC()
	expires := now.Add(codeLifetime)
	scopes := php.List{}
	for _, scope := range request.Scopes {
		scopes = append(scopes, scope)
	}
	if _, err := db.Exec(ctx, `insert into public.oauth_auth_codes (id, user_id, client_id, scopes, revoked, expires_at) values (?, ?, ?, ?, false, ?)`,
		id, request.User, request.Client, php.EncodeStored(scopes, false), expires.Format(time.DateTime)); err != nil {
		return "", err
	}
	var redirect, challenge, method php.Value
	if request.Redirect != nil {
		redirect = *request.Redirect
	}
	if request.Challenge != nil {
		challenge, method = *request.Challenge, *request.Method
	}
	payload := ordered("client_id", request.Client, "redirect_uri", redirect, "auth_code_id", id, "scopes", scopes,
		"user_id", request.User, "expire_time", php.Int(expires.Unix()), "code_challenge", challenge, "code_challenge_method", method)
	for i := 0; i+1 < len(with); i += 2 {
		payload.Set(with[i].(string), with[i+1])
	}
	code, err := passport.Seal([]byte(php.EncodeStored(payload, false)), settings.From(ctx).AppKey)
	if err != nil {
		return "", err
	}
	params := ordered("code", code)
	if request.State != nil {
		params.Set("state", *request.State)
	}

	return makeRedirect(request.final(), params), nil
}
