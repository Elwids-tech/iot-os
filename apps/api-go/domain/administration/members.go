package administration

import (
	"context"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/organizations"
	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// MemberResource is OrganizationMemberResource: a member as the organization's member
// screen shows them.
type MemberResource struct {
	ID             int64          `json:"id"`
	Name           string         `json:"name"`
	Email          string         `json:"email"`
	IsCurrentUser  bool           `json:"is_current_user"`
	TwoStepEnabled bool           `json:"two_step_enabled"`
	Manageable     bool           `json:"manageable"`
	Roles          []RoleResource `json:"roles"`
}

// Members lists an organization's members by name (`v1.organizations.members.index`),
// a page at a time, for those who may see them. A search looks in names and addresses,
// letter case and all, as PostgreSQL's `like` does.
func Members(r *web.Request) *web.Response {
	organization, refused := bound(r)
	if refused != nil {
		return refused
	}
	user := authentication.Current(r)
	member, err := person(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if allowed, err := allows(r, member, user.ID, organization.ID, UserViewAny); err != nil {
		return web.Fail(err)
	} else if !allowed {
		return api.Message(http.StatusForbidden, "")
	}
	may, err := grantable(r, member, *organization)
	if err != nil {
		return web.Fail(err)
	}

	perPage := min(max(perPageOf(r), 1), 100)
	page := api.PageNumber(r)
	where, args := ` where membership.organization_id = ?`, []any{organization.ID}
	if search, _ := api.Query(r)["search"].(string); search != "" {
		where += ` and (people.name like ? or people.email like ?)`
		args = append(args, "%"+search+"%", "%"+search+"%")
	}
	from := ` from public.users people join public.organization_user membership on membership.user_id = people.id`
	total, err := db.SelectOne[int](r, `select count(*)`+from+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	var people []memberRow
	if total > 0 {
		people, err = db.Select[memberRow](r, `select people.id, people.name, people.email,
			(people.two_factor_secret is not null and people.two_factor_confirmed_at is not null)
			or (? and exists (select 1 from public.passkeys passkey where passkey.user_id = people.id)) as two_step_enabled`+
			from+where+` order by people.name, people.id limit ? offset ?`,
			append(append([]any{authentication.PasskeysOffered(settings.From(r))}, args...), perPage, (page-1)*perPage)...)
		if err != nil {
			return web.Fail(err)
		}
	}

	resources, err := membersOf(r, *organization, user.ID, people, nonNil(may))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(api.Paginate(r, resources, total, page, perPage))
}

// memberRow is a member's row.
type memberRow struct {
	ID             int64
	Name           string
	Email          string
	TwoStepEnabled bool
}

// membersOf writes members with the roles they hold in the organization.
func membersOf(ctx context.Context, organization organizations.Organization, current int64, people []memberRow, may []string) ([]MemberResource, error) {
	ids := make([]int64, len(people))
	for i, someone := range people {
		ids[i] = someone.ID
	}
	held, err := rolesHeld(ctx, organization.ID, ids)
	if err != nil {
		return nil, err
	}

	resources := make([]MemberResource, len(people))
	for i, someone := range people {
		roles := held[someone.ID]
		if roles == nil {
			roles = []RoleResource{}
		}
		manageable := true
		for _, role := range roles {
			manageable = manageable && covers(may, role.names())
		}
		resources[i] = MemberResource{ID: someone.ID, Name: someone.Name, Email: someone.Email, IsCurrentUser: someone.ID == current,
			TwoStepEnabled: someone.TwoStepEnabled, Manageable: manageable, Roles: roles}
	}

	return resources, nil
}

// rolesHeld reads the roles each person holds in the organization (the permission
// package's team-scoped relation), by name, each with its permissions.
func rolesHeld(ctx context.Context, organization int64, people []int64) (map[int64][]RoleResource, error) {
	held := map[int64][]RoleResource{}
	if len(people) == 0 {
		return held, nil
	}
	rows, err := db.Select[struct {
		UserID      int64
		ID          int64
		Name        string
		DisplayName string
		IsDefault   bool
	}](ctx, `select assignment.model_id as user_id, `+roleColumns+`
		from public.model_has_roles assignment join public.roles role on role.id = assignment.role_id
		where assignment.model_type = ? and assignment.model_id in (?) and assignment.organization_id = ?
		  and (role.organization_id is null or role.organization_id = ?)
		order by role.display_name, role.id`, php.User, db.In(people), organization, organization)
	if err != nil {
		return nil, err
	}
	roles := make([]roleRow, len(rows))
	for i, row := range rows {
		roles[i] = roleRow{ID: row.ID, Name: row.Name, DisplayName: row.DisplayName, IsDefault: row.IsDefault}
	}
	resources, err := roleResources(ctx, roles, nil)
	if err != nil {
		return nil, err
	}
	for i, row := range rows {
		held[row.UserID] = append(held[row.UserID], resources[i])
	}

	return held, nil
}

var leadingInteger = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?\d+`)

// perPageOf is `(int) $request->query('per_page', 25)`: PHP's integer cast of what the
// application left of the value.
func perPageOf(r *web.Request) int {
	// Left empty, the value is null, and Laravel's query() gives the default for null too.
	value := api.Query(r)["per_page"]
	if value == nil {
		return 25
	}
	switch value := value.(type) {
	case string:
		if number, err := strconv.ParseFloat(value, 64); err == nil && !strings.ContainsAny(value, "xXpP_") {
			return int(math.Max(math.Min(number, math.MaxInt32), math.MinInt32))
		}
		if found := leadingInteger.FindString(value); found != "" {
			number, _ := strconv.Atoi(strings.TrimSpace(found))

			return number
		}

		return 0
	case []any:
		if len(value) > 0 {
			return 1
		}
	}

	return 0
}
