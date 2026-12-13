package profiles

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// More of the studio's permissions (DeviceProfilePermission).
const (
	permissionCreate      = "DeviceProfile.create"
	permissionUpdate      = "DeviceProfile.update"
	permissionDeleteDraft = "DeviceProfile.delete-draft"
	permissionPublish     = "DeviceProfile.publish"
)

// groupClass is the PHP model a missing group's 404 names.
const groupClass = `App\Domain\DeviceProfiles\Models\ProfileParameterGroup`

func init() {
	access.Bind(access.Binding{Parameter: "group", After: "parameter-groups", Table: "profile_parameter_groups", Class: groupClass})
}

// codeShape is the rule a profile's or group's code follows.
const codeShape = `regex:/^[a-z0-9][a-z0-9.-]*$/`

// conflict is ProfileDraftConflictException as bootstrap/app.php renders it: another
// author changed the draft since the request's revision was read.
func conflict() error {
	answer := php.NewObject()
	answer.Set("message", "This profile was changed by another author. Reload it before saving.")
	answer.Set("code", "profile.draft_conflict")
	res := web.JSON(value{answer})
	res.Status = http.StatusConflict

	return input.Refuse(res)
}

// refusal is `abort(422, $message)`.
func refusal(message string) error {
	return input.Refuse(api.Message(http.StatusUnprocessableEntity, message))
}

// now is the moment a write records, to the second as Laravel writes it.
func now(ctx context.Context) time.Time { return date.Now(ctx).UTC().Truncate(time.Second) }

// uniqueViolation is whether the database refused a row it already has.
func uniqueViolation(err error) bool {
	var coded interface{ SQLState() string }

	return errors.As(err, &coded) && coded.SQLState() == "23505"
}

// subject is the profile as the activity log names it.
func subject(p *profileRow) *audit.Subject {
	return &audit.Subject{Type: profileClass, ID: p.ID, UUID: p.UUID, Name: p.Name}
}

// answerOf is the response a write ends with: its refusal, a failure, or nil to go on.
func answerOf(err error) *web.Response {
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return nil
}

// allInput is `$request->all()`: the query's fields, with the JSON body's over them.
func allInput(r *web.Request) *php.Object {
	fields := php.NewObject()
	for name, sent := range api.Query(r) {
		fields.Set(name, rules.From(sent))
	}
	body := input.JSON(r)
	for _, key := range body.Keys {
		fields.Set(key, body.Values[key])
	}

	return fields
}

// validated is `$request->validated()`: the fields the rules name that were sent.
func validated(fields *php.Object, names ...string) *php.Object {
	kept := php.NewObject()
	for _, name := range names {
		if v, sent := fields.Get(name); sent {
			kept.Set(name, v)
		}
	}

	return kept
}

// draft is the profile's own fields an edit records (DeviceProfileAuthoring::DIFFED
// and `extensions`).
type draft struct {
	Code        string
	Name        string
	Description *string
	Category    *string
	Extensions  php.Value
}

func draftOf(p *profileRow) draft {
	return draft{Code: p.Code, Name: p.Name, Description: p.Description, Category: p.Category, Extensions: decoded(p.Extensions)}
}

// mutate is DeviceProfileAuthoring::mutate: under the profile's lock, the expected
// draft revision checked, an archived profile refused, the draft begun (a published
// profile becomes a draft again, its draft revision counted), the change applied and
// recorded. The change returns the code, key or name of what it changed, or "".
func mutate(ctx context.Context, expected *int64, change string, apply func(ctx context.Context, locked *profileRow) (string, error)) (*profileRow, error) {
	return mutateProfile(ctx, access.In(ctx).BoundAt("profile").ID, expected, change, false, apply)
}

