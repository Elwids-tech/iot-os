package profiles

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/domain/audit"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// What an assistant proposes for one section of a profile, checked, tried and applied
// (ProfileProposalService). The assistant's own records stay in domain/assistant.

// proposalRules are each section's request rules as ProfileProposalService reads them:
// the draft revision dropped, a parameter's fields required as when one is made, and an
// identity without extensions.
var proposalRules = map[string][][2]string{
	"identity": {
		{"code", "required|string|max:255|" + codeShape}, {"name", "required|string|max:255"}, {"description", "nullable|string"},
		{"category", "nullable|string|max:255"}, {"status", "prohibited"}, {"organization_id", "prohibited"},
	},
	"parameters": {
		{"key", `required|string|max:255|regex:/^[a-zA-Z][a-zA-Z0-9._-]*$/`},
		{"label", "required|string|max:255"},
		{"description", "nullable|string"},
		{"kind", "required|in:state,measurement,counter,event,derived"},
		{"data_type", "required|in:boolean,integer,number,enum,string,timestamp,bytes"},
		{"format", "nullable|string|max:255"},
		{"unit", "nullable|string|max:255"},
		{"parameter_group_uuid", "nullable|uuid"},
		{"reports_state", "sometimes|boolean"},
		{"accepts_command", "sometimes|boolean"},
		{"validation_logic", "nullable|array"},
		{"display_config", "nullable|array"},
		{"reporting_config", "nullable|array"},
		{"counter_config", "nullable|array"},
		{"ingress_conversion", "nullable|array:source_unit,multiplier,offset"},
		{"sort_order", "nullable|integer"},
	},
	"groups": {
		{"code", "required|string|max:255|" + codeShape}, {"label", "required|string|max:255"}, {"description", "nullable|string"},
		{"sort_order", "nullable|integer"},
	},
	"calculations": {
		{"output", "sometimes|array:key,label,data_type,unit,parameter_group_uuid"},
		{"output.key", `required_with:output|string|max:255|regex:/^[a-zA-Z][a-zA-Z0-9._-]*$/`},
		{"output.label", "required_with:output|string|max:255"},
		{"output.data_type", "required_with:output|in:number,integer"},
		{"output.unit", "nullable|string|max:255"},
		{"output.parameter_group_uuid", "nullable|uuid"},
		{"engine", "required|in:json_logic"},
		{"expression", "required|array"},
		{"trigger", "nullable|in:on_input_change"},
		{"failure_policy", "nullable|in:mark_invalid"},
		{"inputs", "required|array|min:1"},
		{"inputs.*.parameter_uuid", "required|uuid|distinct"},
		{"inputs.*.alias", "required|string|max:255|distinct"},
	},
}

// topLevel are the fields a section's rules name, in their order.
func topLevel(section string) []string {
	var names []string
	seen := map[string]bool{}
	for _, rule := range proposalRules[section] {
		name, _, _ := strings.Cut(rule[0], ".")
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}

	return names
}

