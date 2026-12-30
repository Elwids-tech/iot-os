package administration

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// What people did across the platform, newest first, for staff who manage
// organizations (spec 024 US1, US2), as the PHP application's ActivityFeed and
// ActivityResource write it.

// activityPerPage is ActivityFeed::PER_PAGE.
const activityPerPage = 50

const (
	userClass = `App\Domain\Shared\Models\User`
	roleClass = `App\Domain\Authorization\Models\Role`
)

// namedByUUID is where a kind's current name is, by subject UUID.
var namedByUUID = []struct{ kind, table, column string }{
	{"device", "devices", "name"}, {"site", "entities", "name"}, {"entity", "entities", "name"},
	{"entity_type", "entity_types", "name"}, {"dashboard", "dashboards", "name"}, {"report", "reports", "title"},
	{"device_profile", "device_profiles", "name"}, {"device_adapter", "device_adapters", "name"},
	{"application", "integration_applications", "name"}, {"workflow", "automation_workflows", "name"},
	{"geofence", "geofences", "name"}, {"billing_account", "billing_accounts", "name"},
	{"organization", "organizations", "name"},
}

// namedByModel are the kinds without a UUID, named by the subject's model.
var namedByModel = map[string]struct{ class, table, column string }{
	"user": {userClass, "users", "name"},
	"role": {roleClass, "roles", "display_name"},
}

// ActivityResource is one event of the feed.
type ActivityResource struct {
	ID           int64                 `json:"id"`
	Action       string                `json:"action"`
	Summary      string                `json:"summary"`
	At           string                `json:"at"`
	Actor        ActivityActor         `json:"actor"`
	Organization *ActivityOrganization `json:"organization"`
	Subject      *ActivitySubject      `json:"subject"`
	Changes      []ActivityChange      `json:"changes"`
	Details      []ActivityDetail      `json:"details"`
}

// ActivityActor is who acted; name and email are null once they were deleted.
type ActivityActor struct {
	ID    int64   `json:"id"`
	Name  *string `json:"name"`
	Email *string `json:"email"`
}

// ActivityOrganization is the organization whose data changed.
type ActivityOrganization struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// ActivitySubject is what was acted on.
type ActivitySubject struct {
	Type *string `json:"type"`
	UUID *string `json:"uuid"`
	Name *string `json:"name"`
}

// ActivityChange is one changed field, as text or a list of text; an opaque change
// only says the field changed.
type ActivityChange struct {
	Field  string `json:"field"`
	From   any    `json:"from"`
	To     any    `json:"to"`
	Opaque bool   `json:"opaque"`
}

// ActivityDetail is one detail the action recorded besides its changes, as text.
type ActivityDetail struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type activityRow struct {
	ID               int64
	Event            *string
	Description      string
	SubjectType      *string
	SubjectID        *int64
	SubjectUUID      *string
	SubjectName      *string
	CauserID         int64
	OrganizationID   *int64
	AttributeChanges *string
	Properties       *string
	CreatedAt        time.Time
}

