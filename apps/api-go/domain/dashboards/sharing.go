package dashboards

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// maxShares is the controller's MAX_SHARES: the most members and roles one dashboard is
// shared with.
const maxShares = 100

// share is one row of a dashboard's shares with the role or member it names.
type share struct {
	RoleID          *int64
	UserID          *int64
	Level           string
	RoleName        *string
	RoleDisplayName *string
	UserName        *string
	UserEmail       *string
}

// shareView is a share as the Share dialog shows it.
type shareView struct {
	role   bool
	id     int64
	name   php.Value
	detail php.Value
	level  string
}

// Access answers `GET .../dashboards/{dashboard}/access`: who can open the dashboard,
// the organization or only its owner and the shares listed.
func Access(r *web.Request) *web.Response {
	_, dashboard, _, refused := authorized(r, toShare)
	if refused != nil {
		return refused
	}
	view, err := accessView(r.Context(), dashboard.ID)
	if err != nil {
		return web.Fail(err)
	}

	return answer(view)
}

// UpdateAccess answers `PUT .../dashboards/{dashboard}/access`: the access and the
// shares replaced in one step, never with anyone outside the organization. A share
// with the owner adds nothing and is left out, and a role or member named twice keeps
// its first share.
func UpdateAccess(r *web.Request) *web.Response {
	in, dashboard, _, refused := authorized(r, toShare)
	if refused != nil {
		return refused
	}
	if dashboard.ArchivedAt != nil {
		return api.Message(http.StatusConflict, archivedMessage)
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"access", "required|in:organization,restricted"},
		{"shares", "present|array|max:" + strconv.Itoa(maxShares)},
		{"shares.*.type", "required|in:role,user"},
		{"shares.*.id", "required|integer"},
		{"shares.*.level", "required|in:view,edit"},
	}); invalid.Any() {
		return invalid.Response()
	}
	accessValue, _ := fields.Get("access")
	asked := rules.String(accessValue)
	type wanted struct {
		role  bool
		id    int64
		level string
	}
	var listed []wanted
	if sent, _ := fields.Get("shares"); sent != nil {
		rows, _ := php.ObjectOf(sent)
		for _, key := range rows.Keys {
			item, _ := php.ObjectOf(rows.Values[key])
			kind, _ := item.Get("type")
			id, _ := item.Get("id")
			level, _ := item.Get("level")
			listed = append(listed, wanted{role: rules.String(kind) == "role", id: rules.Whole(id), level: rules.String(level)})
		}
	}
	var roles, users []int64
	for _, item := range listed {
		switch {
		case item.role && !slices.Contains(roles, item.id):
			roles = append(roles, item.id)
		// The owner always has full access, so a share for them adds nothing.
		case !item.role && !slices.Contains(users, item.id) && (dashboard.CreatedBy == nil || item.id != *dashboard.CreatedBy):
			users = append(users, item.id)
		}
	}
	ctx := r.Context()
	foreign, err := outsiders(ctx, in.OrganizationID, roles, users)
	if err != nil {
		return web.Fail(err)
	}
	if foreign {
		invalid := &api.Invalid{}
		invalid.Add("shares", "Share only with roles and members of this organization.")

		return invalid.Response()
	}

	err = db.Transaction(ctx, func(ctx context.Context) error {
		before, err := accessSummary(ctx, dashboard.ID, dashboard.Access)
		if err != nil {
			return err
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		// Eloquent saves only what changed, and touches the dashboard only then.
		if asked != dashboard.Access {
			if _, err := db.Exec(ctx, `update public.dashboards set access = ?, updated_at = ? where id = ?`, asked, now, dashboard.ID); err != nil {
				return err
			}
		}
		if _, err := db.Exec(ctx, `delete from public.dashboard_shares where dashboard_id = ?`, dashboard.ID); err != nil {
			return err
		}
		var seen []string
		for _, item := range listed {
			key := fmt.Sprintf("%t:%d", item.role, item.id)
			if slices.Contains(seen, key) {
				continue
			}
			seen = append(seen, key)
			if !item.role && !slices.Contains(users, item.id) {
				continue
			}
			column := "user_id"
			if item.role {
				column = "role_id"
			}
			if _, err := db.Exec(ctx, `insert into public.dashboard_shares (dashboard_id, `+column+`, level, created_at, updated_at) values (?, ?, ?, ?, ?)`,
				dashboard.ID, item.id, item.level, now.Format(time.DateTime), now.Format(time.DateTime)); err != nil {
				return err
			}
		}
		after, err := accessSummary(ctx, dashboard.ID, asked)
		if err != nil {
			return err
		}
		changed, old := map[string]any{}, map[string]any{}
		if before.access != after.access {
			changed["access"], old["access"] = after.access, before.access
		}
		if !slices.Equal(before.shares, after.shares) {
			changed["shares"], old["shares"] = after.shares, before.shares
		}
		if len(changed) == 0 {
			return nil
		}

		return record(ctx, in, dashboard, "dashboard.access_changed", nil, changed, old)
	})
	if err != nil {
		return web.Fail(err)
	}
	view, err := accessView(ctx, dashboard.ID)
	if err != nil {
		return web.Fail(err)
	}

	return answer(view)
}

