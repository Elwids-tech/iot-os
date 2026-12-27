package signin

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/signin/ending"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
)

// applicationLimit is how many sign-in applications one organization may have.
const applicationLimit = 50

// registered is an application as those who manage it read it.
type registered struct {
	ID           int64
	UUID         string
	Name         string
	Client       string
	Confidential bool
	RedirectURIs string `db:"redirect_uris"`
	// AfterSignOut are the addresses a person may go back to from signing out here.
	AfterSignOut string `db:"after_sign_out"`
	// NoticeAddress is told of sign-outs.
	NoticeAddress *string `db:"notice_address"`
	// The latest notice that was tried.
	NoticeStatus *string    `db:"notice_status"`
	NoticeAnswer *int       `db:"notice_answer"`
	NoticeOf     *time.Time `db:"notice_of"`
	Off          bool
	// Stopped is off by the platform, for an organization's application.
	Stopped        bool `db:"stopped_by_platform"`
	Trusted        bool
	OrganizationID *int64
	Revision       int64
	CreatedAt      time.Time
}

const registeredColumns = `a.id, a.uuid::text as uuid, a.name, a.oauth_client_id::text as client, c.secret is not null as confidential,
	c.redirect_uris, a.post_logout_redirect_uris::text as after_sign_out, a.backchannel_logout_uri as notice_address, told.status as notice_status,
	told.last_status as notice_answer, told.created_at as notice_of, a.disabled_at is not null as off, a.stopped_by_platform, a.trusted, a.organization_id, a.revision, a.created_at`

// registeredFrom is what they are read from.
const registeredFrom = ` from public.sign_in_applications a join public.oauth_clients c on c.id = a.oauth_client_id
	left join lateral (select n.status, n.last_status, n.created_at from public.sign_in_notices n
		where n.sign_in_application_id = a.id and n.attempts > 0 order by n.created_at desc, n.id desc limit 1) told on true`

// view is an application in an answer.
type view struct {
	UUID         string   `json:"uuid"`
	Name         string   `json:"name"`
	Issuer       string   `json:"issuer"`
	ClientID     string   `json:"client_id"`
	Confidential bool     `json:"confidential"`
	RedirectURIs []string `json:"redirect_uris"`
	// AfterSignOut are where a person may go back to from signing out here.
	AfterSignOut []string `json:"post_logout_redirect_uris"`
	// NoticeAddress is told when somebody's sign-in ends.
	NoticeAddress *string `json:"backchannel_logout_uri"`
	// NoticeFailure is the latest notice while it is not delivered.
	NoticeFailure *noticeFailure `json:"sign_out_notice_failure"`
	Enabled       bool           `json:"enabled"`
	// StoppedByPlatform is off until the platform turns it on again.
	StoppedByPlatform bool   `json:"stopped_by_platform"`
	Revision          int64  `json:"revision"`
	CreatedAt         string `json:"created_at"`
	// ClientSecret is in the answer that made it and in no other.
	ClientSecret *string `json:"client_secret,omitempty"`
}

// noticeFailure is a sign-out an application was not told of.
type noticeFailure struct {
	// Answer is the status it gave; null when it did not answer.
	Answer    *int   `json:"http_status"`
	SignedOut string `json:"signed_out_at"`
	Retrying  bool   `json:"retrying"`
}

func (a registered) view(ctx context.Context) view {
	returns, after := []string{}, []string{}
	_ = json.Unmarshal([]byte(a.RedirectURIs), &returns)
	_ = json.Unmarshal([]byte(a.AfterSignOut), &after)
	var failure *noticeFailure
	if a.NoticeAddress != nil && a.NoticeStatus != nil && *a.NoticeStatus != "delivered" {
		failure = &noticeFailure{Answer: a.NoticeAnswer, SignedOut: api.Time(*a.NoticeOf), Retrying: *a.NoticeStatus == "pending"}
	}

	return view{AfterSignOut: after, NoticeAddress: a.NoticeAddress, NoticeFailure: failure, UUID: a.UUID, Name: a.Name, Issuer: Issuer(ctx), ClientID: a.Client, Confidential: a.Confidential, RedirectURIs: returns,
		Enabled: !a.Off, StoppedByPlatform: a.Stopped, Revision: a.Revision, CreatedAt: api.Time(a.CreatedAt)}
}