// PlatformActivity is the feed (`v1.admin.activity.index`): 50 events a page, by
// person, organization or both, paged with `meta.next_cursor`.
func PlatformActivity(r *web.Request) *web.Response {
	if _, _, refused := platformStaff(r); refused != nil {
		return refused
	}
	fields := input.All(r)
	invalid := &api.Invalid{}
	userID, organizationID, refused := activityFilters(r, fields, invalid)
	if refused != nil {
		return refused
	}
	if found := rules.Validate(fields, [][2]string{{"cursor", "sometimes|string|max:512"}}); found.Any() {
		for _, message := range found.Messages("cursor") {
			invalid.Add("cursor", message)
		}
	}
	if invalid.Any() {
		return invalid.Response()
	}

	cursor := api.CursorOf(r)
	condition, after, order, _ := api.CursorPage(cursor)
	where, args := []string{"causer_id is not null"}, []any{}
	if userID != nil {
		where, args = append(where, "causer_type = ?", "causer_id = ?"), append(args, userClass, *userID)
	}
	if organizationID != nil {
		where, args = append(where, "organization_id = ?"), append(args, *organizationID)
	}
	if condition != "" {
		where, args = append(where, condition), append(args, after...)
	}
	rows, err := db.Select[activityRow](r, `select id, event, description, subject_type, subject_id, subject_uuid::text as subject_uuid,
			subject_name, causer_id, organization_id, attribute_changes::text as attribute_changes, properties::text as properties, created_at
		from public.activity_log where `+strings.Join(where, " and ")+` order by id `+order+` limit ?`, append(args, activityPerPage+1)...)
	if err != nil {
		return web.Fail(err)
	}
	entries, err := activityEntries(r, rows)
	if err != nil {
		return web.Fail(err)
	}
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}

	return web.JSON(api.CursorPaginate(r, entries, ids, activityPerPage, cursor))
}