// ProposalChanges is ProfileProposalService::validateChanges: each change's envelope,
// then its values by the section's rules. A refusal is the answer to give.
func ProposalChanges(section string, changes php.Value) (php.List, *web.Response) {
	list, _ := php.ObjectOf(changes)
	checked := php.List{}
	if list == nil {
		return checked, nil
	}
	for _, index := range list.Keys {
		change, _ := php.ObjectOf(list.Values[index])
		if change == nil {
			return nil, api.Message(http.StatusInternalServerError, "Server Error")
		}
		if invalid := rules.Validate(change, [][2]string{{"operation", "required|in:upsert,remove"}, {"uuid", "nullable|uuid"}, {"values", "present|array"}}); invalid.Any() {
			return nil, invalid.Response()
		}
		envelope := validated(change, "operation", "uuid", "values")
		values, _ := php.ObjectOf(envelope.Values["values"])
		if envelope.Values["operation"] == "remove" {
			if section == "identity" || emptyValue(envelope.Values["uuid"]) || len(values.Keys) > 0 {
				return nil, api.Message(http.StatusUnprocessableEntity, "Removal must name an existing item and have no replacement values.")
			}
			checked = append(checked, envelope)

			continue
		}
		allowed := map[string]bool{}
		for _, name := range topLevel(section) {
			allowed[name] = true
		}
		var unsupported []string
		for _, key := range values.Keys {
			if !allowed[key] {
				unsupported = append(unsupported, key)
			}
		}
		if len(unsupported) > 0 {
			hint := "Use only editable fields from the schema tool."
			if section == "calculations" {
				hint = "For a new output, nest key, label, data_type, unit, and parameter_group_uuid inside values.output. Put engine, expression, inputs, trigger, and failure_policy directly in values. Do not use values.calculation."
			}

			return nil, api.Refused("values", "Unsupported fields: "+strings.Join(unsupported, ", ")+". "+hint)
		}
		if section == "parameters" {
			unwrapped, refused := unwrapSettings(values)
			if refused != nil {
				return nil, refused
			}
			values = unwrapped
		}
		if invalid := rules.Validate(values, proposalRules[section]); invalid.Any() {
			return nil, invalid.Response()
		}
		values = validated(values, topLevel(section)...)
		if section == "parameters" {
			if configuration := configurationErrors(values); configuration.Any() {
				return nil, configuration.Response()
			}
			if v, sent := values.Get("reports_state"); !sent || v == nil {
				values.Set("reports_state", true)
			}
			if v, sent := values.Get("accepts_command"); !sent || v == nil {
				values.Set("accepts_command", false)
			}
			if truthy(values.Values["accepts_command"]) && values.Values["kind"] != "state" {
				return nil, api.Message(http.StatusUnprocessableEntity, "Only state parameters can be proposed as commandable.")
			}
		}
		if section == "calculations" {
			_, hasOutput := values.Get("output")
			if emptyValue(envelope.Values["uuid"]) && emptyValue(values.Values["output"]) {
				return nil, api.Message(http.StatusUnprocessableEntity, "Choose an existing derived output or define a new output.")
			}
			if !emptyValue(envelope.Values["uuid"]) && hasOutput && values.Values["output"] != nil {
				return nil, api.Message(http.StatusUnprocessableEntity, "Choose an existing output or create a new one, not both.")
			}
		}
		envelope.Set("values", values)
		checked = append(checked, envelope)
	}

	return checked, nil
}

// emptyValue is PHP's empty().
func emptyValue(v php.Value) bool {
	switch v := v.(type) {
	case nil:
		return true
	case bool:
		return !v
	case string:
		return v == "" || v == "0"
	case *php.Object:
		return len(v.Keys) == 0
	case php.List:
		return len(v) == 0
	}
	if number, isNumber := rules.Numeric(v); isNumber {
		return number == 0
	}

	return false
}

// unwrapSettings is ProfileProposalService::unwrapSettings: a setting given as a list
// of one object is that object.
func unwrapSettings(values *php.Object) (*php.Object, *web.Response) {
	for _, field := range []string{"validation_logic", "display_config", "reporting_config", "counter_config", "ingress_conversion"} {
		list, isArray := php.ObjectOf(values.Values[field])
		if !isArray || len(list.Keys) == 0 || !isList(list) {
			continue
		}
		first, _ := php.ObjectOf(list.Values[list.Keys[0]])
		if len(list.Keys) != 1 || first == nil || (len(first.Keys) > 0 && isList(first)) {
			return nil, api.Refused(field, "Give "+field+" as one object, not a list. Combine several validation conditions with \"and\" in one rule.")
		}
		values.Set(field, first)
	}

	return values, nil
}

// isList is PHP's array_is_list.
func isList(o *php.Object) bool {
	for i, key := range o.Keys {
		if key != strconv.Itoa(i) {
			return false
		}
	}

	return true
}

// ProposalSnapshot is ProfileProposalService::snapshot: the profile with its groups and
// parameters, as DeviceProfileResource shows it, or an empty list with no profile.
func ProposalSnapshot(ctx context.Context, profile *int64) (php.Value, error) {
	if profile == nil {
		return php.List{}, nil
	}
	row, err := profileByID(ctx, *profile, false)
	if err != nil || row == nil {
		return php.List{}, err
	}
	view, err := authoringState(ctx, row)
	if err != nil {
		return nil, err
	}
	view.Delete("active_artifact")
	view.Delete("transport_bindings")

	return view, nil
}

// errTried undoes a proposal's trial writes.
var errTried = errors.New("tried")

// ProposalTarget is whose profile a proposal changes: the conversation's organization,
// person and profile, if it has one yet.
type ProposalTarget struct {
	Organization int64
	Actor        int64
	Profile      *int64
}