// mutateProfile is mutate of the profile with this id. With unrecorded, an update's
// record lists no changed fields: an assistant's identity change is written apart
// from the locked model, which DeviceProfileAuthoring then records unchanged.
func mutateProfile(ctx context.Context, id int64, expected *int64, change string, unrecorded bool,
	apply func(ctx context.Context, locked *profileRow) (string, error)) (*profileRow, error) {
	in := access.In(ctx)
	var fresh *profileRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := profileByID(ctx, id, true)
		if err != nil {
			return err
		}
		if expected != nil && locked.DraftRevision != *expected {
			return conflict()
		}
		if locked.Status == "archived" {
			return refusal("Archived profiles cannot be edited.")
		}
		if locked.Status == "published" {
			locked.Status = "draft"
		}
		locked.DraftRevision++
		before := draftOf(locked)
		item, err := apply(ctx, locked)
		if err != nil {
			return err
		}
		var extensions *string
		if locked.Extensions != nil {
			extensions = locked.Extensions
		}
		at := now(ctx)
		if _, err := db.Exec(ctx, `update public.device_profiles set code = ?, name = ?, description = ?, category = ?, extensions = ?::jsonb, status = ?,
			draft_revision = ?, updated_by = ?, updated_at = ? where id = ?`,
			locked.Code, locked.Name, locked.Description, locked.Category, extensions, locked.Status, locked.DraftRevision, in.User.ID, at, locked.ID); err != nil {
			return err
		}
		recorded := locked
		if unrecorded {
			unchanged := *locked
			unchanged.Code, unchanged.Name, unchanged.Description, unchanged.Category = before.Code, before.Name, before.Description, before.Category
			recorded = &unchanged
		}
		if err := record(ctx, recorded, change, item, before); err != nil {
			return err
		}
		fresh, err = profileByID(ctx, id, false)

		return err
	})
	if err != nil && uniqueViolation(err) {
		// A parameter's key, or else a profile's or group's code.
		field := "code"
		if strings.Contains(err.Error(), "profile_parameters") {
			field = "key"
		}

		return nil, input.Refuse(api.Refused(field, "This "+field+" is already in use. Choose a unique value."))
	}

	return fresh, err
}

// record is DeviceProfileAuthoring::record.
func record(ctx context.Context, p *profileRow, change, item string, before draft) error {
	in := access.In(ctx)
	organization, actor := p.OrganizationID, in.User.ID
	if change == "updated" {
		after := draftOf(p)
		details := map[string]any{"draft_revision": p.DraftRevision}
		if !looselyEqual(before.Extensions, after.Extensions) {
			details["changed"] = []string{"extensions"}
		}
		changed, old := map[string]any{}, map[string]any{}
		compare := func(field string, was, is any) {
			if !reflect.DeepEqual(was, is) {
				changed[field], old[field] = is, was
			}
		}
		compare("code", before.Code, after.Code)
		compare("name", before.Name, after.Name)
		compare("description", nullable(before.Description), nullable(after.Description))
		compare("category", nullable(before.Category), nullable(after.Category))

		return audit.Record(ctx, audit.Entry{Action: "device_profile.updated", Organization: organization, Actor: &actor, Subject: subject(p),
			Details: details, Changed: changed, Old: old})
	}
	details := map[string]any{"change": change, "draft_revision": p.DraftRevision}
	if item != "" {
		details["item"] = item
	}

	return audit.Record(ctx, audit.Entry{Action: "device_profile.draft_changed", Organization: organization, Actor: &actor, Subject: subject(p), Details: details})
}

// nullable is a text column's value for a comparison: nil where it is null.
func nullable(text *string) any {
	if text == nil {
		return nil
	}

	return *text
}

// looselyEqual is PHP's `==` of two decoded arrays: the same keys with loosely equal
// values, in any order.
func looselyEqual(a, b php.Value) bool {
	return string(php.EncodeCanonical(a)) == string(php.EncodeCanonical(b))
}

// snapshot is DeviceProfileAuthoring::snapshot: the profile under its lock, its draft
// revision checked when the request names one.
func snapshot(ctx context.Context, expected *int64, read func(ctx context.Context, locked *profileRow) error) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := boundProfile(ctx, true)
		if err != nil {
			return err
		}
		if expected != nil && locked.DraftRevision != *expected {
			return conflict()
		}

		return read(ctx, locked)
	})
}

// revisionRule is the draft revision every change names.
var revisionRule = [2]string{"draft_revision", "required|integer|min:1"}

// requiredRevision validates the request's draft revision alone and reads it.
func requiredRevision(r *web.Request) (int64, *web.Response) {
	fields := allInput(r)
	if invalid := rules.Validate(fields, [][2]string{revisionRule}); invalid.Any() {
		return 0, invalid.Response()
	}
	revision, _ := fields.Get("draft_revision")

	return rules.Whole(revision), nil
}

