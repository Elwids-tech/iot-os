// Package sharing holds who may open something its author made, beside the author: the whole
// organization, or the members and roles it is shared with, each to view or to edit. Dashboards and
// reports are shared by it; what a share allows is for them to say.
package sharing

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// most is the most members and roles one thing is shared with.
const most = 100

// The access of what is shared: open to the whole organization, or only to its author and the
// shares listed.
const (
	Organization = "organization"
	Restricted   = "restricted"
)

// The levels of a share.
const (
	View = "view"
	Edit = "edit"
)

// Shares is the table that holds the shares of one kind of thing, and its column that names the
// thing. Both are written into queries, so they are only ever constants.
type Shares struct{ Table, Column string }

// Mine is the condition that a share, named share in the query, is the person's own or one of
// their roles' here. MineArgs are its arguments.
const Mine = `(share.user_id = ? or share.role_id in (
		       select assignment.role_id from public.model_has_roles assignment
		        where assignment.model_type = ? and assignment.model_id = ? and assignment.organization_id = ?))`

// MineArgs are the arguments of Mine.
func MineArgs(in *access.Context) []any {
	return []any{in.User.ID, php.User, in.User.ID, in.OrganizationID}
}

// Levels is the strongest level each thing is shared with the person, directly or through one of
// their roles here.
func (s Shares) Levels(ctx context.Context, in *access.Context, ids ...int64) (map[int64]string, error) {
	levels := map[int64]string{}
	if len(ids) == 0 {
		return levels, nil
	}
	found, err := db.Select[struct {
		ID    int64
		Level string
	}](ctx, `
		select share.`+s.Column+` as id, share.level from `+s.Table+` share
		 where share.`+s.Column+` = any(?) and `+Mine+`
		 order by share.id`, append([]any{ids}, MineArgs(in)...)...)
	if err != nil {
		return nil, err
	}
	for _, share := range found {
		if levels[share.ID] != Edit {
			levels[share.ID] = share.Level
		}
	}

	return levels, nil
}

// one is a role or a member something is shared with.
type one struct {
	role  bool
	id    int64
	level string
}

// Asked is who a request shares something with.
type Asked struct {
	Access string
	shares []one
}

// Read is the access and the shares a request asks for. A share with the author adds nothing and is
// left out, and a role or member named twice keeps its first share. Nobody outside the organization
// is accepted.
func Read(r *web.Request, author *int64) (*Asked, *web.Response) {
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"access", "required|in:organization,restricted"},
		{"shares", "present|array|max:" + strconv.Itoa(most)},
		{"shares.*.type", "required|in:role,user"},
		{"shares.*.id", "required|integer"},
		{"shares.*.level", "required|in:view,edit"},
	}); invalid.Any() {
		return nil, invalid.Response()
	}
	accessValue, _ := fields.Get("access")
	asked := &Asked{Access: rules.String(accessValue)}
	var roles, users []int64
	if sent, _ := fields.Get("shares"); sent != nil {
		rows, _ := php.ObjectOf(sent)
		for _, key := range rows.Keys {
			item, _ := php.ObjectOf(rows.Values[key])
			kind, _ := item.Get("type")
			id, _ := item.Get("id")
			level, _ := item.Get("level")
			share := one{role: rules.String(kind) == "role", id: rules.Whole(id), level: rules.String(level)}
			switch {
			case share.role && !slices.Contains(roles, share.id):
				roles = append(roles, share.id)
			case !share.role && !slices.Contains(users, share.id) && (author == nil || share.id != *author):
				users = append(users, share.id)
			default:
				continue
			}
			asked.shares = append(asked.shares, share)
		}
	}
	foreign, err := outsiders(r.Context(), access.In(r.Context()).OrganizationID, roles, users)
	if err != nil {
		return nil, web.Fail(err)
	}
	if foreign {
		invalid := &api.Invalid{}
		invalid.Add("shares", "Share only with roles and members of this organization.")

		return nil, invalid.Response()
	}

	return asked, nil
}