// managing is who may manage the organization's sign-in applications, while the
// deployment offers them.
func managing(r *web.Request) *web.Response {
	if !platformsettings.Effective(r.Context()).SignInApps {
		return NotOffered()
	}
	if !access.In(r.Context()).Can(authorization.SignInManage) {
		return api.Message(http.StatusForbidden, "")
	}

	return nil
}

// Index answers `GET .../sign-in-applications`.
func Index(r *web.Request) *web.Response {
	if refused := managing(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	found, err := db.Select[registered](ctx, `select `+registeredColumns+registeredFrom+` where a.organization_id = ? order by lower(a.name), a.id`, access.In(ctx).OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	shown := make([]view, len(found))
	for i, each := range found {
		shown[i] = each.view(ctx)
	}

	return web.JSON(map[string]any{"data": shown})
}

// registering are the rules of a new application.
var registering = [][2]string{{"name", "required|string|max:100"}, {"confidential", "required|boolean"},
	{"redirect_uris", "required|array|min:1|max:5"}, {"redirect_uris.*", "required|string|max:2000|distinct|return_address"}, signOutRules[0], signOutRules[1], signOutRules[2]}

// signOutRules are those of what an application says about signing out.
var signOutRules = [3][2]string{{"post_logout_redirect_uris", "sometimes|array|max:5"}, {"post_logout_redirect_uris.*", "required|string|max:2000|distinct|return_address"},
	{"backchannel_logout_uri", "sometimes|nullable|string|max:2000"}}

// wanted is an application to register.
type wanted struct {
	name         string
	confidential bool
	returns      []string
	afterSignOut []string
	notice       *string
	trusted      bool
}

// wantedIn reads and checks a registration.
func wantedIn(fields *php.Object, more ...[2]string) (wanted, *web.Response) {
	invalid := rules.Validate(fields, append(slices.Clone(registering), more...))
	if invalid.Any() {
		return wanted{}, invalid.Response()
	}
	name, _ := fields.Values["name"].(string)
	asked := wanted{name: name, confidential: input.Bool(fields.Values["confidential"]), returns: addresses(fields.Values["redirect_uris"]),
		afterSignOut: addresses(fields.Values["post_logout_redirect_uris"]), notice: noticeIn(fields)}

	return asked, noticeRefused(asked.notice, asked.returns)
}

// noticeIn is the sign-out notice address given, or nil for none.
func noticeIn(fields *php.Object) *string {
	if address, _ := fields.Values["backchannel_logout_uri"].(string); address != "" {
		return &address
	}

	return nil
}

func noticeRefused(address *string, returns []string) *web.Response {
	if address == nil {
		return nil
	}
	problem := noticeProblem(*address, returns)
	if problem == "" {
		return nil
	}

	return api.Refused("backchannel_logout_uri", problem)
}

// Store answers `POST .../sign-in-applications`: the application and its client, whose
// secret is in this answer only. An application that cannot keep a secret gets none.
func Store(r *web.Request) *web.Response {
	if refused := managing(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	asked, refused := wantedIn(input.JSON(r))
	if refused != nil {
		return refused
	}
	made, secret, refused, err := register(ctx, &in.OrganizationID, in.User.ID, asked)
	switch {
	case err != nil:
		return web.Fail(err)
	case refused != nil:
		return refused
	}
	shown := made.view(ctx)
	shown.ClientSecret = secret

	return web.JSON(map[string]any{"data": shown}).WithStatus(http.StatusCreated)
}

// The words of an application that is not there, and of one somebody else changed.
const (
	noApplication      = "This sign-in app is not here any more."
	changedApplication = "This sign-in app was changed by someone else. Reload it and try again."
)

// scope is whose applications a request manages: an organization's, or, for the
// platform, every one, of which it may only turn an organization's off.
type scope struct {
	organization *int64
	actor        int64
	platform     bool
	// super is a super administrator, who alone manages what the platform trusts.
	super bool
}

// organizationScope is the request's organization.
func organizationScope(r *web.Request) scope {
	in := access.In(r.Context())

	return scope{organization: &in.OrganizationID, actor: in.User.ID}
}

// lock is the application a path names, locked, while it is at the revision the request
// was made for; revision 0 is any.
func (s scope) lock(ctx context.Context, uuid string, revision int64) (registered, error) {
	if !api.IsUUID(uuid) {
		return registered{}, input.Refuse(api.Message(http.StatusNotFound, noApplication))
	}
	found, err := db.Select[registered](ctx, `select `+registeredColumns+registeredFrom+` where a.uuid = ? and (? or a.organization_id = ?::bigint) for update of a`, uuid, s.platform, s.organization)
	switch {
	case err != nil:
		return registered{}, err
	case len(found) == 0:
		return registered{}, input.Refuse(api.Message(http.StatusNotFound, noApplication))
	case revision > 0 && found[0].Revision != revision:
		return registered{}, input.Refuse(api.Message(http.StatusConflict, changedApplication))
	}

	return found[0], nil
}

// owned refuses the platform a change that is an organization's to make, and anyone but a
// super administrator one to an application nobody is asked about.
func (s scope) owned(held registered) error {
	switch {
	case s.platform && held.OrganizationID != nil:
		return input.Refuse(api.Message(http.StatusForbidden, "Only its organization can change this sign-in app. You can turn it off."))
	case held.Trusted && !s.super:
		return input.Refuse(api.Message(http.StatusForbidden, "Only a super administrator can change an app that signs people in without asking."))
	}

	return nil
}

// again is an application read after it was changed.
func again(ctx context.Context, id int64) (registered, error) {
	return db.SelectOne[registered](ctx, `select `+registeredColumns+registeredFrom+` where a.id = ?`, id)
}

// refusalOf is the answer a change ended with, or nil when it was made.
func refusalOf(err error) *web.Response {
	if err == nil {
		return nil
	}
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}

	return web.Fail(err)
}

// Update answers `PATCH .../sign-in-applications/{signInApplication}`: its name and return
// addresses, and whether people can sign in to it.
func Update(r *web.Request) *web.Response {
	if refused := managing(r); refused != nil {
		return refused
	}

	return organizationScope(r).update(r)
}

func (s scope) update(r *web.Request) *web.Response {
	changed, answer := s.change(r)
	if answer != nil {
		return answer
	}

	return web.JSON(map[string]any{"data": changed.view(r.Context())})
}

// change is update without its answer: the application changed, or the refusal.
func (s scope) change(r *web.Request) (registered, *web.Response) {
	ctx := r.Context()
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:1"}, {"name", "sometimes|required|string|max:100"},
		{"redirect_uris", "sometimes|required|array|min:1|max:5"}, {"redirect_uris.*", "required|string|max:2000|distinct|return_address"},
		signOutRules[0], signOutRules[1], signOutRules[2], {"enabled", "sometimes|required|boolean"}}); invalid.Any() {
		return registered{}, invalid.Response()
	}
	var changed registered
	err := db.Transaction(ctx, func(ctx context.Context) error {
		held, err := s.lock(ctx, r.PathValue("signInApplication"), rules.Whole(fields.Values["revision"]))
		if err != nil {
			return err
		}
		_, named := fields.Values["name"]
		_, returned := fields.Values["redirect_uris"]
		_, after := fields.Values["post_logout_redirect_uris"]
		_, noticed := fields.Values["backchannel_logout_uri"]
		if named || returned || after || noticed || held.OrganizationID == nil {
			if err := s.owned(held); err != nil {
				return err
			}
		}
		at := now(ctx)
		details := map[string]any{}
		shown := held.view(ctx)
		if name, given := fields.Values["name"].(string); given && name != held.Name {
			details["name"] = name
			if _, err := db.Exec(ctx, `update public.sign_in_applications set name = ? where id = ?`, name, held.ID); err != nil {
				return err
			}
		}
		if value, given := fields.Values["redirect_uris"]; given {
			if returns := addresses(value); !slices.Equal(returns, shown.RedirectURIs) {
				shown.RedirectURIs = returns
				listed, err := json.Marshal(returns)
				if err != nil {
					return err
				}
				details["redirect_uris"] = returns
				if _, err := db.Exec(ctx, `update public.oauth_clients set redirect_uris = ? where id = ?`, string(listed), held.Client); err != nil {
					return err
				}
			}
		}
		if after := addresses(fields.Values["post_logout_redirect_uris"]); fields.Values["post_logout_redirect_uris"] != nil && !slices.Equal(after, shown.AfterSignOut) {
			listed, err := json.Marshal(after)
			if err != nil {
				return err
			}
			details["post_logout_redirect_uris"] = after
			if _, err := db.Exec(ctx, `update public.sign_in_applications set post_logout_redirect_uris = ?::jsonb where id = ?`, string(listed), held.ID); err != nil {
				return err
			}
		}
		address := held.NoticeAddress
		if noticed {
			address = noticeIn(fields)
		}
		// Changed return addresses may leave the notice address behind.
		if noticed || returned {
			if refused := noticeRefused(address, shown.RedirectURIs); refused != nil {
				return input.Refuse(refused)
			}
		}
		if noticed && value(address) != value(held.NoticeAddress) {
			details["backchannel_logout_uri"] = address
			if _, err := db.Exec(ctx, `update public.sign_in_applications set backchannel_logout_uri = ? where id = ?`, address, held.ID); err != nil {
				return err
			}
		}
		if _, err := db.Exec(ctx, `update public.oauth_clients set name = (select name from public.sign_in_applications where id = ?), updated_at = ? where id = ?`,
			held.ID, at.Format(time.DateTime), held.Client); err != nil {
			return err
		}
		if len(details) > 0 {
			if err := record(ctx, "sign_in_application.updated", held.OrganizationID, &s.actor, held.UUID, held.Name, details); err != nil {
				return err
			}
		}
		if value, given := fields.Values["enabled"]; given {
			on := input.Bool(value)
			// The platform may also hold off what its organization turned off.
			if on == held.Off || !on && s.platform && held.OrganizationID != nil && !held.Stopped {
				if err := s.turn(ctx, held, !on, at); err != nil {
					return err
				}
			}
		}
		if _, err := db.Exec(ctx, `update public.sign_in_applications set revision = revision + 1, updated_at = ? where id = ?`, at, held.ID); err != nil {
			return err
		}
		changed, err = again(ctx, held.ID)

		return err
	})

	return changed, refusalOf(err)
}

