package administration

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/signin"
	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// refusal is a check the PHP application throws from inside its work, answered as it
// answers it.
type refusal struct{ response *web.Response }

func (r refusal) Error() string { return "refused" }

func refuse(field, message string) error { return refusal{api.Refused(field, message)} }

// answered turns a refusal back into its answer, and anything else into a failure.
func answered(err error) *web.Response {
	var refused refusal
	if errors.As(err, &refused) {
		return refused.response
	}

	return web.Fail(err)
}

// boundMember is the person the path names, as the route binds them: someone nobody
// knows is not found, before the request's body is looked at.
func boundMember(r *web.Request) (int64, *web.Response) {
	named := r.PathValue("member")
	id, err := strconv.ParseInt(named, 10, 64)
	if err != nil {
		return 0, web.Fail(err)
	}
	found, err := db.Select[int64](r, `select id from public.users where id = ?`, id)
	if err != nil {
		return 0, web.Fail(err)
	}
	if len(found) == 0 {
		return 0, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+php.User+"] "+named))
	}

	return id, nil
}

// UpdateMember replaces a member's roles in the organization
// (`v1.organizations.members.update`). Nobody may hand out what they do not hold, change
// someone who holds more than they do, or leave the organization without an
// administrator.
func UpdateMember(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	memberID, refused := boundMember(r)
	if refused != nil {
		return refused
	}
	asked, invalid := roleIDsOf(authentication.Fields(r))
	if invalid != nil {
		return invalid.Response()
	}
	user := authentication.Current(r)
	actor, err := person(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if allowed, err := allows(r, actor, user.ID, organization.ID, UserUpdate); err != nil {
		return web.Fail(err)
	} else if !allowed {
		return api.Message(http.StatusForbidden, "")
	}
	if refused := ensureMembership(r, organization.ID, memberID); refused != nil {
		return refused
	}
	roles, err := rolesFor(r, organization.ID, asked)
	if err != nil {
		return answered(err)
	}
	may, err := grantable(r, actor, *organization)
	if err != nil {
		return web.Fail(err)
	}
	if err := ensureMember(r, may, organization.ID, memberID, "role_ids"); err != nil {
		return answered(err)
	}
	for _, role := range roles {
		if !covers(may, role.permissions) {
			return api.Refused("role_ids", role.DisplayName+" includes permissions you cannot grant.")
		}
	}

	err = db.Transaction(r, func(ctx context.Context) error {
		if err := lockOrganization(ctx, organization.ID); err != nil {
			return err
		}
		administrator, err := administratorRoleOf(ctx, organization.ID)
		if err != nil {
			return err
		}
		before, err := roleNames(ctx, organization.ID, memberID)
		if err != nil {
			return err
		}
		if administrator != nil && !slices.ContainsFunc(roles, func(role chosenRole) bool { return role.ID == *administrator }) {
			if last, err := lastAdministrator(ctx, organization.ID, memberID, *administrator); err != nil {
				return err
			} else if last {
				return refuse("role_ids", "Assign Organization Admin to another member before removing it from the final administrator.")
			}
		}
		if _, err := db.Exec(ctx, `delete from public.model_has_roles where model_type = ? and model_id = ? and organization_id = ?`,
			php.User, memberID, organization.ID); err != nil {
			return err
		}
		for _, role := range roles {
			if _, err := db.Exec(ctx, `insert into public.model_has_roles (role_id, model_type, model_id, organization_id) values (?, ?, ?, ?)`,
				role.ID, php.User, memberID, organization.ID); err != nil {
				return err
			}
		}
		after, err := roleNames(ctx, organization.ID, memberID)
		if err != nil || slices.Equal(before, after) {
			return err
		}
		subject, err := memberSubject(ctx, memberID)
		if err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{
			Action: "organization.member.roles_changed", Organization: &organization.ID, Actor: &user.ID, Subject: subject,
			Details: map[string]any{"user_id": memberID}, Changed: map[string]any{"roles": after}, Old: map[string]any{"roles": before},
		})
	})
	if err != nil {
		return answered(err)
	}

	// What the person may grant now: they may have changed their own roles.
	if actor, err = person(r, user); err != nil {
		return web.Fail(err)
	}
	if may, err = grantable(r, actor, *organization); err != nil {
		return web.Fail(err)
	}
	people, err := db.Select[memberRow](r, `select people.id, people.name, people.email,
		(people.two_factor_secret is not null and people.two_factor_confirmed_at is not null)
		or (? and exists (select 1 from public.passkeys passkey where passkey.user_id = people.id)) as two_step_enabled
		from public.users people where people.id = ?`, authentication.PasskeysOffered(settings.From(r)), memberID)
	if err != nil {
		return web.Fail(err)
	}
	resources, err := membersOf(r, *organization, user.ID, people, nonNil(may))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": resources[0]})
}