// Replace writes the shares asked for in place of those there are, in the caller's transaction.
func (s Shares) Replace(ctx context.Context, id int64, asked *Asked) error {
	if _, err := db.Exec(ctx, `delete from `+s.Table+` where `+s.Column+` = ?`, id); err != nil {
		return err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second).Format(time.DateTime)
	for _, share := range asked.shares {
		column := "user_id"
		if share.role {
			column = "role_id"
		}
		if _, err := db.Exec(ctx, `insert into `+s.Table+` (`+s.Column+`, `+column+`, level, created_at, updated_at) values (?, ?, ?, ?, ?)`,
			id, share.id, share.level, now, now); err != nil {
			return err
		}
	}

	return nil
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

// Summary is who can open something, in words, for the activity log.
type Summary struct {
	Access string
	Shares []string
}

// Summary is who can open the thing now.
func (s Shares) Summary(ctx context.Context, id int64, accessValue string) (Summary, error) {
	views, err := s.of(ctx, id)
	if err != nil {
		return Summary{}, err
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

	return Summary{Access: accessValue, Shares: words}, nil
}

// Changes are the fields that differ, new values and old, none when nothing does.
func (before Summary) Changes(after Summary) (changed, old map[string]any) {
	changed, old = map[string]any{}, map[string]any{}
	if before.Access != after.Access {
		changed["access"], old["access"] = after.Access, before.Access
	}
	if !slices.Equal(before.Shares, after.Shares) {
		changed["shares"], old["shares"] = after.Shares, before.Shares
	}

	return changed, old
}

// Author is whose something is. Nobody's once their account is deleted.
type Author struct {
	ID   *int64
	Name *string
}

// Shown is who can open something, as the Share dialog shows it: the access, the author and the
// shares, roles first, each kind by name.
func (s Shares) Shown(ctx context.Context, id int64, accessValue string, author Author) (*php.Object, error) {
	views, err := s.of(ctx, id)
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
	shown := php.NewObject()
	shown.Set("access", accessValue)
	var owner php.Value
	if author.ID != nil {
		by := php.NewObject()
		by.Set("id", php.Int(*author.ID))
		by.Set("name", text(author.Name))
		owner = by
	}
	shown.Set("owner", owner)
	shown.Set("shares", shares)

	return shown, nil
}

func text(value *string) php.Value {
	if value == nil {
		return nil
	}

	return *value
}

// shareView is a share as the Share dialog shows it.
type shareView struct {
	role   bool
	id     int64
	name   php.Value
	detail php.Value
	level  string
}

// of reads the shares of one thing in the order the Share dialog lists them: roles
// before members, each by its name in lower case, in the order they were saved
// otherwise.
func (s Shares) of(ctx context.Context, thing int64) ([]shareView, error) {
	rows, err := db.Select[struct {
		RoleID          *int64
		UserID          *int64
		Level           string
		RoleName        *string
		RoleDisplayName *string
		UserName        *string
		UserEmail       *string
	}](ctx, `
		select s.role_id, s.user_id, s.level, r.name as role_name, r.display_name as role_display_name,
		       u.name as user_name, u.email as user_email
		  from `+s.Table+` s
		  left join public.roles r on r.id = s.role_id
		  left join public.users u on u.id = s.user_id
		 where s.`+s.Column+` = ?
		 order by s.id`, thing)
	if err != nil {
		return nil, err
	}
	views := make([]shareView, 0, len(rows))
	for _, row := range rows {
		if row.RoleID != nil {
			label := text(row.RoleDisplayName)
			if label == nil {
				label = text(row.RoleName)
			}
			views = append(views, shareView{role: true, id: *row.RoleID, name: label, detail: "Role", level: row.Level})

			continue
		}
		var id int64
		if row.UserID != nil {
			id = *row.UserID
		}
		views = append(views, shareView{id: id, name: text(row.UserName), detail: text(row.UserEmail), level: row.Level})
	}
	sortKey := func(view shareView) string {
		prefix := "1"
		if view.role {
			prefix = "0"
		}
		named, _ := view.name.(string)

		return prefix + strings.ToLower(named)
	}
	slices.SortStableFunc(views, func(a, b shareView) int { return strings.Compare(sortKey(a), sortKey(b)) })

	return views, nil
}

// Targets answers with the first roles and members of the organization matching a search, for the
// Share dialog. Who may ask is for the caller to say.
func Targets(r *web.Request) *web.Response {
	in := access.In(r.Context())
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

	answered := php.NewObject()
	answered.Set("data", data)

	return runtime.JSON(answered)
}
