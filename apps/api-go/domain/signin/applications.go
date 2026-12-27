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
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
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
	Off          bool
	Revision     int64
	CreatedAt    time.Time
}

const registeredColumns = `a.id, a.uuid::text as uuid, a.name, a.oauth_client_id::text as client, c.secret is not null as confidential,
	c.redirect_uris, a.disabled_at is not null as off, a.revision, a.created_at`

// view is an application in an answer.
type view struct {
	UUID         string   `json:"uuid"`
	Name         string   `json:"name"`
	Issuer       string   `json:"issuer"`
	ClientID     string   `json:"client_id"`
	Confidential bool     `json:"confidential"`
	RedirectURIs []string `json:"redirect_uris"`
	Enabled      bool     `json:"enabled"`
	Revision     int64    `json:"revision"`
	CreatedAt    string   `json:"created_at"`
	// ClientSecret is in the answer that made it and in no other.
	ClientSecret *string `json:"client_secret,omitempty"`
}

func (a registered) view(ctx context.Context) view {
	returns := []string{}
	_ = json.Unmarshal([]byte(a.RedirectURIs), &returns)

	return view{UUID: a.UUID, Name: a.Name, Issuer: Issuer(ctx), ClientID: a.Client, Confidential: a.Confidential, RedirectURIs: returns,
		Enabled: !a.Off, Revision: a.Revision, CreatedAt: api.Time(a.CreatedAt)}
}

// managing is who may manage the organization's sign-in applications, while the
// deployment offers them.
func managing(r *web.Request) *web.Response {
	if !settings.From(r.Context()).SignInApps {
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
	found, err := db.Select[registered](ctx, `select `+registeredColumns+` from public.sign_in_applications a
		join public.oauth_clients c on c.id = a.oauth_client_id where a.organization_id = ? order by lower(a.name), a.id`, access.In(ctx).OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	shown := make([]view, len(found))
	for i, each := range found {
		shown[i] = each.view(ctx)
	}

	return web.JSON(map[string]any{"data": shown})
}

// Store answers `POST .../sign-in-applications`: the application and its client, whose
// secret is in this answer only. An application that cannot keep a secret gets none.
func Store(r *web.Request) *web.Response {
	if refused := managing(r); refused != nil {
		return refused
	}
	ctx := r.Context()
	in := access.In(ctx)
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"name", "required|string|max:100"}, {"confidential", "required|boolean"},
		{"redirect_uris", "required|array|min:1|max:5"}, {"redirect_uris.*", "required|string|max:2000|distinct|return_address"}}); invalid.Any() {
		return invalid.Response()
	}
	name, _ := fields.Values["name"].(string)
	made, secret, refused, err := register(ctx, &in.OrganizationID, in.User.ID, name, input.Bool(fields.Values["confidential"]), addresses(fields.Values["redirect_uris"]), false)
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
func register(ctx context.Context, organization *int64, actor int64, name string, confidential bool, returns []string, trusted bool) (made registered, secret *string, refused *web.Response, err error) {
	var hashed *string
	if confidential {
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
	listed, err := json.Marshal(returns)
	if err != nil {
		return made, nil, nil, err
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
			name, hashed, string(listed), at.Format(time.DateTime), at.Format(time.DateTime))
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.sign_in_applications (uuid, organization_id, name, oauth_client_id, trusted, created_by, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?)`, organization, name, client, trusted, actor, at, at); err != nil {
			return err
		}
		if made, err = db.SelectOne[registered](ctx, `select `+registeredColumns+` from public.sign_in_applications a
			join public.oauth_clients c on c.id = a.oauth_client_id where a.oauth_client_id = ?`, client); err != nil {
			return err
		}

		return record(ctx, "sign_in_application.created", organization, &actor, made.UUID, made.Name,
			map[string]any{"confidential": confidential, "redirect_uris": slices.Clone(returns)})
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