// Store answers POST .../device-profiles: a new draft profile, 201.
func Store(r *web.Request) *web.Response {
	ctx := r.Context()
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"code", "required|string|max:255|" + codeShape}, {"name", "required|string|max:255"}, {"description", "nullable|string"},
		{"category", "nullable|string|max:255"}, {"extensions", "nullable|array"}, {"status", "prohibited"}, {"organization_id", "prohibited"},
	}); invalid.Any() {
		return invalid.Response()
	}
	if refused := access.Authorize(ctx, permissionCreate); refused != nil {
		return refused
	}
	in := access.In(ctx)
	given := validated(fields, "code", "name", "description", "category", "extensions")
	var made *profileRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		var extensions *string
		if v, sent := given.Get("extensions"); sent && v != nil {
			text := string(php.Encode(v))
			extensions = &text
		}
		at := now(ctx)
		id, err := db.SelectOne[int64](ctx, `insert into public.device_profiles (code, name, description, category, extensions, organization_id, status,
				created_by, updated_by, uuid, revision, draft_revision, created_at, updated_at)
			values (?, ?, ?, ?, ?::jsonb, ?, 'draft', ?, ?, gen_random_uuid(), 0, 1, ?, ?) returning id`,
			rules.String(given.Values["code"]), rules.String(given.Values["name"]), textValue(given, "description"), textValue(given, "category"),
			extensions, in.OrganizationID, in.User.ID, in.User.ID, at, at)
		if err != nil {
			return err
		}
		found, err := db.Select[profileRow](ctx, `select `+profileColumns+` from public.device_profiles where id = ?`, id)
		if err != nil {
			return err
		}
		made = &found[0]
		organization, actor := in.OrganizationID, in.User.ID

		return audit.Record(ctx, audit.Entry{Action: "device_profile.created", Organization: &organization, Actor: &actor, Subject: subject(made),
			Details: map[string]any{"code": made.Code}})
	})
	if err != nil && uniqueViolation(err) {
		return api.Refused("code", "This profile code is already in use in this organization.")
	}
	if answer := answerOf(err); answer != nil {
		return answer
	}
	// The resource of the model as made: what was not given reads null.
	view := profileView(made)
	view.Set("updated_at", iso8601(made.UpdatedAt))
	res := web.JSON(dataOf(view))
	res.Status = http.StatusCreated

	return res
}

// textValue is a validated text field as a column takes it: nil where it is null or
// was not sent.
func textValue(fields *php.Object, name string) *string {
	text, isText := fields.Values[name].(string)
	if !isText {
		return nil
	}

	return &text
}

