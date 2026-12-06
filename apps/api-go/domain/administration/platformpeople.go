package administration

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/support/api"
	"app/support/php"
)

// platformAdministratorRole is the platform role a super administrator grants and takes
// away on the platform team page (PlatformRoleName::PLATFORM_ADMINISTRATOR).
const platformAdministratorRole = "platform-administrator"

// PlatformRoleSummary is a platform role as the platform's pages name it.
type PlatformRoleSummary struct {
	Key         string `json:"key"`
	DisplayName string `json:"display_name"`
}

// PlatformUserResource is PlatformUserResource: someone on the platform with their
// organizations and platform roles; the count of passkeys only in the directory.
type PlatformUserResource struct {
	ID             int64                    `json:"id"`
	Name           string                   `json:"name"`
	Email          string                   `json:"email"`
	IsSuperAdmin   bool                     `json:"is_super_admin"`
	TwoStepEnabled bool                     `json:"two_step_enabled"`
	PasskeyCount   *int                     `json:"passkey_count,omitempty"`
	PlatformRoles  []PlatformRoleSummary    `json:"platform_roles"`
	Organizations  []InvitationOrganization `json:"organizations"`
}

// PlatformTeamMemberResource is PlatformTeamMemberResource: someone and their platform roles.
type PlatformTeamMemberResource struct {
	ID            int64                 `json:"id"`
	Name          string                `json:"name"`
	Email         string                `json:"email"`
	IsSuperAdmin  bool                  `json:"is_super_admin"`
	PlatformRoles []PlatformRoleSummary `json:"platform_roles"`
}

type personRow struct {
	ID           int64
	Name         string
	Email        string
	IsSuperAdmin bool
	TwoStep      bool
	Passkeys     int
}

const personColumns = `person.id, person.name, person.email, person.is_super_admin,
	(person.two_factor_secret is not null and person.two_factor_confirmed_at is not null) as two_step,
	(select count(*) from public.passkeys where passkeys.user_id = person.id) as passkeys`

// phpTrim is PHP's trim() with its default characters.
func phpTrim(value string) string { return strings.Trim(value, " \t\n\r\x00\x0B") }

// queryText is a query parameter as `(string) $request->query(...)` reads it.
func queryText(r *web.Request, name string) string {
	text, _ := api.Query(r)[name].(string)

	return phpTrim(text)
}

// searchPeople is the directory's search: a name or an address containing the text.
func searchPeople(search string, where []string, args []any) ([]string, []any) {
	if search == "" {
		return where, args
	}

	return append(where, `(person.name like ? or person.email like ?)`), append(args, "%"+search+"%", "%"+search+"%")
}