// RemoveMember takes a person out of the organization (`v1.organizations.members.destroy`):
// their roles there go, and so do the agent connections they made for it.
func RemoveMember(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	memberID, refused := boundMember(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	actor, err := person(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if allowed, err := allows(r, actor, user.ID, organization.ID, UserDelete); err != nil {
		return web.Fail(err)
	} else if !allowed {
		return api.Message(http.StatusForbidden, "")
	}
	if refused := ensureMembership(r, organization.ID, memberID); refused != nil {
		return refused
	}
	may, err := grantable(r, actor, *organization)
	if err != nil {
		return web.Fail(err)
	}
	if err := ensureMember(r, may, organization.ID, memberID, "member"); err != nil {
		return answered(err)
	}

	err = db.Transaction(r, func(ctx context.Context) error {
		if err := lockOrganization(ctx, organization.ID); err != nil {
			return err
		}
		administrator, err := administratorRoleOf(ctx, organization.ID)
		if err != nil {
			return err
		}
		if administrator != nil {
			if last, err := lastAdministrator(ctx, organization.ID, memberID, *administrator); err != nil {
				return err
			} else if last {
				return refuse("member", "An organization must retain at least one Organization Admin.")
			}
		}
		if _, err := db.Exec(ctx, `delete from public.model_has_roles where model_type = ? and model_id = ? and organization_id = ?`,
			php.User, memberID, organization.ID); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `delete from public.organization_user where organization_id = ? and user_id = ?`, organization.ID, memberID); err != nil {
			return err
		}
		if err := revokeConnections(ctx, memberID, organization.ID, user.ID); err != nil {
			return err
		}
		if err := signin.EndMember(ctx, memberID, organization.ID); err != nil {
			return err
		}
		subject, err := memberSubject(ctx, memberID)
		if err != nil {
			return err
		}
		email, err := db.SelectOne[string](ctx, `select email from public.users where id = ?`, memberID)
		if err != nil {
			return err
		}

		return audit.Record(ctx, audit.Entry{
			Action: "organization.member.removed", Organization: &organization.ID, Actor: &user.ID, Subject: subject,
			Details: map[string]any{"user_id": memberID, "email": email},
		})
	})
	if err != nil {
		return answered(err)
	}

	return web.NoContent()
}

// ensureMembership: someone outside the organization is not found there.
func ensureMembership(ctx context.Context, organization, member int64) *web.Response {
	belongs, err := belongsTo(ctx, member, organization)
	if err != nil {
		return web.Fail(err)
	}
	if !belongs {
		return api.Message(http.StatusNotFound, "Organization member not found.")
	}

	return nil
}

// ensureMember is OrganizationGrants::ensureMember: nobody changes or removes a member
// who holds something they could not grant.
func ensureMember(ctx context.Context, may []string, organization, member int64, field string) error {
	held, err := authorization.HeldBy(ctx, member)
	if err != nil {
		return err
	}
	for permission := range held[organization] {
		if !slices.Contains(may, permission) {
			return refuse(field, "This member has permissions you do not hold, so you cannot change their access.")
		}
	}

	return nil
}

// chosenRole is a role picked for a member, with what it grants.
type chosenRole struct {
	ID          int64
	DisplayName string
	permissions []string
}

// rolesFor is OrganizationRoleManager::rolesFor: every role asked for must be one of
// the organization's own.
func rolesFor(ctx context.Context, organization int64, asked []int64) ([]chosenRole, error) {
	if len(asked) == 0 {
		return nil, refuse("role_ids", "Select at least one organization role.")
	}
	rows, err := db.Select[struct {
		ID          int64
		DisplayName string
	}](ctx, `select id, display_name from public.roles
		where organization_id = ? and id in (?) order by id`, organization, db.In(asked))
	if err != nil {
		return nil, err
	}
	if len(rows) != len(asked) {
		return nil, refuse("role_ids", "Each selected role must belong to this organization.")
	}
	roles := make([]chosenRole, len(rows))
	for i, row := range rows {
		roles[i] = chosenRole{ID: row.ID, DisplayName: row.DisplayName}
		if roles[i].permissions, err = db.Select[string](ctx, `select permission.name from public.role_has_permissions granted
			join public.permissions permission on permission.id = granted.permission_id where granted.role_id = ?`, roles[i].ID); err != nil {
			return nil, err
		}
	}

	return roles, nil
}

// lockOrganization serialises changes that could leave the organization without an
// administrator.
func lockOrganization(ctx context.Context, organization int64) error {
	_, err := db.Select[int64](ctx, `select id from public.organizations where id = ? for update`, organization)

	return err
}

func administratorRoleOf(ctx context.Context, organization int64) (*int64, error) {
	found, err := db.Select[int64](ctx, `select id from public.roles where organization_id = ? and name = ? limit 1`, organization, administratorRole)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// lastAdministrator reports whether the member holds the administrator role and nobody
// else in the organization does.
func lastAdministrator(ctx context.Context, organization, member, role int64) (bool, error) {
	holders, err := db.Select[int64](ctx, `select model_id from public.model_has_roles
		where organization_id = ? and model_type = ? and role_id = ?`, organization, php.User, role)
	if err != nil {
		return false, err
	}

	return slices.Contains(holders, member) && len(slices.DeleteFunc(holders, func(id int64) bool { return id == member })) == 0, nil
}

// roleNames is the member's roles in the organization by name, for the audit trail.
func roleNames(ctx context.Context, organization, member int64) ([]string, error) {
	names, err := db.Select[string](ctx, `select role.display_name from public.model_has_roles assigned
		join public.roles role on role.id = assigned.role_id
		where assigned.organization_id = ? and assigned.model_id = ? and assigned.model_type = ?
		order by role.display_name`, organization, member, php.User)
	if names == nil {
		names = []string{}
	}

	return names, err
}

func memberSubject(ctx context.Context, member int64) (*audit.Subject, error) {
	name, err := db.SelectOne[string](ctx, `select coalesce(nullif(trim(name), ''), email) from public.users where id = ?`, member)
	if err != nil {
		return nil, err
	}

	return &audit.Subject{Type: php.User, ID: member, Name: name}, nil
}

// revokeConnections is ConnectionRevoker::member: each agent connection the person made
// for the organization ends, with every token its client holds for them.
func revokeConnections(ctx context.Context, member, organization, by int64) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	clients, err := db.Select[string](ctx, `select oauth_client_id::text from public.agent_connections
		where user_id = ? and organization_id = ? and revoked_at is null order by id`, member, organization)
	if err != nil {
		return err
	}
	for _, client := range clients {
		if _, err := db.Exec(ctx, `update public.agent_connections set revoked_at = ?, revoked_reason = 'membership_removed',
			revoked_by_user_id = ?, updated_at = ? where user_id = ? and organization_id = ? and oauth_client_id = ? and revoked_at is null`,
			now, by, now, member, organization, client); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.oauth_refresh_tokens set revoked = true where access_token_id in
			(select id from public.oauth_access_tokens where user_id = ? and client_id = ?)`, member, client); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.oauth_access_tokens set revoked = true, updated_at = ?
			where user_id = ? and client_id = ?`, now, member, client); err != nil {
			return err
		}
	}

	return nil
}