// ProposalDiagnostics writes the changes in a savepoint, reads the validator's findings
// on the result and undoes the writes. A refusal is the answer to give.
func ProposalDiagnostics(ctx context.Context, target ProposalTarget, section string, changes php.List) ([]*php.Object, error) {
	var found []diagnostic
	err := db.Transaction(ctx, func(ctx context.Context) error {
		profile, err := writeProposal(ctx, target, section, changes)
		if err != nil {
			return err
		}
		found, err = profileDiagnostics(ctx, profile)
		if err != nil {
			return err
		}

		return errTried
	})
	if err != nil && !errors.Is(err, errTried) {
		return nil, err
	}
	views := make([]*php.Object, 0, len(found))
	for _, d := range found {
		views = append(views, d.view())
	}

	return views, nil
}

// ProposalSaved is what applying a proposal saved.
type ProposalSaved struct {
	ID            int64
	UUID          string
	DraftRevision int64
	Name          string
	Made          bool
}

// ApplyProposal is the writing part of ProfileProposalService::apply: under the
// profile's draft lock at the revision the proposal was made against, or a new profile
// from an identity.
func ApplyProposal(ctx context.Context, target ProposalTarget, expected *int64, section string, changes php.List) (*ProposalSaved, error) {
	if target.Profile == nil {
		if expected != nil {
			return nil, conflict()
		}
		id, err := writeProposal(ctx, target, section, changes)
		if err != nil {
			return nil, err
		}
		made, err := profileByID(ctx, id, false)
		if err != nil {
			return nil, err
		}

		return &ProposalSaved{ID: made.ID, UUID: made.UUID, DraftRevision: made.DraftRevision, Name: made.Name, Made: true}, nil
	}
	saved, err := mutateProfile(ctx, *target.Profile, expected, "updated", true, func(ctx context.Context, locked *profileRow) (string, error) {
		if section == "identity" {
			values, _ := php.ObjectOf(changes[0].(*php.Object).Values["values"])
			applyIdentity(locked, values)
		}
		_, err := writeProposal(ctx, target, section, changes)

		return "", err
	})
	if err != nil {
		return nil, err
	}

	return &ProposalSaved{ID: saved.ID, UUID: saved.UUID, DraftRevision: saved.DraftRevision, Name: saved.Name}, nil
}

// applyIdentity sets an identity's values on the profile row.
func applyIdentity(p *profileRow, values *php.Object) {
	if v, sent := values.Get("code"); sent {
		p.Code = rules.String(v)
	}
	if v, sent := values.Get("name"); sent {
		p.Name = rules.String(v)
	}
	if v, sent := values.Get("description"); sent {
		p.Description = textPointer(v)
	}
	if v, sent := values.Get("category"); sent {
		p.Category = textPointer(v)
	}
}

// notFound is firstOrFail's 404 for a model.
func notFound(class string) error {
	return input.Refuse(api.Message(http.StatusNotFound, "No query results for model ["+class+"]."))
}


// writeProposal is ProfileProposalService::writeChanges: the changes written to the
// conversation's profile, or the profile made from an identity. It answers the
// profile's id.
func writeProposal(ctx context.Context, target ProposalTarget, section string, changes php.List) (int64, error) {
	var profile *profileRow
	if target.Profile != nil {
		found, err := profileByID(ctx, *target.Profile, false)
		if err != nil {
			return 0, err
		}
		profile = found
	}
	if section == "identity" {
		values, _ := php.ObjectOf(changes[0].(*php.Object).Values["values"])
		if profile == nil {
			return createProfile(ctx, target, values)
		}
		sets, args := []string{}, []any{}
		for _, key := range []string{"code", "name", "description", "category"} {
			if v, sent := values.Get(key); sent {
				sets = append(sets, key+" = ?")
				if key == "code" || key == "name" {
					args = append(args, rules.String(v))
				} else {
					args = append(args, textPointer(v))
				}
			}
		}
		if len(sets) > 0 {
			changed := make([]string, len(sets))
			for i, set := range sets {
				changed[i] = strings.TrimSuffix(set, " = ?") + " is distinct from ?"
			}
			args = append(args, args...)
			args = append(args, now(ctx), profile.ID)
			if _, err := db.Exec(ctx, `update public.device_profiles set `+strings.Join(sets, ", ")+`,
				updated_at = case when `+strings.Join(changed, " or ")+` then ? else updated_at end where id = ?`, args...); err != nil {
				return 0, err
			}
		}

		return profile.ID, nil
	}
	if profile == nil {
		return 0, input.Refuse(api.Message(http.StatusUnprocessableEntity, ""))
	}
	for _, item := range changes {
		change := item.(*php.Object)
		uuid, _ := change.Values["uuid"].(string)
		values, _ := php.ObjectOf(change.Values["values"])
		remove := change.Values["operation"] == "remove"
		var err error
		switch section {
		case "parameters":
			err = writeParameterChange(ctx, profile, uuid, values, remove)
		case "groups":
			err = writeGroupChange(ctx, profile, uuid, values, remove)
		default:
			err = writeCalculationChange(ctx, profile, uuid, values, remove)
		}
		if err != nil {
			return 0, err
		}
	}

	return profile.ID, nil
}