// pagePeople reads one page of people, by name then id, and how many there are.
func pagePeople(r *web.Request, where []string, args []any) ([]personRow, int, int, int, error) {
	clause := ``
	if len(where) > 0 {
		clause = ` where ` + strings.Join(where, ` and `)
	}
	perPage := min(max(perPageOf(r), 1), 100)
	page := api.PageNumber(r)
	total, err := db.SelectOne[int](r, `select count(*) from public.users person`+clause, args...)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	rows, err := db.Select[personRow](r, `select `+personColumns+` from public.users person`+clause+`
		order by person.name, person.id limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)

	return rows, total, page, perPage, err
}

// platformRolesOf are each person's platform roles by display name.
func platformRolesOf(ctx context.Context, people []int64) (map[int64][]PlatformRoleSummary, error) {
	held := map[int64][]PlatformRoleSummary{}
	if len(people) == 0 {
		return held, nil
	}
	rows, err := db.Select[struct {
		UserID      int64
		Key         string
		DisplayName string
	}](ctx, `select held.user_id, role.key, role.display_name from public.platform_role_user held
		join public.platform_roles role on role.id = held.platform_role_id
		where held.user_id in (?) order by role.display_name, role.id`, db.In(people))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		held[row.UserID] = append(held[row.UserID], PlatformRoleSummary{Key: row.Key, DisplayName: row.DisplayName})
	}

	return held, nil
}

// organizationsOf are each person's organizations by name, as User::organizations orders them.
func organizationsOf(ctx context.Context, people []int64) (map[int64][]InvitationOrganization, error) {
	held := map[int64][]InvitationOrganization{}
	if len(people) == 0 {
		return held, nil
	}
	rows, err := db.Select[struct {
		UserID int64
		UUID   string
		Name   string
		Slug   string
	}](ctx, `select membership.user_id, organization.uuid::text as uuid, organization.name, organization.slug
		from public.organization_user membership join public.organizations organization on organization.id = membership.organization_id
		where membership.user_id in (?) order by organization.name, organization.id`, db.In(people))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		held[row.UserID] = append(held[row.UserID], InvitationOrganization{UUID: row.UUID, Name: row.Name, Slug: row.Slug})
	}

	return held, nil
}

// platformUsers writes people as the directory does; counted says whether the count of
// passkeys was read with them.
func platformUsers(ctx context.Context, rows []personRow, counted bool) ([]PlatformUserResource, error) {
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	roles, err := platformRolesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	organizations, err := organizationsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	resources := make([]PlatformUserResource, len(rows))
	for i, row := range rows {
		resources[i] = PlatformUserResource{ID: row.ID, Name: row.Name, Email: row.Email, IsSuperAdmin: row.IsSuperAdmin, TwoStepEnabled: row.TwoStep,
			PlatformRoles: orEmpty(roles[row.ID]), Organizations: orEmpty(organizations[row.ID])}
		if counted {
			resources[i].PasskeyCount = &rows[i].Passkeys
		}
	}

	return resources, nil
}

func orEmpty[T any](items []T) []T {
	if items == nil {
		return []T{}
	}

	return items
}

// PlatformUsers is the platform's directory of people (`v1.admin.users.index`): staff
// who manage organizations search it by name or address and filter it by organization.
func PlatformUsers(r *web.Request) *web.Response {
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	where, args := searchPeople(queryText(r, "search"), nil, nil)
	if organization := queryText(r, "organization"); organization != "" {
		// An organization named by anything but a UUID matches no one.
		if api.IsUUID(organization) {
			where = append(where, `exists (select 1 from public.organization_user membership
				join public.organizations organization on organization.id = membership.organization_id
				where membership.user_id = person.id and organization.uuid = ?::uuid)`)
			args = append(args, organization)
		} else {
			where = append(where, `false`)
		}
	}
	rows, total, page, perPage, err := pagePeople(r, where, args)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := platformUsers(r, rows, true)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(api.Paginate(r, resources, total, page, perPage))
}

// superAdministrator is the signed-in person when they are a super administrator, else
// the bare 403 of `abort_unless(..., 403)`.
func superAdministrator(r *web.Request) (*authentication.User, *web.Response) {
	user := authentication.Current(r)
	if !user.IsSuperAdmin {
		return nil, api.Message(http.StatusForbidden, "")
	}

	return user, nil
}

// teamMembers writes people as the platform team page does.
func teamMembers(ctx context.Context, rows []personRow) ([]PlatformTeamMemberResource, error) {
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	roles, err := platformRolesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	resources := make([]PlatformTeamMemberResource, len(rows))
	for i, row := range rows {
		resources[i] = PlatformTeamMemberResource{ID: row.ID, Name: row.Name, Email: row.Email, IsSuperAdmin: row.IsSuperAdmin, PlatformRoles: orEmpty(roles[row.ID])}
	}

	return resources, nil
}

// PlatformTeam lists everyone with their platform roles for a super administrator
// (`v1.admin.platform-team.index`).
func PlatformTeam(r *web.Request) *web.Response {
	if _, refused := superAdministrator(r); refused != nil {
		return refused
	}
	where, args := searchPeople(queryText(r, "search"), nil, nil)
	rows, total, page, perPage, err := pagePeople(r, where, args)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := teamMembers(r, rows)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(api.Paginate(r, resources, total, page, perPage))
}

// boundPerson is the person the path names (`{user}`), or the 404 of the route's binding.
func boundPerson(r *web.Request) (*personRow, *web.Response) {
	named := r.PathValue("user")
	rows, err := db.Select[personRow](r, `select `+personColumns+` from public.users person where person.id = ?`, named)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(rows) == 0 {
		return nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.User+"] "+named))
	}

	return &rows[0], nil
}

// person again, as it is now.
func freshPerson(ctx context.Context, id int64) (personRow, error) {
	return db.SelectOne[personRow](ctx, `select `+personColumns+` from public.users person where person.id = ?`, id)
}

// errForbidden is a refusal found under a lock: the transaction ends and the bare 403 answers.
var errForbidden = errors.New("administration: forbidden")

// UpdatePlatformTeam makes someone a platform administrator or takes it away
// (`v1.admin.platform-team.update`); only a super administrator may. Every change is audited.
func UpdatePlatformTeam(r *web.Request) *web.Response {
	person, refused := boundPerson(r)
	if refused != nil {
		return refused
	}
	value := authentication.Fields(r)["is_platform_administrator"]
	grant, isBoolean := false, true
	switch value := value.(type) {
	case bool:
		grant = value
	case float64:
		grant, isBoolean = value == 1, value == 0 || value == 1
	case string:
		grant, isBoolean = value == "1", value == "0" || value == "1"
	default:
		isBoolean = false
	}
	switch {
	case !authentication.Filled(value):
		return api.Refused("is_platform_administrator", "The is platform administrator field is required.")
	case !isBoolean:
		return api.Refused("is_platform_administrator", "The is platform administrator field must be true or false.")
	}
	actor, refused := superAdministrator(r)
	if refused != nil {
		return refused
	}

	err := db.Transaction(r, func(ctx context.Context) error {
		// Lock in id order, as the super administrators' changes do, so a change racing
		// the removal of its actor's access serializes with it.
		locked, err := db.Select[struct {
			ID           int64
			IsSuperAdmin bool
		}](ctx, `select id, is_super_admin from public.users where id in (?, ?) order by id for update`, actor.ID, person.ID)
		if err != nil {
			return err
		}
		allowed := false
		for _, row := range locked {
			allowed = allowed || row.ID == actor.ID && row.IsSuperAdmin
		}
		if !allowed {
			return errForbidden
		}
		role, err := db.Select[int64](ctx, `select id from public.platform_roles where key = ?`, platformAdministratorRole)
		if err != nil {
			return err
		}
		if len(role) == 0 {
			return errNoPlatformRole
		}
		held, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.platform_role_user where user_id = ? and platform_role_id = ?)`, person.ID, role[0])
		if err != nil || held == grant {
			return err
		}
		action := "user.platform_administrator_revoked"
		if grant {
			action = "user.platform_administrator_granted"
			_, err = db.Exec(ctx, `insert into public.platform_role_user (platform_role_id, user_id) values (?, ?)`, role[0], person.ID)
		} else {
			_, err = db.Exec(ctx, `delete from public.platform_role_user where platform_role_id = ? and user_id = ?`, role[0], person.ID)
		}
		if err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{Action: action, Actor: &actor.ID, Details: map[string]any{"user_id": person.ID, "email": person.Email}})
	})
	switch {
	case errors.Is(err, errForbidden):
		return api.Message(http.StatusForbidden, "")
	case errors.Is(err, errNoPlatformRole):
		return api.Message(http.StatusNotFound, `No query results for model [App\Domain\Authorization\Models\PlatformRole].`)
	case err != nil:
		return web.Fail(err)
	}
	fresh, err := freshPerson(r, person.ID)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := teamMembers(r, []personRow{fresh})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": resources[0]})
}