// roleIDsOf validates `role_ids` as SyncOrganizationMemberRolesRequest does (required,
// array, at least one; each an integer, each distinct) and returns them as the PHP
// application's intval leaves them, each once.
func roleIDsOf(fields map[string]any) ([]int64, *api.Invalid) {
	invalid := &api.Invalid{}
	ids := roleIDsInto(fields, invalid)
	if invalid.Any() {
		return nil, invalid
	}

	return ids, nil
}

// roleIDsInto is roleIDsOf adding what is wrong to invalid, after the request's other
// fields.
func roleIDsInto(fields map[string]any, invalid *api.Invalid) []int64 {
	value := fields["role_ids"]
	if !authentication.Filled(value) {
		invalid.Add("role_ids", "The role ids field is required.")

		return nil
	}
	type item struct {
		key   string
		value any
	}
	var items []item
	switch listed := value.(type) {
	case []any:
		for i, v := range listed {
			items = append(items, item{strconv.Itoa(i), v})
		}
	case map[string]any:
		keys := make([]string, 0, len(listed))
		for key := range listed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			items = append(items, item{key, listed[key]})
		}
	default:
		invalid.Add("role_ids", "The role ids field must be an array.")

		return nil
	}

	var ids []int64
	for i, one := range items {
		field := "role_ids." + one.key
		id, isInteger := integerOf(one.value)
		if !isInteger {
			invalid.Add(field, "The "+field+" field must be an integer.")
		}
		for j, other := range items {
			if i != j && looselyEqual(one.value, other.value) {
				invalid.Add(field, "The "+field+" field has a duplicate value.")

				break
			}
		}
		if isInteger && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}

	return ids
}

// integerOf is Laravel's `integer` rule (FILTER_VALIDATE_INT) with the value it stands for.
func integerOf(value any) (int64, bool) {
	switch v := value.(type) {
	case float64:
		if v != math.Trunc(v) || math.Abs(v) > 1<<53 {
			return 0, false
		}

		return int64(v), true
	case string:
		text := strings.Trim(v, " \t\n\r\v")
		if !api.IsInteger(text) {
			return 0, false
		}
		id, err := strconv.ParseInt(text, 10, 64)

		return id, err == nil
	case bool:
		return 1, v
	}

	return 0, false
}

// looselyEqual is PHP's `==` as `distinct` uses it, for the values a list of ids holds:
// numbers and numeric text compare as numbers, other text as text.
func looselyEqual(a, b any) bool {
	number := func(v any) (float64, bool) {
		switch v := v.(type) {
		case float64:
			return v, true
		case string:
			f, err := strconv.ParseFloat(strings.TrimRight(strings.TrimLeft(v, " \t\n\r\v\f"), " \t\n\r\v\f"), 64)

			return f, err == nil
		}

		return 0, false
	}
	x, xNumeric := number(a)
	y, yNumeric := number(b)
	if xNumeric && yNumeric {
		return x == y
	}

	return fmt.Sprint(a) == fmt.Sprint(b) && fmt.Sprintf("%T", a) == fmt.Sprintf("%T", b)
}