// turn switches signing in to an application off or on. Off ends every sign-in to it at
// once; what people approved is kept for when it is on again. Whoever turned an
// organization's application off, it or the platform, turns it on.
func (s scope) turn(ctx context.Context, held registered, off bool, at time.Time) error {
	theirs := s.platform && held.OrganizationID != nil
	switch {
	case !off && held.Stopped && !theirs:
		return input.Refuse(api.Message(http.StatusForbidden, "The platform turned this sign-in app off. Ask its administrators to turn it on again."))
	case !off && !held.Stopped && theirs:
		return input.Refuse(api.Message(http.StatusForbidden, "Its organization turned this sign-in app off, so only they can turn it on."))
	}
	action, since, by := "sign_in_application.enabled", (*time.Time)(nil), (*int64)(nil)
	if off {
		action, since, by = "sign_in_application.disabled", &at, &s.actor
		if err := end(ctx, held.ID, held.Client, nil, ending.ApplicationOff); err != nil {
			return err
		}
	}
	if _, err := db.Exec(ctx, `update public.sign_in_applications set disabled_at = ?, disabled_by = ?, stopped_by_platform = ? where id = ?`, since, by, off && theirs, held.ID); err != nil {
		return err
	}

	return record(ctx, action, held.OrganizationID, &s.actor, held.UUID, held.Name, nil)
}