var errNoPlatformRole = errors.New("administration: no platform administrator role")

// lockAsActor locks every super administrator in id order and requires the actor to be
// one: two super administrators removing each other serialize here.
func lockAsActor(ctx context.Context, actor int64) error {
	ids, err := db.Select[int64](ctx, `select id from public.users where is_super_admin order by id for update`)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if id == actor {
			return nil
		}
	}

	return errForbidden
}

// setSuperAdministrator gives or takes away the flag under the lock; nothing happens,
// and nothing is audited, when the person already is what was asked.
func setSuperAdministrator(ctx context.Context, person personRow, actor int64, super bool, now time.Time) error {
	current, err := db.SelectOne[bool](ctx, `select is_super_admin from public.users where id = ? for update`, person.ID)
	if err != nil || current == super {
		return err
	}
	if _, err := db.Exec(ctx, `update public.users set is_super_admin = ?, updated_at = ? where id = ?`, super, now, person.ID); err != nil {
		return err
	}
	action := "user.super_admin_revoked"
	if super {
		action = "user.super_admin_granted"
	}

	return audit.Record(ctx, audit.Entry{Action: action, Actor: &actor, Details: map[string]any{"user_id": person.ID, "email": person.Email}})
}

// GrantSuperAdministrator makes someone a super administrator
// (`v1.admin.super-administrators.update`); only a super administrator may.
func GrantSuperAdministrator(r *web.Request) *web.Response {
	person, refused := boundPerson(r)
	if refused != nil {
		return refused
	}
	actor, refused := superAdministrator(r)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		if err := lockAsActor(ctx, actor.ID); err != nil {
			return err
		}

		return setSuperAdministrator(ctx, *person, actor.ID, true, date.Now(ctx).UTC().Truncate(time.Second))
	})
	if errors.Is(err, errForbidden) {
		return api.Message(http.StatusForbidden, "")
	}
	if err != nil {
		return web.Fail(err)
	}
	fresh, err := freshPerson(r, person.ID)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := platformUsers(r, []personRow{fresh}, false)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": resources[0]})
}

// RevokeSuperAdministrator takes super administrator access away
// (`v1.admin.super-administrators.destroy`); never from the actor, so one always remains.
func RevokeSuperAdministrator(r *web.Request) *web.Response {
	person, refused := boundPerson(r)
	if refused != nil {
		return refused
	}
	actor, refused := superAdministrator(r)
	if refused != nil {
		return refused
	}
	if actor.ID == person.ID {
		return api.Refused("user", "You cannot remove your own super administrator access.")
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		if err := lockAsActor(ctx, actor.ID); err != nil {
			return err
		}

		return setSuperAdministrator(ctx, *person, actor.ID, false, date.Now(ctx).UTC().Truncate(time.Second))
	})
	if errors.Is(err, errForbidden) {
		return api.Message(http.StatusForbidden, "")
	}
	if err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}