// createProfile is CreateDeviceProfile::handle.
func createProfile(ctx context.Context, target ProposalTarget, values *php.Object) (int64, error) {
	var id int64
	err := db.Transaction(ctx, func(ctx context.Context) error {
		at := now(ctx)
		var err error
		id, err = db.SelectOne[int64](ctx, `insert into public.device_profiles (code, name, description, category, organization_id, status,
				created_by, updated_by, uuid, revision, draft_revision, created_at, updated_at)
			values (?, ?, ?, ?, ?, 'draft', ?, ?, gen_random_uuid(), 0, 1, ?, ?) returning id`,
			rules.String(values.Values["code"]), rules.String(values.Values["name"]), textValue(values, "description"), textValue(values, "category"),
			target.Organization, target.Actor, target.Actor, at, at)
		if err != nil {
			return err
		}
		made, err := profileByID(ctx, id, false)
		if err != nil {
			return err
		}
		organization, actor := target.Organization, target.Actor

		return audit.Record(ctx, audit.Entry{Action: "device_profile.created", Organization: &organization, Actor: &actor, Subject: subject(made),
			Details: map[string]any{"code": made.Code}})
	})
	if err != nil && uniqueViolation(err) {
		return 0, input.Refuse(api.Refused("code", "This profile code is already in use in this organization."))
	}

	return id, err
}

// parameterByUUID is the profile's parameter with this UUID, or firstOrFail's 404.
func parameterByUUID(ctx context.Context, profile int64, uuid string) (*parameterRow, error) {
	found, err := db.Select[parameterRow](ctx, `select `+parameterColumns+` from public.profile_parameters where device_profile_id = ? and uuid::text = lower(?)`, profile, uuid)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, notFound(parameterClass)
	}

	return &found[0], nil
}