// Destroy answers `DELETE .../sign-in-applications/{signInApplication}`: it is gone with
// everything people did in it but the activity log.
func Destroy(r *web.Request) *web.Response {
	if refused := managing(r); refused != nil {
		return refused
	}

	return organizationScope(r).destroy(r)
}

func (s scope) destroy(r *web.Request) *web.Response {
	ctx := r.Context()
	err := db.Transaction(ctx, func(ctx context.Context) error {
		held, err := s.lock(ctx, r.PathValue("signInApplication"), 0)
		if err != nil {
			return err
		}
		if err := s.owned(held); err != nil {
			return err
		}
		if err := end(ctx, held.ID, held.Client, nil, ending.ApplicationOff); err != nil {
			return err
		}
		// The client stays, revoked: without its application it would count as an agent's.
		if _, err := db.Exec(ctx, `update public.oauth_clients set revoked = true, updated_at = ? where id = ?`, now(ctx).Format(time.DateTime), held.Client); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `delete from public.sign_in_applications where id = ?`, held.ID); err != nil {
			return err
		}

		return record(ctx, "sign_in_application.removed", held.OrganizationID, &s.actor, held.UUID, held.Name, nil)
	})

	if answer := refusalOf(err); answer != nil {
		return answer
	}

	return web.NoContent()
}