// Update answers PATCH .../device-profiles/{profile}: the profile's own fields changed,
// with the profile as the studio edits it.
func Update(r *web.Request) *web.Response {
	ctx := r.Context()
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"code", "sometimes|string|max:255|" + codeShape}, {"name", "sometimes|string|max:255"}, {"description", "nullable|string"},
		{"category", "nullable|string|max:255"}, {"extensions", "nullable|array"}, revisionRule,
		{"status", "prohibited"}, {"organization_id", "prohibited"}, {"revision", "prohibited"},
	}); invalid.Any() {
		return invalid.Response()
	}
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	given := validated(fields, "code", "name", "description", "category", "extensions")
	expected := rules.Whole(fields.Values["draft_revision"])
	var view *php.Object
	fresh, err := mutate(ctx, &expected, "updated", func(ctx context.Context, locked *profileRow) (string, error) {
		for _, key := range given.Keys {
			v := given.Values[key]
			switch key {
			case "code":
				locked.Code = rules.String(v)
			case "name":
				locked.Name = rules.String(v)
			case "description":
				locked.Description = textValue(given, key)
			case "category":
				locked.Category = textValue(given, key)
			case "extensions":
				if v == nil {
					locked.Extensions = nil
				} else {
					text := string(php.Encode(v))
					locked.Extensions = &text
				}
			}
		}

		return "", nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		view, err = authoringState(ctx, fresh)

		return err
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(dataOf(view))
}

// Destroy answers DELETE .../device-profiles/{profile}: an unused draft deleted, 204.
func Destroy(r *web.Request) *web.Response {
	if refused := allowed(r, permissionDeleteDraft); refused != nil {
		return refused
	}
	revision, invalid := requiredRevision(r)
	if invalid != nil {
		return invalid
	}
	err := snapshot(r.Context(), &revision, func(ctx context.Context, locked *profileRow) error {
		if locked.Status != "draft" {
			return refusal("Only an unused draft may be deleted.")
		}
		// DeviceProfile::deleting.
		held, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_profile_artifacts where device_profile_id = ?)
			or exists (select 1 from public.transport_bindings where device_profile_id = ?)`, locked.ID, locked.ID)
		if err != nil {
			return err
		}
		if held {
			return refusal("A profile with published artifacts or transport bindings cannot be deleted.")
		}
		at := now(ctx)
		if _, err := db.Exec(ctx, `update public.device_profiles set deleted_at = ?, updated_at = ? where id = ?`, at, at, locked.ID); err != nil {
			return err
		}
		actor := access.In(ctx).User.ID

		return audit.Record(ctx, audit.Entry{Action: "device_profile.deleted", Organization: locked.OrganizationID, Actor: &actor, Subject: subject(locked),
			Details: map[string]any{"code": locked.Code}})
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}

	return &web.Response{Status: http.StatusNoContent}
}

// Archive answers POST .../device-profiles/{profile}/archive: a profile nothing uses
// leaves the pickers; it keeps its versions.
func Archive(r *web.Request) *web.Response {
	return transition(r, func(ctx context.Context, locked *profileRow) (string, string, error) {
		if locked.Status == "archived" {
			return "", "", refusal("This profile is already archived.")
		}
		// The status is what marks unpublished changes, so archiving them would lose that mark.
		if locked.Status == "draft" && locked.Revision > 0 {
			return "", "", refusal("Publish or undo the unpublished changes before archiving this profile.")
		}
		uses, err := usesOf(ctx, locked)
		if err != nil {
			return "", "", err
		}
		if len(uses) > 0 {
			return "", "", refusal("This profile is still used by " + strings.Join(uses, ", ") + ".")
		}

		return "archived", "device_profile.archived", nil
	})
}

// Restore answers POST .../device-profiles/{profile}/restore: an archived profile back
// as published, or as a draft when it was never published.
func Restore(r *web.Request) *web.Response {
	return transition(r, func(ctx context.Context, locked *profileRow) (string, string, error) {
		if locked.Status != "archived" {
			return "", "", refusal("This profile is not archived.")
		}
		if locked.Revision > 0 {
			return "published", "device_profile.restored", nil
		}

		return "draft", "device_profile.restored", nil
	})
}

// transition is ArchiveDeviceProfile's archive and restore: the status the check
// chooses, the draft revision counted, recorded, and the profile answered.
func transition(r *web.Request, check func(ctx context.Context, locked *profileRow) (string, string, error)) *web.Response {
	if refused := allowed(r, permissionPublish); refused != nil {
		return refused
	}
	revision, invalid := requiredRevision(r)
	if invalid != nil {
		return invalid
	}
	var fresh *profileRow
	err := snapshot(r.Context(), &revision, func(ctx context.Context, locked *profileRow) error {
		status, event, err := check(ctx, locked)
		if err != nil {
			return err
		}
		actor := access.In(ctx).User.ID
		if _, err := db.Exec(ctx, `update public.device_profiles set status = ?, draft_revision = ?, updated_by = ?, updated_at = ? where id = ?`,
			status, locked.DraftRevision+1, actor, now(ctx), locked.ID); err != nil {
			return err
		}
		if err := audit.Record(ctx, audit.Entry{Action: event, Organization: locked.OrganizationID, Actor: &actor, Subject: subject(locked),
			Details: map[string]any{"code": locked.Code}}); err != nil {
			return err
		}
		fresh, err = boundProfile(ctx, false)

		return err
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}
	view := profileView(fresh)
	view.Set("updated_at", iso8601(fresh.UpdatedAt))

	return web.JSON(dataOf(view))
}

// usesOf is ArchiveDeviceProfile::uses: what still depends on the profile, as phrases
// for the refusal.
func usesOf(ctx context.Context, p *profileRow) ([]string, error) {
	counts, err := db.Select[struct {
		Devices     int64
		Adapters    int64
		Onboardings int64
	}](ctx, `with artifacts as (select id, uuid::text as uuid from public.device_profile_artifacts where device_profile_id = ?)
		select
			(select count(*) from public.devices d where d.organization_id = ? and d.lifecycle != 'archived'
				and (exists (select 1 from public.device_configurations c where c.device_id = d.id and c.device_profile_artifact_id in (select id from artifacts))
					or (d.draft ->> 'artifact_uuid') in (select uuid from artifacts))) as devices,
			(select count(*) from public.device_adapters where device_profile_artifact_id in (select id from artifacts)) as adapters,
			(select count(*) from public.device_bulk_onboardings where device_profile_artifact_id in (select id from artifacts)
				and status in ('queued', 'running')) as onboardings`, p.ID, p.OrganizationID)
	if err != nil {
		return nil, err
	}
	uses := []string{}
	phrase := func(count int64, noun string) string {
		if count == 1 {
			return "1 " + noun
		}

		return strconv.FormatInt(count, 10) + " " + noun + "s"
	}
	if counts[0].Devices > 0 {
		uses = append(uses, phrase(counts[0].Devices, "device"))
	}
	if counts[0].Adapters > 0 {
		uses = append(uses, phrase(counts[0].Adapters, "device adapter"))
	}
	if counts[0].Onboardings > 0 {
		uses = append(uses, phrase(counts[0].Onboardings, "bulk onboarding")+" in progress")
	}

	return uses, nil
}

// groupRow is a profile_parameter_groups row.
type groupRow struct {
	ID          int64
	UUID        string
	ProfileID   int64
	Code        string
	Label       string
	Description *string
	SortOrder   int64
}

const groupColumns = `id, uuid::text as uuid, device_profile_id as profile_id, code, label, description, sort_order`

func groupView(g *groupRow) *php.Object {
	view := php.NewObject()
	view.Set("uuid", g.UUID)
	view.Set("code", g.Code)
	view.Set("label", g.Label)
	view.Set("description", textOrNull(g.Description))
	view.Set("sort_order", php.Int(g.SortOrder))

	return view
}

// boundGroup is the group the path names, which must be the path's profile's.
func boundGroup(r *web.Request) (*groupRow, *web.Response) {
	ctx := r.Context()
	in := access.In(ctx)
	found, err := db.Select[groupRow](ctx, `select `+groupColumns+` from public.profile_parameter_groups where id = ?`, in.BoundAt("group").ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(found) == 0 || found[0].ProfileID != in.BoundAt("profile").ID {
		return nil, api.Message(http.StatusNotFound, "")
	}

	return &found[0], nil
}

// GroupStore answers POST .../device-profiles/{profile}/parameter-groups: a new group
// of the draft, 201.
func GroupStore(r *web.Request) *web.Response {
	ctx := r.Context()
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"code", "required|string|max:255|" + codeShape}, {"label", "required|string|max:255"}, {"description", "nullable|string"},
		{"sort_order", "nullable|integer"}, revisionRule,
	}); invalid.Any() {
		return invalid.Response()
	}
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	given := validated(fields, "code", "label", "description", "sort_order")
	expected := rules.Whole(fields.Values["draft_revision"])
	view := php.NewObject()
	_, err := mutate(ctx, &expected, "parameter_group.created", func(ctx context.Context, locked *profileRow) (string, error) {
		columns, marks, args := []string{"device_profile_id", "uuid"}, []string{"?", "gen_random_uuid()"}, []any{locked.ID}
		for _, key := range given.Keys {
			v := given.Values[key]
			columns, marks = append(columns, key), append(marks, "?")
			switch {
			case v == nil:
				args = append(args, nil)
			case key == "sort_order":
				args = append(args, rules.Whole(v))
			default:
				args = append(args, rules.String(v))
			}
		}
		at := now(ctx)
		columns, marks, args = append(columns, "created_at", "updated_at"), append(marks, "?", "?"), append(args, at, at)
		uuid, err := db.SelectOne[string](ctx, `insert into public.profile_parameter_groups (`+strings.Join(columns, ", ")+`) values (`+
			strings.Join(marks, ", ")+`) returning uuid::text`, args...)
		if err != nil {
			return "", err
		}
		// The resource of the model as made: what was not given reads null.
		view.Set("uuid", uuid)
		view.Set("code", given.Values["code"])
		view.Set("label", given.Values["label"])
		view.Set("description", given.Values["description"])
		if v, sent := given.Get("sort_order"); sent && v != nil {
			view.Set("sort_order", php.Int(rules.Whole(v)))
		} else {
			view.Set("sort_order", nil)
		}

		return rules.String(given.Values["code"]), nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}
	res := web.JSON(dataOf(view))
	res.Status = http.StatusCreated

	return res
}

// GroupUpdate answers PATCH .../parameter-groups/{group}: the group's code, label or
// description changed.
func GroupUpdate(r *web.Request) *web.Response {
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	group, refused := boundGroup(r)
	if refused != nil {
		return refused
	}
	fields := allInput(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"code", "sometimes|string|max:255|" + codeShape}, {"label", "sometimes|string|max:255"}, {"description", "nullable|string"}, revisionRule,
	}); invalid.Any() {
		return invalid.Response()
	}
	given := validated(fields, "code", "label", "description")
	expected := rules.Whole(fields.Values["draft_revision"])
	var changed *groupRow
	_, err := mutate(r.Context(), &expected, "parameter_group.updated", func(ctx context.Context, locked *profileRow) (string, error) {
		editable := *group
		for _, key := range given.Keys {
			switch key {
			case "code":
				editable.Code = rules.String(given.Values[key])
			case "label":
				editable.Label = rules.String(given.Values[key])
			case "description":
				editable.Description = textValue(given, key)
			}
		}
		// Eloquent saves only what changed, and touches the row only then.
		if editable.Code != group.Code || editable.Label != group.Label || !reflect.DeepEqual(editable.Description, group.Description) {
			if _, err := db.Exec(ctx, `update public.profile_parameter_groups set code = ?, label = ?, description = ?, updated_at = ? where id = ?`,
				editable.Code, editable.Label, editable.Description, now(ctx), group.ID); err != nil {
				return "", err
			}
		}
		changed = &editable

		return editable.Code, nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}

	return web.JSON(dataOf(groupView(changed)))
}

// GroupDestroy answers DELETE .../parameter-groups/{group}: the group deleted, its
// parameters left without one, 204.
func GroupDestroy(r *web.Request) *web.Response {
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	group, refused := boundGroup(r)
	if refused != nil {
		return refused
	}
	revision, invalid := requiredRevision(r)
	if invalid != nil {
		return invalid
	}
	_, err := mutate(r.Context(), &revision, "parameter_group.deleted", func(ctx context.Context, locked *profileRow) (string, error) {
		if _, err := db.Exec(ctx, `update public.profile_parameters set parameter_group_id = null, updated_at = ? where parameter_group_id = ?`, now(ctx), group.ID); err != nil {
			return "", err
		}
		if _, err := db.Exec(ctx, `delete from public.profile_parameter_groups where id = ?`, group.ID); err != nil {
			return "", err
		}

		return group.Code, nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}

	return &web.Response{Status: http.StatusNoContent}
}

// GroupOrder answers PUT .../device-profiles/{profile}/group-order: every group of the
// draft, in the order given, 204.
func GroupOrder(r *web.Request) *web.Response {
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	fields := allInput(r)
	if invalid := rules.Validate(fields, [][2]string{revisionRule, {"group_uuids", "present|array"}, {"group_uuids.*", "uuid|distinct"}}); invalid.Any() {
		return invalid.Response()
	}
	expected := rules.Whole(fields.Values["draft_revision"])
	asked := listOf(fields.Values["group_uuids"])
	_, err := mutate(r.Context(), &expected, "parameter_groups.reordered", func(ctx context.Context, locked *profileRow) (string, error) {
		groups, err := db.Select[groupRow](ctx, `select `+groupColumns+` from public.profile_parameter_groups where device_profile_id = ?`, locked.ID)
		if err != nil {
			return "", err
		}
		byUUID := map[string]*groupRow{}
		for i := range groups {
			byUUID[groups[i].UUID] = &groups[i]
		}
		every := len(asked) == len(groups)
		for _, uuid := range asked {
			if _, has := byUUID[rules.String(uuid)]; !has {
				every = false
			}
		}
		if !every {
			return "", input.Refuse(api.Refused("group_uuids", "Include every group exactly once."))
		}
		for index, uuid := range asked {
			group := byUUID[rules.String(uuid)]
			if group.SortOrder == int64(index) {
				continue
			}
			if _, err := db.Exec(ctx, `update public.profile_parameter_groups set sort_order = ?, updated_at = ? where id = ?`, index, now(ctx), group.ID); err != nil {
				return "", err
			}
			group.SortOrder = int64(index)
		}

		return "", nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}

	return &web.Response{Status: http.StatusNoContent}
}