// activityFilters is ListActivityRequest's `user_id` and `organization`, each
// `sometimes|bail` and then `exists`: the person's id and the organization's, when
// they are filled.
func activityFilters(ctx context.Context, fields *php.Object, invalid *api.Invalid) (*int64, *int64, *web.Response) {
	var userID, organizationID *int64
	if value, present := fields.Get("user_id"); present {
		if found := rules.Validate(fields, [][2]string{{"user_id", "integer"}}); found.Any() {
			invalid.Add("user_id", found.First())
		} else {
			id, _ := strconv.ParseInt(strings.TrimSpace(textOf(value)), 10, 64)
			exists, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.users where id = ?)`, id)
			if err != nil {
				return nil, nil, web.Fail(err)
			}
			if !exists {
				invalid.Add("user_id", "The selected user id is invalid.")
			} else {
				userID = &id
			}
		}
	}
	if _, present := fields.Get("organization"); present {
		if found := rules.Validate(fields, [][2]string{{"organization", "uuid"}}); found.Any() {
			invalid.Add("organization", found.First())
		} else {
			value, _ := fields.Values["organization"].(string)
			ids, err := db.Select[int64](ctx, `select id from public.organizations where uuid = ?::uuid`, value)
			if err != nil {
				return nil, nil, web.Fail(err)
			}
			if len(ids) == 0 {
				invalid.Add("organization", "The selected organization is invalid.")
			} else {
				organizationID = &ids[0]
			}
		}
	}

	return userID, organizationID, nil
}

// textOf is a query or body value as text.
func textOf(value php.Value) string {
	switch value := value.(type) {
	case string:
		return value
	case php.Int:
		return strconv.FormatInt(int64(value), 10)
	case php.Float:
		return php.FormatFloat(float64(value))
	}

	return ""
}

// activityEntries names the events: their actors, organizations and subjects.
func activityEntries(ctx context.Context, rows []activityRow) ([]ActivityResource, error) {
	actors := map[int64]struct{ Name, Email string }{}
	organizations := map[int64]ActivityOrganization{}
	var causers, organizationIDs []int64
	for _, row := range rows {
		causers = append(causers, row.CauserID)
		if row.OrganizationID != nil {
			organizationIDs = append(organizationIDs, *row.OrganizationID)
		}
	}
	if len(causers) > 0 {
		found, err := db.Select[struct {
			ID          int64
			Name, Email string
		}](ctx, `select id, name, email from public.users where id in (?)`, db.In(causers))
		if err != nil {
			return nil, err
		}
		for _, actor := range found {
			actors[actor.ID] = struct{ Name, Email string }{actor.Name, actor.Email}
		}
	}
	if len(organizationIDs) > 0 {
		found, err := db.Select[struct {
			ID         int64
			UUID, Name string
		}](ctx, `select id, uuid::text as uuid, name from public.organizations where id in (?)`, db.In(organizationIDs))
		if err != nil {
			return nil, err
		}
		for _, organization := range found {
			organizations[organization.ID] = ActivityOrganization{UUID: organization.UUID, Name: organization.Name}
		}
	}
	names, err := subjectNames(ctx, rows)
	if err != nil {
		return nil, err
	}

	entries := make([]ActivityResource, len(rows))
	for i, row := range rows {
		action := row.Description
		if row.Event != nil {
			action = *row.Event
		}
		details := jsonObject(row.Properties)
		kind := audit.Kind(action)
		name := row.SubjectName
		if found, named := names[subjectKey(row, kind)]; named {
			name = &found
		}
		entry := ActivityResource{ID: row.ID, Action: action, Summary: audit.Summary(action, details), At: api.Time(row.CreatedAt),
			Actor: ActivityActor{ID: row.CauserID}, Changes: activityChanges(row, details), Details: activityDetails(details, name)}
		if actor, found := actors[row.CauserID]; found {
			entry.Actor.Name, entry.Actor.Email = &actor.Name, &actor.Email
		}
		if row.OrganizationID != nil {
			if organization, found := organizations[*row.OrganizationID]; found {
				entry.Organization = &organization
			}
		}
		if kind != nil || row.SubjectUUID != nil || name != nil {
			entry.Subject = &ActivitySubject{Type: kind, UUID: row.SubjectUUID, Name: name}
		}
		entries[i] = entry
	}

	return entries, nil
}

// subjectNames are the current names of the events' subjects, by subjectKey: one query
// a kind. The kind here is the event's own code's, as ActivityFeed groups them.
func subjectNames(ctx context.Context, rows []activityRow) (map[string]string, error) {
	names := map[string]string{}
	byKind := map[string][]activityRow{}
	for _, row := range rows {
		event := ""
		if row.Event != nil {
			event = *row.Event
		}
		kind := ""
		if found := audit.Kind(event); found != nil {
			kind = *found
		}
		byKind[kind] = append(byKind[kind], row)
	}
	for _, named := range namedByUUID {
		var uuids []string
		for _, row := range byKind[named.kind] {
			if row.SubjectUUID != nil {
				uuids = append(uuids, *row.SubjectUUID)
			}
		}
		if len(uuids) == 0 {
			continue
		}
		found, err := db.Select[struct {
			UUID string
			Name *string
		}](ctx, `select uuid::text as uuid, `+named.column+` as name from public.`+named.table+` where uuid::text in (?)`, db.In(uuids))
		if err != nil {
			return nil, err
		}
		for _, subject := range found {
			names[named.kind+":"+subject.UUID] = deref(subject.Name)
		}
	}
	for kind, named := range namedByModel {
		var ids []int64
		for _, row := range byKind[kind] {
			if row.SubjectType != nil && *row.SubjectType == named.class && row.SubjectID != nil {
				ids = append(ids, *row.SubjectID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		found, err := db.Select[struct {
			ID   int64
			Name *string
		}](ctx, `select id, `+named.column+` as name from public.`+named.table+` where id in (?)`, db.In(ids))
		if err != nil {
			return nil, err
		}
		for _, subject := range found {
			names[kind+":#"+strconv.FormatInt(subject.ID, 10)] = deref(subject.Name)
		}
	}

	return names, nil
}

func deref(text *string) string {
	if text == nil {
		return ""
	}

	return *text
}

// subjectKey finds an event's subject among subjectNames.
func subjectKey(row activityRow, kind *string) string {
	k := ""
	if kind != nil {
		k = *kind
	}
	if _, byModel := namedByModel[k]; byModel {
		id := ""
		if row.SubjectID != nil {
			id = strconv.FormatInt(*row.SubjectID, 10)
		}

		return k + ":#" + id
	}

	return k + ":" + deref(row.SubjectUUID)
}

// jsonObject is a stored JSON column as the model's `collection` cast reads it, keys
// in their stored order; nil for null.
func jsonObject(stored *string) *php.Object {
	if stored == nil {
		return nil
	}
	value, isJSON := php.Decode([]byte(*stored))
	if !isJSON {
		return nil
	}
	switch value := value.(type) {
	case *php.Object:
		return value
	case php.List:
		object := php.NewObject()
		for i, item := range value {
			object.Set(strconv.Itoa(i), item)
		}

		return object
	}

	return nil
}

// activityChanges are the field changes, then the fields only named as changed
// (`details.changed`).
func activityChanges(row activityRow, details *php.Object) []ActivityChange {
	changes := []ActivityChange{}
	if recorded := jsonObject(row.AttributeChanges); recorded != nil {
		attributes, _ := php.ObjectOf(recorded.Values["attributes"])
		old, _ := php.ObjectOf(recorded.Values["old"])
		if attributes != nil {
			for _, field := range attributes.Keys {
				var from php.Value
				if old != nil {
					from = old.Values[field]
				}
				changes = append(changes, ActivityChange{Field: field, From: activityText(from), To: activityText(attributes.Values[field])})
			}
		}
	}
	if details != nil {
		if changed, isList := details.Values["changed"].(php.List); isList {
			for _, field := range changed {
				changes = append(changes, ActivityChange{Field: phpString(field), Opaque: true})
			}
		} else if changed, isObject := details.Values["changed"].(*php.Object); isObject {
			for _, key := range changed.Keys {
				changes = append(changes, ActivityChange{Field: phpString(changed.Values[key]), Opaque: true})
			}
		}
	}

	return changes
}

// identifier is a detail key people cannot read.
var identifier = regexp.MustCompile(`(^|_)(uuid|hash|id)$`)

// activityDetails are the details as text, without identifiers, the fields already
// listed as changed, or a repeat of the subject's name.
func activityDetails(details *php.Object, subjectName *string) []ActivityDetail {
	text := []ActivityDetail{}
	if details == nil {
		return text
	}
	for _, key := range details.Keys {
		value := details.Values[key]
		if key == "changed" || value == nil || identifier.MatchString(key) {
			continue
		}
		var written string
		switch shown := activityText(value).(type) {
		case []string:
			written = strings.Join(shown, ", ")
		case string:
			written = shown
		}
		if subjectName == nil || written != *subjectName {
			text = append(text, ActivityDetail{Key: key, Value: written})
		}
	}

	return text
}

// activityText is a value as ActivityFeed::text writes it: scalars as text, lists of
// scalars as lists, anything else as JSON cut to 200 columns; nil for null.
func activityText(value php.Value) any {
	switch value := value.(type) {
	case nil:
		return nil
	case bool:
		if value {
			return "Yes"
		}

		return "No"
	case string, php.Int, php.Float:
		return strimwidth(phpString(value), 200)
	case php.List:
		listed := make([]string, len(value))
		for i, item := range value {
			switch item.(type) {
			case string, php.Int, php.Float, bool:
				listed[i] = phpString(item)
			default:
				return strimwidth(php.EncodeFlags(value, true, true), 200)
			}
		}

		return listed
	}

	return strimwidth(php.EncodeFlags(value, true, true), 200)
}

// phpString is PHP's (string) cast of a scalar.
func phpString(value php.Value) string {
	switch value := value.(type) {
	case string:
		return value
	case php.Int:
		return strconv.FormatInt(int64(value), 10)
	case php.Float:
		// `precision` is 14 for a cast, not the shortest form json_encode writes.
		return strconv.FormatFloat(float64(value), 'G', 14, 64)
	case bool:
		if value {
			return "1"
		}
	}

	return ""
}

// strimwidth is mb_strimwidth(text, 0, width, '…').
func strimwidth(text string, width int) string {
	if php.Width(text) <= width {
		return text
	}
	used := 0
	for i, r := range text {
		if used+php.Width(string(r)) > width-1 {
			return text[:i] + "…"
		}
		used += php.Width(string(r))
	}

	return text
}