// Secret answers `POST .../sign-in-applications/{signInApplication}/secret`: another secret,
// shown this once. The old one stops at once; who is signed in stays so.
func Secret(r *web.Request) *web.Response {
	if refused := managing(r); refused != nil {
		return refused
	}

	return organizationScope(r).secret(r)
}

func (s scope) secret(r *web.Request) *web.Response {
	changed, secret, answer := s.replace(r)
	if answer != nil {
		return answer
	}
	shown := changed.view(r.Context())
	shown.ClientSecret = &secret

	return web.JSON(map[string]any{"data": shown})
}

// replace is secret without its answer.
func (s scope) replace(r *web.Request) (registered, string, *web.Response) {
	ctx := r.Context()
	secret, err := authentication.RandomString(40)
	if err != nil {
		return registered{}, "", web.Fail(err)
	}
	hashed, err := authentication.HashPassword(ctx, secret)
	if err != nil {
		return registered{}, "", web.Fail(err)
	}
	var changed registered
	err = db.Transaction(ctx, func(ctx context.Context) error {
		held, err := s.lock(ctx, r.PathValue("signInApplication"), 0)
		if err != nil {
			return err
		}
		if err := s.owned(held); err != nil {
			return err
		}
		if !held.Confidential {
			return input.Refuse(api.Message(http.StatusUnprocessableEntity, "This app keeps no secret."))
		}
		at := now(ctx)
		if _, err := db.Exec(ctx, `update public.oauth_clients set secret = ?, updated_at = ? where id = ?`, hashed, at.Format(time.DateTime), held.Client); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.sign_in_applications set revision = revision + 1, updated_at = ? where id = ?`, at, held.ID); err != nil {
			return err
		}
		if changed, err = again(ctx, held.ID); err != nil {
			return err
		}

		return record(ctx, "sign_in_application.secret_replaced", held.OrganizationID, &s.actor, held.UUID, held.Name, nil)
	})

	return changed, secret, refusalOf(err)
}

// signIn is one person's sign-in to an application, as those who manage it read it.
type signIn struct {
	UserID      int64
	Name        string
	Email       string
	CreatedAt   time.Time
	EndedAt     *time.Time
	EndedReason *string
}

const signInsPerPage = 25

// SignIns answers `GET .../sign-in-applications/{signInApplication}/sign-ins`: who signed in
// and when, the latest first.
func SignIns(r *web.Request) *web.Response {
	if refused := managing(r); refused != nil {
		return refused
	}

	return organizationScope(r).signIns(r)
}

func (s scope) signIns(r *web.Request) *web.Response {
	ctx := r.Context()
	uuid := r.PathValue("signInApplication")
	if !api.IsUUID(uuid) {
		return api.Message(http.StatusNotFound, noApplication)
	}
	application, err := db.Select[int64](ctx, `select id from public.sign_in_applications where uuid = ? and organization_id = ?`, uuid, s.organization)
	if err != nil {
		return web.Fail(err)
	}
	if len(application) == 0 {
		return api.Message(http.StatusNotFound, noApplication)
	}
	total, err := db.SelectOne[int](ctx, `select count(*) from public.sign_in_sessions where sign_in_application_id = ?`, application[0])
	if err != nil {
		return web.Fail(err)
	}
	page := api.PageNumber(r)
	found, err := db.Select[signIn](ctx, `select s.user_id, u.name, u.email, s.created_at, s.ended_at, s.ended_reason from public.sign_in_sessions s
		join public.users u on u.id = s.user_id where s.sign_in_application_id = ? order by s.created_at desc, s.sid limit ? offset ?`,
		application[0], signInsPerPage, (page-1)*signInsPerPage)
	if err != nil {
		return web.Fail(err)
	}
	shown := make([]map[string]any, len(found))
	for i, each := range found {
		shown[i] = map[string]any{"user": map[string]any{"id": each.UserID, "name": each.Name, "email": each.Email},
			"signed_in_at": api.Time(each.CreatedAt), "ended_at": timeOrNil(each.EndedAt), "ended_reason": each.EndedReason}
	}

	return web.JSON(map[string]any{"data": shown, "meta": map[string]int{"current_page": page, "last_page": max(1, (total+signInsPerPage-1)/signInsPerPage), "total": total}})
}

func value(text *string) string {
	if text == nil {
		return ""
	}

	return *text
}

func timeOrNil(at *time.Time) *string {
	if at == nil {
		return nil
	}
	written := api.Time(*at)

	return &written
}

// addresses are the texts of a validated list.
func addresses(value php.Value) []string {
	listed := []string{}
	switch value := value.(type) {
	case php.List:
		for _, item := range value {
			listed = append(listed, item.(string))
		}
	case *php.Object:
		for _, key := range value.Keys {
			listed = append(listed, value.Values[key].(string))
		}
	}

	return listed
}

// register makes an application with its client in one transaction, so its client is
// never taken for an agent's (KindOf). A nil organization is the platform.
func register(ctx context.Context, organization *int64, actor int64, asked wanted) (made registered, secret *string, refused *web.Response, err error) {
	var hashed *string
	if asked.confidential {
		random, err := authentication.RandomString(40)
		if err != nil {
			return made, nil, nil, err
		}
		hash, err := authentication.HashPassword(ctx, random)
		if err != nil {
			return made, nil, nil, err
		}
		secret, hashed = &random, &hash
	}
	listed, err := json.Marshal(asked.returns)
	if err != nil {
		return made, nil, nil, err
	}
	after, err := json.Marshal(asked.afterSignOut)
	if err != nil {
		return made, nil, nil, err
	}
	details := map[string]any{"confidential": asked.confidential, "redirect_uris": slices.Clone(asked.returns)}
	if len(asked.afterSignOut) > 0 {
		details["post_logout_redirect_uris"] = slices.Clone(asked.afterSignOut)
	}
	if asked.notice != nil {
		details["backchannel_logout_uri"] = *asked.notice
	}
	if asked.trusted {
		details["trusted"] = true
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if organization != nil {
			// One at a time for each organization, so the limit holds.
			if _, err := db.Exec(ctx, `select id from public.organizations where id = ? for update`, *organization); err != nil {
				return err
			}
			count, err := db.SelectOne[int](ctx, `select count(*) from public.sign_in_applications where organization_id = ?`, *organization)
			if err != nil {
				return err
			}
			if count >= applicationLimit {
				return input.Refuse(api.Message(http.StatusUnprocessableEntity, "An organization can have at most 50 sign-in apps."))
			}
		}
		at := now(ctx)
		client, err := db.SelectOne[string](ctx, `insert into public.oauth_clients (id, name, secret, provider, redirect_uris, grant_types, revoked, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, null, ?, '["authorization_code","refresh_token"]', false, ?, ?) returning id::text`,
			asked.name, hashed, string(listed), at.Format(time.DateTime), at.Format(time.DateTime))
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.sign_in_applications (uuid, organization_id, name, oauth_client_id, post_logout_redirect_uris, backchannel_logout_uri,
			trusted, created_by, created_at, updated_at) values (gen_random_uuid(), ?, ?, ?, ?::jsonb, ?, ?, ?, ?, ?)`,
			organization, asked.name, client, string(after), asked.notice, asked.trusted, actor, at, at); err != nil {
			return err
		}
		if made, err = db.SelectOne[registered](ctx, `select `+registeredColumns+registeredFrom+` where a.oauth_client_id = ?`, client); err != nil {
			return err
		}

		return record(ctx, "sign_in_application.created", organization, &actor, made.UUID, made.Name,
			details)
	})
	if err != nil {
		if answer := input.AnswerOf(err); answer != nil {
			return made, nil, answer, nil
		}

		return made, nil, nil, err
	}

	return made, secret, nil, nil
}