// outsiders reports whether any role named is not the organization's, or any person
// named is not its member.
func outsiders(ctx context.Context, organization int64, roles, users []int64) (bool, error) {
	if len(roles) > 0 {
		found, err := db.Select[int64](ctx, `select id from public.roles where organization_id = ? and id = any(?)`, organization, roles)
		if err != nil || len(found) != len(roles) {
			return err == nil, err
		}
	}
	if len(users) > 0 {
		found, err := db.Select[int64](ctx, `select user_id from public.organization_user where organization_id = ? and user_id = any(?)`, organization, users)
		if err != nil || len(found) != len(users) {
			return err == nil, err
		}
	}

	return false, nil
}

// summary is who can open a dashboard, in words, for the activity log.
type summary struct {
	access string
	shares []string
}

// accessSummary is the controller's accessSummary.
func accessSummary(ctx context.Context, dashboard int64, accessValue string) (summary, error) {
	views, err := sharesOf(ctx, dashboard)
	if err != nil {
		return summary{}, err
	}
	words := []string{}
	for _, view := range views {
		kind := "Member"
		if view.role {
			kind = "Role"
		}
		named, isText := view.name.(string)
		if !isText {
			named = "#" + strconv.FormatInt(view.id, 10)
		}
		words = append(words, fmt.Sprintf("%s %s (%s)", kind, named, view.level))
	}

	return summary{access: accessValue, shares: words}, nil
}

// accessView is the controller's accessView: the access, the owner and the shares,
// roles first, each kind by name.
func accessView(ctx context.Context, dashboard int64) (*php.Object, error) {
	owner, err := db.SelectOne[struct {
		Access    string
		CreatedBy *int64
		Creator   *string
	}](ctx, `select d.access, d.created_by, u.name as creator from public.dashboards d left join public.users u on u.id = d.created_by where d.id = ?`, dashboard)
	if err != nil {
		return nil, err
	}
	views, err := sharesOf(ctx, dashboard)
	if err != nil {
		return nil, err
	}
	shares := php.List{}
	for _, view := range views {
		item := php.NewObject()
		if view.role {
			item.Set("type", "role")
		} else {
			item.Set("type", "user")
		}
		item.Set("id", php.Int(view.id))
		item.Set("name", view.name)
		item.Set("detail", view.detail)
		item.Set("level", view.level)
		shares = append(shares, item)
	}
	view := php.NewObject()
	view.Set("access", owner.Access)
	var ownerView php.Value
	if owner.CreatedBy != nil {
		by := php.NewObject()
		by.Set("id", php.Int(*owner.CreatedBy))
		by.Set("name", name(owner.Creator))
		ownerView = by
	}
	view.Set("owner", ownerView)
	view.Set("shares", shares)

	return view, nil
}