func writeParameterChange(ctx context.Context, profile *profileRow, uuid string, values *php.Object, remove bool) error {
	var parameter *parameterRow
	if uuid != "" {
		found, err := parameterByUUID(ctx, profile.ID, uuid)
		if err != nil {
			return err
		}
		parameter = found
	}
	if remove {
		used, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.profile_calculation_inputs where profile_parameter_id = ?)
			or exists (select 1 from public.binding_parameter_mappings where profile_parameter_id = ?)`, parameter.ID, parameter.ID)
		if err != nil {
			return err
		}
		if used {
			return input.Refuse(api.Message(http.StatusUnprocessableEntity, "This parameter is still referenced by calculations, alarm templates, or mappings."))
		}
		_, err = db.Exec(ctx, `delete from public.profile_parameters where id = ?`, parameter.ID)

		return err
	}
	given := php.NewObject()
	for _, key := range values.Keys {
		given.Set(key, values.Values[key])
	}
	groupUUID, groupSent := given.Get("parameter_group_uuid")
	given.Delete("parameter_group_uuid")
	var group *int64
	if parameter != nil {
		group = parameter.GroupID
	}
	if groupSent {
		group = nil
		if groupUUID != nil {
			found, err := db.Select[int64](ctx, `select id from public.profile_parameter_groups where device_profile_id = ? and uuid::text = lower(?)`, profile.ID, rules.String(groupUUID))
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return notFound(groupClass)
			}
			group = &found[0]
		}
	}
	if err := guard(ctx, profile.ID, parameter, given); err != nil {
		return err
	}
	if parameter == nil {
		conversion, err := ingress(given)
		if err != nil {
			return err
		}
		given.Set("ingress_conversion", conversion)
		columns, marks, args := []string{"device_profile_id", "parameter_group_id"}, []string{"?", "?"}, []any{profile.ID, group}
		for _, key := range given.Keys {
			columns, marks, args = append(columns, key), append(marks, "?"), append(args, column(key, given.Values[key]))
			if jsonFields[key] {
				marks[len(marks)-1] = "?::jsonb"
			}
		}
		at := now(ctx)
		columns, marks, args = append(columns, "uuid", "created_at", "updated_at"), append(marks, "gen_random_uuid()", "?", "?"), append(args, at, at)
		_, err = db.Exec(ctx, `insert into public.profile_parameters (`+strings.Join(columns, ", ")+`) values (`+strings.Join(marks, ", ")+`)`, args...)

		return err
	}
	filled := parameter.attributes()
	for _, key := range given.Keys {
		filled.Set(key, roundTrip(given.Values[key]))
		if !jsonFields[key] {
			filled.Set(key, given.Values[key])
		}
	}
	conversion, err := ingress(filled)
	if err != nil {
		return err
	}
	given.Set("ingress_conversion", conversion)
	if !dirty(parameter, given, group) {
		return nil
	}
	sets, args := []string{"parameter_group_id = ?"}, []any{group}
	for _, key := range given.Keys {
		mark := "?"
		if jsonFields[key] {
			mark = "?::jsonb"
		}
		sets, args = append(sets, key+" = "+mark), append(args, column(key, given.Values[key]))
	}
	sets, args = append(sets, "updated_at = ?"), append(args, now(ctx), parameter.ID)
	_, err = db.Exec(ctx, `update public.profile_parameters set `+strings.Join(sets, ", ")+` where id = ?`, args...)

	return err
}

func writeGroupChange(ctx context.Context, profile *profileRow, uuid string, values *php.Object, remove bool) error {
	var group *groupRow
	if uuid != "" {
		found, err := db.Select[groupRow](ctx, `select id, uuid::text as uuid, device_profile_id as profile_id, code, label, description, sort_order
			from public.profile_parameter_groups where device_profile_id = ? and uuid::text = lower(?)`, profile.ID, uuid)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return notFound(groupClass)
		}
		group = &found[0]
	}
	at := now(ctx)
	if remove {
		if _, err := db.Exec(ctx, `update public.profile_parameters set parameter_group_id = null, updated_at = ? where parameter_group_id = ?`, at, group.ID); err != nil {
			return err
		}
		_, err := db.Exec(ctx, `delete from public.profile_parameter_groups where id = ?`, group.ID)

		return err
	}
	columns, args := []string{}, []any{}
	for _, key := range values.Keys {
		v := values.Values[key]
		columns = append(columns, key)
		switch {
		case v == nil:
			args = append(args, nil)
		case key == "sort_order":
			args = append(args, rules.Whole(v))
		default:
			args = append(args, rules.String(v))
		}
	}
	if group == nil {
		marks := make([]string, len(columns))
		for i := range marks {
			marks[i] = "?"
		}
		_, err := db.Exec(ctx, `insert into public.profile_parameter_groups (device_profile_id, uuid, `+strings.Join(columns, ", ")+`, created_at, updated_at)
			values (?, gen_random_uuid(), `+strings.Join(marks, ", ")+`, ?, ?)`, append(append([]any{profile.ID}, args...), at, at)...)

		return err
	}
	if len(columns) == 0 {
		return nil
	}
	sets, changed := make([]string, len(columns)), make([]string, len(columns))
	for i, name := range columns {
		sets[i], changed[i] = name+" = ?", name+" is distinct from ?"
	}
	all := append(append(append([]any{}, args...), args...), at, group.ID)
	_, err := db.Exec(ctx, `update public.profile_parameter_groups set `+strings.Join(sets, ", ")+`,
		updated_at = case when `+strings.Join(changed, " or ")+` then ? else updated_at end where id = ?`, all...)

	return err
}

func writeCalculationChange(ctx context.Context, profile *profileRow, uuid string, values *php.Object, remove bool) error {
	var parameter *parameterRow
	if uuid != "" {
		found, err := parameterByUUID(ctx, profile.ID, uuid)
		if err != nil {
			return err
		}
		parameter = found
	}
	if remove {
		if parameter == nil || parameter.Kind != "derived" {
			return input.Refuse(api.Message(http.StatusUnprocessableEntity, "Choose a derived output."))
		}
		_, err := db.Exec(ctx, `delete from public.profile_calculations where target_profile_parameter_id = ?`, parameter.ID)

		return err
	}
	_, err := saveCalculation(ctx, profile, values, parameter)

	return err
}

// sortedKeys are an object's keys in order, for a stable message.
func sortedKeys(o *php.Object) []string {
	keys := append([]string{}, o.Keys...)
	sort.Strings(keys)

	return keys
}

var _ = access.In
var _ = sortedKeys