// record writes what happened to an application, or in it, under its name.
func record(ctx context.Context, action string, organization, actor *int64, uuid, name string, details map[string]any) error {
	with := map[string]any{"application": map[string]any{"uuid": uuid, "name": name}}
	for key, value := range details {
		with[key] = value
	}

	return audit.Record(ctx, audit.Entry{Action: action, Organization: organization, Actor: actor, SubjectUUID: uuid, Details: with})
}

// Record writes what a person did in an application.
func (a *App) Record(ctx context.Context, action string, user int64, details map[string]any) error {
	return record(ctx, action, a.OrganizationID, &user, a.UUID, a.Name, details)
}

// EndOrganization revokes the clients of an organization's applications, and every token
// they were given, before the organization is deleted and takes the applications with it:
// a client that outlived its application would count as an agent's (KindOf).
func EndOrganization(ctx context.Context, organization int64, at time.Time) error {
	for _, statement := range []string{
		`update public.oauth_refresh_tokens set revoked = true where access_token_id in (select t.id from public.oauth_access_tokens t
			join public.sign_in_applications a on a.oauth_client_id = t.client_id where a.organization_id = ?)`,
		`update public.oauth_auth_codes set revoked = true where client_id in (select oauth_client_id from public.sign_in_applications where organization_id = ?)`,
		`update public.oauth_access_tokens set revoked = true where client_id in (select oauth_client_id from public.sign_in_applications where organization_id = ?)`,
	} {
		if _, err := db.Exec(ctx, statement, organization); err != nil {
			return err
		}
	}
	_, err := db.Exec(ctx, `update public.oauth_clients set revoked = true, updated_at = ?
		where id in (select oauth_client_id from public.sign_in_applications where organization_id = ?)`, at.Format(time.DateTime), organization)

	return err
}
