package signup

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// The states of a sign-up: stored, and `expired`, which the list shows for a waiting
// sign-up whose link ran out.
const (
	Waiting   = "waiting"
	Completed = "completed"
	Refused   = "refused"
	Expired   = "expired"
)

// Resource is SignUpResource: a sign-up in the platform's list, never its password or
// its link.
type Resource struct {
	UUID             string        `json:"uuid"`
	Name             string        `json:"name"`
	Email            string        `json:"email"`
	OrganizationName string        `json:"organization_name"`
	State            string        `json:"state"`
	RefusalReason    *string       `json:"refusal_reason"`
	Sends            int           `json:"sends"`
	CreatedAt        string        `json:"created_at"`
	CompletedAt      *string       `json:"completed_at"`
	Organization     *Organization `json:"organization"`
	UserID           *int64        `json:"user_id"`
	IPAddress        *string       `json:"ip_address"`
}

// Organization is the organization a sign-up created, while it exists.
type Organization struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

type listedRow struct {
	UUID             string
	Name             string
	Email            string
	OrganizationName string
	State            string
	RefusalReason    *string
	Sends            int
	TokenExpiresAt   *time.Time
	CreatedAt        time.Time
	CompletedAt      *time.Time
	UserID           *int64
	IPAddress        *string
	OrganizationUUID *string
	Organization     *string
}

// indexWritten are the list's rules.
var indexWritten = [][2]string{
	{"state", "nullable|in:waiting,expired,completed,refused"},
	{"search", "nullable|string|max:255"},
	{"per_page", "nullable|integer"},
}

// PlatformSignUps lists who signed up, newest first (`v1.admin.sign-ups.index`), for
// platform staff who manage organizations (FR-028).
func PlatformSignUps(r *web.Request) *web.Response {
	user := authentication.Current(r)
	allowed := user.IsSuperAdmin
	if !allowed {
		platform, err := authorization.Platform(r, user.ID)
		if err != nil {
			return web.Fail(err)
		}
		allowed = platform[authorization.PlatformManageOrganizations]
	}
	if !allowed {
		return api.Message(http.StatusForbidden, "This action is unauthorized.")
	}

	query := api.Query(r)
	fields := php.NewObject()
	for _, name := range []string{"state", "search", "per_page"} {
		if value, given := query[name]; given {
			fields.Set(name, queryValue(value))
		}
	}
	if invalid := rules.Validate(fields, indexWritten); invalid.Any() {
		return invalid.Response()
	}

	search, _ := query["search"].(string)
	search = strings.Trim(search, " \t\n\r\x00\x0B")
	state, _ := query["state"].(string)
	perPage := min(max(perPageOf(query["per_page"]), 1), 100)
	page := api.PageNumber(r)
	now := date.Now(r).UTC()

	var conditions []string
	var args []any
	switch state {
	case Waiting:
		conditions, args = append(conditions, `s.state = 'waiting' and s.token_expires_at > ?`), append(args, now)
	case Expired:
		conditions, args = append(conditions, `s.state = 'waiting' and (s.token_expires_at is null or s.token_expires_at <= ?)`), append(args, now)
	case Completed, Refused:
		conditions, args = append(conditions, `s.state = ?`), append(args, state)
	}
	if search != "" {
		like := "%" + search + "%"
		conditions = append(conditions, `(s.name::text ilike ? or s.email::text ilike ? or s.organization_name::text ilike ?)`)
		args = append(args, like, like, like)
	}
	where := ""
	if len(conditions) > 0 {
		where = " where " + strings.Join(conditions, " and ")
	}

	total, err := db.SelectOne[int](r, `select count(*) from public.sign_ups s`+where, args...)
	if err != nil {
		return web.Fail(err)
	}
	rows, err := db.Select[listedRow](r, `select s.uuid::text as uuid, s.name, s.email, s.organization_name, s.state, s.refusal_reason, s.sends,
			s.token_expires_at, s.created_at, s.completed_at, s.user_id, host(s.ip_address) as ip_address,
			o.uuid::text as organization_uuid, o.name as organization
		from public.sign_ups s left join public.organizations o on o.id = s.organization_id and o.deleted_at is null`+where+`
		order by s.created_at desc, s.id desc limit ? offset ?`, append(args, perPage, (page-1)*perPage)...)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(api.Paginate(r, resources(r, rows, now), total, page, perPage))
}

func resources(_ context.Context, rows []listedRow, now time.Time) []Resource {
	listed := make([]Resource, len(rows))
	for i, row := range rows {
		state := row.State
		if state == Waiting && (row.TokenExpiresAt == nil || !row.TokenExpiresAt.After(now)) {
			state = Expired
		}
		listed[i] = Resource{
			UUID: row.UUID, Name: row.Name, Email: row.Email, OrganizationName: row.OrganizationName, State: state,
			RefusalReason: row.RefusalReason, Sends: row.Sends, CreatedAt: zulu(row.CreatedAt), CompletedAt: zuluOrNull(row.CompletedAt),
			UserID: row.UserID, IPAddress: row.IPAddress,
		}
		if row.OrganizationUUID != nil {
			listed[i].Organization = &Organization{UUID: *row.OrganizationUUID, Name: *row.Organization}
		}
	}

	return listed
}

// queryValue is a query value as the validator reads it: text, or a list of them.
func queryValue(value any) php.Value {
	if list, isList := value.([]any); isList {
		values := make(php.List, len(list))
		for i, item := range list {
			values[i] = queryValue(item)
		}

		return values
	}

	return value
}

// perPageOf is `(int) $request->query('per_page', 25)`.
func perPageOf(value any) int {
	if value == nil {
		return 25
	}
	if text, isText := value.(string); isText {
		return int(rules.Whole(text))
	}
	if list, isList := value.([]any); isList && len(list) > 0 && slices.ContainsFunc(list, func(any) bool { return true }) {
		return 1
	}

	return 0
}

// zulu is Carbon's toIso8601ZuluString: to the second, in UTC, ending in `Z`.
func zulu(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05Z") }

func zuluOrNull(at *time.Time) *string {
	if at == nil {
		return nil
	}
	text := zulu(*at)

	return &text
}