// sharesOf reads a dashboard's shares in the order the Share dialog lists them: roles
// before members, each by its name in lower case, in the order they were saved
// otherwise.
func sharesOf(ctx context.Context, dashboard int64) ([]shareView, error) {
	rows, err := db.Select[share](ctx, `
		select s.role_id, s.user_id, s.level, r.name as role_name, r.display_name as role_display_name,
		       u.name as user_name, u.email as user_email
		  from public.dashboard_shares s
		  left join public.roles r on r.id = s.role_id
		  left join public.users u on u.id = s.user_id
		 where s.dashboard_id = ?
		 order by s.id`, dashboard)
	if err != nil {
		return nil, err
	}
	views := make([]shareView, 0, len(rows))
	for _, row := range rows {
		if row.RoleID != nil {
			label := name(row.RoleDisplayName)
			if label == nil {
				label = name(row.RoleName)
			}
			views = append(views, shareView{role: true, id: *row.RoleID, name: label, detail: "Role", level: row.Level})

			continue
		}
		var id int64
		if row.UserID != nil {
			id = *row.UserID
		}
		views = append(views, shareView{id: id, name: name(row.UserName), detail: name(row.UserEmail), level: row.Level})
	}
	sortKey := func(view shareView) string {
		prefix := "1"
		if view.role {
			prefix = "0"
		}
		text, _ := view.name.(string)

		return prefix + strings.ToLower(text)
	}
	slices.SortStableFunc(views, func(a, b shareView) int { return strings.Compare(sortKey(a), sortKey(b)) })

	return views, nil
}

// ShareTargets answers `GET .../dashboard-share-targets`: the first roles and members
// of the organization matching a search, for the Share dialog. For people who may make
// or manage dashboards.
func ShareTargets(r *web.Request) *web.Response {
	in := access.In(r.Context())
	if !in.Can(authorization.DashboardCreate) && !in.Can(authorization.DashboardManage) {
		return api.Message(http.StatusForbidden, "")
	}
	fields := php.NewObject()
	if asked, sent := api.Query(r)["search"]; sent {
		fields.Set("search", rules.From(asked))
	}
	if invalid := rules.Validate(fields, [][2]string{{"search", "nullable|string|max:120"}}); invalid.Any() {
		return invalid.Response()
	}
	searched, _ := fields.Get("search")
	search := strings.TrimSpace(rules.String(searched))
	like := "%" + strings.ToLower(search) + "%"

	ctx := r.Context()
	roleQuery := `
		select r.id, r.name, r.display_name,
		       (select count(*) from public.model_has_roles assignment where assignment.role_id = r.id) as members
		  from public.roles r
		 where r.organization_id = ?`
	roleArgs := []any{in.OrganizationID}
	userQuery := `
		select u.id, u.name, u.email
		  from public.users u
		  join public.organization_user membership on membership.user_id = u.id
		 where membership.organization_id = ?`
	userArgs := []any{in.OrganizationID}
	if search != "" {
		roleQuery += ` and (lower(r.display_name) like ? or lower(r.name) like ?)`
		roleArgs = append(roleArgs, like, like)
		userQuery += ` and (lower(u.name) like ? or lower(u.email) like ?)`
		userArgs = append(userArgs, like, like)
	}
	roles, err := db.Select[struct {
		ID          int64
		Name        string
		DisplayName *string
		Members     int64
	}](ctx, roleQuery+` order by r.display_name limit 20`, roleArgs...)
	if err != nil {
		return web.Fail(err)
	}
	users, err := db.Select[struct {
		ID    int64
		Name  string
		Email string
	}](ctx, userQuery+` order by u.name limit 20`, userArgs...)
	if err != nil {
		return web.Fail(err)
	}

	roleList := php.List{}
	for _, role := range roles {
		item := php.NewObject()
		item.Set("type", "role")
		item.Set("id", php.Int(role.ID))
		if role.DisplayName != nil {
			item.Set("name", *role.DisplayName)
		} else {
			item.Set("name", role.Name)
		}
		if role.Members == 1 {
			item.Set("detail", "1 member")
		} else {
			item.Set("detail", strconv.FormatInt(role.Members, 10)+" members")
		}
		roleList = append(roleList, item)
	}
	userList := php.List{}
	for _, user := range users {
		item := php.NewObject()
		item.Set("type", "user")
		item.Set("id", php.Int(user.ID))
		item.Set("name", user.Name)
		item.Set("detail", user.Email)
		userList = append(userList, item)
	}
	data := php.NewObject()
	data.Set("roles", roleList)
	data.Set("users", userList)

	return answer(data)
}
