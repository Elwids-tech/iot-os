package profiles

import (
	"context"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// groupModelMissing is firstOrFail on the profile's groups finding none.
const groupModelMissing = "No query results for model [" + groupClass + "]."

// calculationRules are UpsertProfileCalculationRequest's rules.
var calculationRules = [][2]string{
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
	revisionRule,
}

// calculationRow is a profile_calculations row with its target's kind and key.
type calculationRow struct {
	ID            int64
	UUID          string
	TargetID      int64
	TargetUUID    string
	TargetKey     string
	TargetKind    string
	TargetProfile int64
	Engine        string
	Expression    string
	Trigger       string
	FailurePolicy string
}

// calculationInput is a profile_calculation_inputs row with its parameter.
type calculationInput struct {
	ID               int64
	Calculation      int64
	Alias            string
	ParameterUUID    string
	ParameterKind    string
	ParameterProfile int64
}

// profileCalculations are the profile's calculations and their inputs as the model
// relations read them: in the table's order.
func profileCalculations(ctx context.Context, profile int64) ([]calculationRow, map[int64][]calculationInput, error) {
	calculations, err := db.Select[calculationRow](ctx, `select c.id, c.uuid::text as uuid, c.target_profile_parameter_id as target_id,
		t.uuid::text as target_uuid, t.key as target_key, t.kind as target_kind, t.device_profile_id as target_profile,
		c.engine, c.expression::text as expression, c.trigger, c.failure_policy
		from public.profile_calculations c join public.profile_parameters t on t.id = c.target_profile_parameter_id
		where c.device_profile_id = ? order by c.ctid`, profile)
	if err != nil {
		return nil, nil, err
	}
	inputs, err := db.Select[calculationInput](ctx, `select i.id, i.profile_calculation_id as calculation, i.alias, p.uuid::text as parameter_uuid,
		p.kind as parameter_kind, p.device_profile_id as parameter_profile
		from public.profile_calculation_inputs i join public.profile_parameters p on p.id = i.profile_parameter_id
		join public.profile_calculations c on c.id = i.profile_calculation_id
		where c.device_profile_id = ? order by i.ctid`, profile)
	if err != nil {
		return nil, nil, err
	}
	byCalculation := map[int64][]calculationInput{}
	for _, input := range inputs {
		byCalculation[input.Calculation] = append(byCalculation[input.Calculation], input)
	}

	return calculations, byCalculation, nil
}

// graphDiagnostics is CalculationGraphValidator::validate: each expression over its
// own inputs, targets that are derived parameters of this profile, inputs from this
// profile, and no cycle through derived parameters.
func graphDiagnostics(ctx context.Context, profile int64) ([]diagnostic, error) {
	calculations, inputs, err := profileCalculations(ctx, profile)
	if err != nil {
		return nil, err
	}
	var found []diagnostic
	edges := map[string][]string{}
	var order []string
	for _, c := range calculations {
		pointer := "/calculations/" + c.UUID
		aliases := []string{}
		for _, input := range inputs[c.ID] {
			aliases = append(aliases, input.Alias)
		}
		expression, _ := php.Decode([]byte(c.Expression))
		found = append(found, expressionDiagnostics(expression, aliases, pointer+"/expression", "calculation")...)
		if c.TargetProfile != profile {
			found = append(found, diagnostic{"calculation.invalid_target", "A calculation target must belong to this profile.", pointer + "/target_parameter_uuid"})

			continue
		}
		if c.TargetKind != "derived" {
			found = append(found, diagnostic{"calculation.target_not_derived", "Only derived parameters can be calculation targets.", pointer + "/target_parameter_uuid"})
		}
		if _, has := edges[c.TargetUUID]; !has {
			edges[c.TargetUUID] = nil
			order = append(order, c.TargetUUID)
		}
		for _, input := range inputs[c.ID] {
			if input.ParameterProfile != profile {
				found = append(found, diagnostic{"calculation.cross_profile_input", "Calculation inputs must belong to the same profile.",
					pointer + "/inputs/" + rules.String(php.Int(input.ID))})

				continue
			}
			if input.ParameterKind == "derived" {
				edges[c.TargetUUID] = append(edges[c.TargetUUID], input.ParameterUUID)
			}
		}
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var cyclic func(node string) bool
	cyclic = func(node string) bool {
		if visiting[node] {
			return true
		}
		if visited[node] {
			return false
		}
		visiting[node] = true
		for _, dependency := range edges[node] {
			if cyclic(dependency) {
				return true
			}
		}
		delete(visiting, node)
		visited[node] = true

		return false
	}
	for _, target := range order {
		if cyclic(target) {
			found = append(found, diagnostic{"calculation.dependency_cycle", "Calculation dependencies contain a cycle.", "/calculations"})

			break
		}
	}

	return found, nil
}

// calculationOf is the view of a target's calculation, or nil when it has none.
func calculationOf(ctx context.Context, target int64) (php.Value, error) {
	found, err := db.Select[calculationRow](ctx, `select c.id, c.uuid::text as uuid, c.engine, c.expression::text as expression, c.trigger, c.failure_policy
		from public.profile_calculations c where c.target_profile_parameter_id = ?`, target)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	c := found[0]
	inputs, err := db.Select[struct {
		ParameterUUID string
		Alias         string
	}](ctx, `select p.uuid::text as parameter_uuid, i.alias from public.profile_calculation_inputs i
		join public.profile_parameters p on p.id = i.profile_parameter_id where i.profile_calculation_id = ? order by i.ctid`, c.ID)
	if err != nil {
		return nil, err
	}
	listed := php.List{}
	for _, input := range inputs {
		row := php.NewObject()
		row.Set("parameter_uuid", input.ParameterUUID)
		row.Set("alias", input.Alias)
		listed = append(listed, row)
	}
	view := php.NewObject()
	view.Set("uuid", c.UUID)
	view.Set("engine", c.Engine)
	expression, _ := php.Decode([]byte(c.Expression))
	view.Set("expression", expression)
	view.Set("trigger", c.Trigger)
	view.Set("failure_policy", c.FailurePolicy)
	view.Set("inputs", listed)

	return view, nil
}

// targetView is ProfileParameterResource of a calculation's target with its
// calculation loaded.
func targetView(ctx context.Context, target int64) (*php.Object, error) {
	view, err := parameterView(ctx, target)
	if err != nil {
		return nil, err
	}
	calculation, err := calculationOf(ctx, target)
	if err != nil {
		return nil, err
	}
	view.Set("calculation", calculation)

	return view, nil
}

// saveCalculation is CalculationAuthoring::save inside the authoring transaction: the
// new derived output made (or the given target kept), the calculation saved over its
// target, its inputs replaced, and the profile's calculation graph checked. It
// returns the target's id.
func saveCalculation(ctx context.Context, locked *profileRow, fields *php.Object, target *parameterRow) (int64, error) {
	var targetID int64
	if target == nil {
		output, isArray := php.ObjectOf(fields.Values["output"])
		if _, sent := fields.Get("output"); !sent || !isArray {
			return 0, input.Refuse(api.Refused("output", "Define the new calculated output."))
		}
		var group *int64
		if uuid := output.Values["parameter_group_uuid"]; truthy(uuid) {
			found, err := db.Select[int64](ctx, `select id from public.profile_parameter_groups where device_profile_id = ? and uuid::text = ?`, locked.ID, rules.String(uuid))
			if err != nil {
				return 0, err
			}
			if len(found) == 0 {
				return 0, input.Refuse(api.Message(http.StatusNotFound, groupModelMissing))
			}
			group = &found[0]
		}
		given := php.NewObject()
		for _, field := range []string{"key", "label", "data_type", "unit"} {
			if v, sent := output.Get(field); sent {
				given.Set(field, v)
			}
		}
		if err := guard(ctx, locked.ID, nil, given); err != nil {
			return 0, err
		}
		sortOrder, err := db.SelectOne[int64](ctx, `select coalesce(max(sort_order), -1) + 1 from public.profile_parameters where device_profile_id = ?`, locked.ID)
		if err != nil {
			return 0, err
		}
		stamp := now(ctx)
		targetID, err = db.SelectOne[int64](ctx, `insert into public.profile_parameters (device_profile_id, key, label, data_type, unit, kind, reports_state,
			accepts_command, parameter_group_id, sort_order, uuid, created_at, updated_at)
			values (?, ?, ?, ?, ?, 'derived', true, false, ?, ?, gen_random_uuid(), ?, ?) returning id`,
			locked.ID, column("key", given.Values["key"]), column("label", given.Values["label"]), column("data_type", given.Values["data_type"]),
			column("unit", given.Values["unit"]), group, sortOrder, stamp, stamp)
		if err != nil {
			return 0, err
		}
	} else {
		if target.ProfileID != locked.ID || target.Kind != "derived" {
			return 0, refusal("Choose a derived output from this profile.")
		}
		if _, sent := fields.Get("output"); sent {
			return 0, input.Refuse(api.Refused("output", "An existing output cannot also create another output."))
		}
		targetID = target.ID
	}
	trigger, policy := fields.Values["trigger"], fields.Values["failure_policy"]
	if trigger == nil {
		trigger = "on_input_change"
	}
	if policy == nil {
		policy = "mark_invalid"
	}
	expression := fields.Values["expression"]
	stamp := now(ctx)
	existing, err := db.Select[struct {
		ID            int64
		ProfileID     int64
		Engine        string
		Expression    string
		Trigger       string
		FailurePolicy string
	}](ctx, `select id, device_profile_id as profile_id, engine, expression::text as expression, trigger, failure_policy
		from public.profile_calculations where target_profile_parameter_id = ? limit 1`, targetID)
	if err != nil {
		return 0, err
	}
	var calculation int64
	if len(existing) == 0 {
		calculation, err = db.SelectOne[int64](ctx, `insert into public.profile_calculations (target_profile_parameter_id, device_profile_id, engine, expression,
			trigger, failure_policy, uuid, created_at, updated_at) values (?, ?, ?, ?::jsonb, ?, ?, gen_random_uuid(), ?, ?) returning id`,
			targetID, locked.ID, rules.String(fields.Values["engine"]), php.EncodeStored(expression, false), rules.String(trigger), rules.String(policy), stamp, stamp)
		if err != nil {
			return 0, err
		}
	} else {
		was := existing[0]
		calculation = was.ID
		stored, _ := php.Decode([]byte(was.Expression))
		// updateOrCreate saves only what changed; an array cast compares decoded values.
		if was.ProfileID != locked.ID || was.Engine != rules.String(fields.Values["engine"]) || !identical(stored, expression) ||
			was.Trigger != rules.String(trigger) || was.FailurePolicy != rules.String(policy) {
			if _, err := db.Exec(ctx, `update public.profile_calculations set device_profile_id = ?, engine = ?, expression = ?::jsonb, trigger = ?,
				failure_policy = ?, updated_at = ? where id = ?`, locked.ID, rules.String(fields.Values["engine"]), php.EncodeStored(expression, false),
				rules.String(trigger), rules.String(policy), stamp, calculation); err != nil {
				return 0, err
			}
		}
	}
	if _, err := db.Exec(ctx, `delete from public.profile_calculation_inputs where profile_calculation_id = ?`, calculation); err != nil {
		return 0, err
	}
	for _, row := range listOf(fields.Values["inputs"]) {
		source, err := db.Select[int64](ctx, `select id from public.profile_parameters where device_profile_id = ? and uuid::text = ? limit 1`,
			locked.ID, rules.String(at(row, "parameter_uuid")))
		if err != nil {
			return 0, err
		}
		if len(source) == 0 || source[0] == targetID {
			return 0, input.Refuse(api.Refused("inputs", "Choose other parameters from this profile as inputs."))
		}
		if _, err := db.Exec(ctx, `insert into public.profile_calculation_inputs (profile_calculation_id, profile_parameter_id, alias, created_at, updated_at)
			values (?, ?, ?, ?, ?)`, calculation, source[0], rules.String(at(row, "alias")), stamp, stamp); err != nil {
			return 0, err
		}
	}
	found, err := graphDiagnostics(ctx, locked.ID)
	if err != nil {
		return 0, err
	}
	if len(found) > 0 {
		invalid := &api.Invalid{}
		for _, d := range found {
			invalid.Add("expression", d.Message)
		}

		return 0, input.Refuse(invalid.Response())
	}

	return targetID, nil
}

// CalculationStore answers POST .../device-profiles/{profile}/calculations: a new
// derived output with its calculation.
func CalculationStore(r *web.Request) *web.Response {
	ctx := r.Context()
	fields := allInput(r)
	if invalid := rules.Validate(fields, calculationRules); invalid.Any() {
		return invalid.Response()
	}
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	expected := rules.Whole(fields.Values["draft_revision"])
	var target int64
	_, err := mutate(ctx, &expected, "calculation.created", func(ctx context.Context, locked *profileRow) (string, error) {
		var err error
		target, err = saveCalculation(ctx, locked, fields, nil)
		if err != nil {
			return "", err
		}
		// The new output names the change.
		key, err := db.SelectOne[string](ctx, `select key from public.profile_parameters where id = ?`, target)

		return key, err
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}
	view, err := targetView(ctx, target)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(dataOf(view))
}

// CalculationUpsert answers PUT .../parameters/{parameter}/calculation: a derived
// parameter's calculation saved.
func CalculationUpsert(r *web.Request) *web.Response {
	ctx := r.Context()
	fields := allInput(r)
	if invalid := rules.Validate(fields, calculationRules); invalid.Any() {
		return invalid.Response()
	}
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	parameter, refused := boundParameter(ctx)
	if refused != nil {
		return refused
	}
	if parameter.Kind != "derived" {
		return api.Message(http.StatusUnprocessableEntity, "Only derived parameters can be calculation targets.")
	}
	expected := rules.Whole(fields.Values["draft_revision"])
	_, err := mutate(ctx, &expected, "calculation.saved", func(ctx context.Context, locked *profileRow) (string, error) {
		current, err := db.Select[parameterRow](ctx, `select `+parameterColumns+` from public.profile_parameters where device_profile_id = ? and id = ?`, locked.ID, parameter.ID)
		if err != nil {
			return "", err
		}
		if len(current) == 0 {
			return "", input.Refuse(api.Message(http.StatusNotFound, "No query results for model ["+parameterClass+"]."))
		}
		if _, err := saveCalculation(ctx, locked, fields, &current[0]); err != nil {
			return "", err
		}

		return parameter.Key, nil
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}
	view, err := targetView(ctx, parameter.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(dataOf(view))
}

// CalculationDestroy answers DELETE .../parameters/{parameter}/calculation: the
// parameter's calculation removed, 204.
func CalculationDestroy(r *web.Request) *web.Response {
	ctx := r.Context()
	expected, refused := requiredRevision(r)
	if refused != nil {
		return refused
	}
	if refused := allowed(r, permissionUpdate); refused != nil {
		return refused
	}
	parameter, refused := boundParameter(ctx)
	if refused != nil {
		return refused
	}
	_, err := mutate(ctx, &expected, "calculation.deleted", func(ctx context.Context, locked *profileRow) (string, error) {
		_, err := db.Exec(ctx, `delete from public.profile_calculations where device_profile_id = ? and target_profile_parameter_id = ?`, locked.ID, parameter.ID)

		return parameter.Key, err
	})
	if answer := answerOf(err); answer != nil {
		return answer
	}

	return &web.Response{Status: http.StatusNoContent}
}
