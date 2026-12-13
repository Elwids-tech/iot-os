package profiles

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// permissionValidate is DeviceProfilePermission::VALIDATE.
const permissionValidate = "DeviceProfile.validate"

// draftParameter is a parameter as the validator and the compiler read it.
type draftParameter struct {
	parameterRow
	GroupProfile   *int64
	HasCalculation bool
}

// draftParameters are the profile's parameters in the table's order, as the model
// relation reads them.
func draftParameters(ctx context.Context, profile int64) ([]draftParameter, error) {
	return db.Select[draftParameter](ctx, `select `+prefixed(parameterColumns, "p.")+`, g.device_profile_id as group_profile,
		exists (select 1 from public.profile_calculations c where c.target_profile_parameter_id = p.id) as has_calculation
		from public.profile_parameters p left join public.profile_parameter_groups g on g.id = p.parameter_group_id
		where p.device_profile_id = ? order by p.ctid`, profile)
}

// prefixed qualifies a column list with a table alias.
func prefixed(columns, alias string) string {
	parts := strings.Split(columns, ",")
	for i, part := range parts {
		parts[i] = " " + alias + strings.TrimSpace(part)
	}

	return strings.TrimPrefix(strings.Join(parts, ","), " ")
}

// profileDiagnostics is DeviceProfileValidator::validate: what keeps the draft from
// being published.
func profileDiagnostics(ctx context.Context, profile int64) ([]diagnostic, error) {
	parameters, err := draftParameters(ctx, profile)
	if err != nil {
		return nil, err
	}
	var found []diagnostic
	if len(parameters) == 0 {
		found = append(found, diagnostic{"profile.no_parameters", "Add at least one parameter before publishing.", "/parameters"})
	}
	for i := range parameters {
		p := &parameters[i]
		pointer := "/parameters/" + p.UUID
		if _, problem := ingressCheck(p.attributes()); problem != "" {
			found = append(found, diagnostic{"parameter.invalid_conversion", problem, pointer + "/ingress_conversion"})
		}
		attributes := p.attributes()
		settings := php.NewObject()
		for _, field := range []string{"kind", "data_type", "validation_logic", "display_config", "reporting_config", "counter_config"} {
			settings.Set(field, attributes.Values[field])
		}
		configuration := configurationErrors(settings)
		for _, field := range configuration.Fields() {
			for _, message := range configuration.Messages(field) {
				found = append(found, diagnostic{"parameter.invalid_configuration", p.Label + ": " + message, pointer + "/" + strings.ReplaceAll(field, ".", "/")})
			}
		}
		if p.Kind == "derived" && !p.HasCalculation {
			found = append(found, diagnostic{"calculation.missing_expression", "Configure a calculation for " + p.Label + ".", pointer + "/calculation"})
		}
		if p.GroupProfile != nil && *p.GroupProfile != profile {
			found = append(found, diagnostic{"parameter.cross_profile_group", "A parameter group must belong to the same profile.", pointer + "/parameter_group_uuid"})
		}
		if p.Kind == "derived" && p.AcceptsCommand {
			found = append(found, diagnostic{"parameter.derived_commandable", "Derived parameters cannot accept commands.", pointer + "/accepts_command"})
		}
		found = append(found, logicDiagnostics(decoded(p.ValidationLogic), pointer+"/validation_logic")...)
	}
	graph, err := graphDiagnostics(ctx, profile)
	if err != nil {
		return nil, err
	}

	return append(found, graph...), nil
}

// notValid is ProfileValidationException as bootstrap/app.php renders it.
func notValid(found []diagnostic) error {
	answer := php.NewObject()
	answer.Set("message", "The device profile is not valid.")
	answer.Set("diagnostics", diagnosticViews(found))
	res := web.JSON(value{answer})
	res.Status = http.StatusUnprocessableEntity

	return input.Refuse(res)
}

func diagnosticViews(found []diagnostic) php.List {
	listed := php.List{}
	for _, d := range found {
		listed = append(listed, d.view())
	}

	return listed
}

// normalized is CanonicalJson::normalize: every array's string keys sorted as
// strings, lists kept in their order.
func normalized(v php.Value) php.Value {
	switch v := v.(type) {
	case php.List:
		out := make(php.List, len(v))
		for i, item := range v {
			out[i] = normalized(item)
		}

		return out
	case *php.Object:
		keys := append([]string(nil), v.Keys...)
		sort.SliceStable(keys, func(i, j int) bool { return keys[i] < keys[j] })
		out := php.NewObject()
		for _, key := range keys {
			out.Set(key, normalized(v.Values[key]))
		}

		return php.Array(out)
	}

	return v
}

// numericText is PHP's is_numeric of a string.
func numericText(text string) (float64, bool) {
	trimmed := strings.TrimRight(strings.TrimLeft(text, " \t\n\r\v\f"), " \t\n\r\v\f")
	if trimmed == "" || strings.ContainsAny(trimmed, "xXbBoO_") {
		return 0, false
	}
	f, err := strconv.ParseFloat(trimmed, 64)

	return f, err == nil && !strings.EqualFold(trimmed, "inf") && !strings.EqualFold(trimmed, "infinity") && !strings.EqualFold(trimmed, "nan")
}

// sortsBefore is sortBy's SORT_REGULAR order of two strings: numerically when both
// are numeric, else byte by byte.
func sortsBefore(a, b string) bool {
	if x, isNumber := numericText(a); isNumber {
		if y, isNumber := numericText(b); isNumber {
			return x < y
		}
	}

	return a < b
}

// compiled is a CompiledProfileDefinition.
type compiled struct {
	definition *php.Object
	hash       string
}

// compileDefinition is ProfileDefinitionCompiler::compile: the protocol-neutral
// definition a published revision holds, and the sha256 of its canonical JSON.
func compileDefinition(ctx context.Context, p *profileRow, revision int64) (*compiled, error) {
	parameters, err := draftParameters(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(parameters, func(i, j int) bool {
		return fmt.Sprintf("%010d:%s", parameters[i].SortOrder, parameters[i].Key) < fmt.Sprintf("%010d:%s", parameters[j].SortOrder, parameters[j].Key)
	})
	parameterList := php.List{}
	for i := range parameters {
		parameter := &parameters[i]
		row := php.NewObject()
		row.Set("accepts_command", parameter.AcceptsCommand)
		row.Set("counter", decoded(parameter.CounterConfig))
		row.Set("ingress_conversion", decoded(parameter.IngressConversion))
		row.Set("data_type", parameter.DataType)
		row.Set("display", decoded(parameter.DisplayConfig))
		row.Set("format", textOrNull(parameter.Format))
		row.Set("key", parameter.Key)
		row.Set("kind", parameter.Kind)
		row.Set("label", parameter.Label)
		row.Set("reporting", decoded(parameter.ReportingConfig))
		row.Set("reports_state", parameter.ReportsState)
		row.Set("unit", textOrNull(parameter.Unit))
		row.Set("uuid", parameter.UUID)
		row.Set("validation", decoded(parameter.ValidationLogic))
		parameterList = append(parameterList, row)
	}
	calculations, inputs, err := profileCalculations(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(calculations, func(i, j int) bool { return calculations[i].TargetKey < calculations[j].TargetKey })
	calculationList := php.List{}
	for _, c := range calculations {
		own := append([]calculationInput(nil), inputs[c.ID]...)
		sort.SliceStable(own, func(i, j int) bool { return sortsBefore(own[i].Alias, own[j].Alias) })
		listed := php.List{}
		for _, input := range own {
			row := php.NewObject()
			row.Set("alias", input.Alias)
			row.Set("parameter_uuid", input.ParameterUUID)
			listed = append(listed, row)
		}
		row := php.NewObject()
		row.Set("engine", c.Engine)
		expression, _ := php.Decode([]byte(c.Expression))
		row.Set("expression", expression)
		row.Set("failure_policy", c.FailurePolicy)
		row.Set("inputs", listed)
		row.Set("target_parameter_uuid", c.TargetUUID)
		row.Set("trigger", c.Trigger)
		calculationList = append(calculationList, row)
	}
	identity := php.NewObject()
	identity.Set("category", textOrNull(p.Category))
	identity.Set("code", p.Code)
	identity.Set("name", p.Name)
	identity.Set("revision", php.Int(revision))
	identity.Set("uuid", p.UUID)
	definition := php.NewObject()
	// Alarm templates are retired (ADR-058); the key stays so definitions keep one shape.
	definition.Set("alarm_templates", normalized(php.List{}))
	definition.Set("calculations", normalized(calculationList))
	definition.Set("profile", normalized(identity))
	definition.Set("parameters", normalized(parameterList))
	definition.Set("schema_version", "device-profile.v2")
	sum := sha256.Sum256([]byte(php.EncodeCanonical(definition)))

	return &compiled{definition: definition, hash: hex.EncodeToString(sum[:])}, nil
}

// compileChecked is CompileDeviceProfile::handle: the draft validated, then compiled.
func compileChecked(ctx context.Context, p *profileRow, revision int64) (*compiled, error) {
	found, err := profileDiagnostics(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if len(found) > 0 {
		return nil, notValid(found)
	}

	return compileDefinition(ctx, p, revision)
}

// optionalRevision is `$request->validate(['draft_revision' => ['sometimes', ...]])`:
// the revision a read names, or nil.
func optionalRevision(r *web.Request) (*int64, *web.Response) {
	fields := allInput(r)
	if invalid := rules.Validate(fields, [][2]string{{"draft_revision", "sometimes|integer|min:1"}}); invalid.Any() {
		return nil, invalid.Response()
	}
	revision, sent := fields.Get("draft_revision")
	if !sent {
		return nil, nil
	}
	whole := rules.Whole(revision)

	return &whole, nil
}

// Validate answers POST .../device-profiles/{profile}/validate: whether the draft can
// be published, and what keeps it from it.
func Validate(r *web.Request) *web.Response {
	if refused := allowed(r, permissionValidate); refused != nil {
		return refused
	}
	expected, refused := optionalRevision(r)
	if refused != nil {
		return refused
	}
	var answer *php.Object
	err := snapshot(r.Context(), expected, func(ctx context.Context, locked *profileRow) error {
		found, err := profileDiagnostics(ctx, locked.ID)
		if err != nil {
			return err
		}
		answer = php.NewObject()
		answer.Set("draft_revision", php.Int(locked.DraftRevision))
		answer.Set("valid", len(found) == 0)
		answer.Set("diagnostics", diagnosticViews(found))

		return nil
	})
	if refused := answerOf(err); refused != nil {
		return refused
	}

	return web.JSON(dataOf(answer))
}

// Compile answers POST .../device-profiles/{profile}/compile: the definition the next
// revision would hold, without publishing it.
func Compile(r *web.Request) *web.Response {
	if refused := allowed(r, permissionValidate); refused != nil {
		return refused
	}
	expected, refused := optionalRevision(r)
	if refused != nil {
		return refused
	}
	var answer *php.Object
	err := snapshot(r.Context(), expected, func(ctx context.Context, locked *profileRow) error {
		next := locked.Revision + 1
		result, err := compileChecked(ctx, locked, next)
		if err != nil {
			return err
		}
		answer = php.NewObject()
		answer.Set("draft_revision", php.Int(locked.DraftRevision))
		answer.Set("definition", result.definition)
		answer.Set("definition_hash", result.hash)
		answer.Set("revision", php.Int(next))

		return nil
	})
	if refused := answerOf(err); refused != nil {
		return refused
	}

	return web.JSON(dataOf(answer))
}

// Publish answers POST .../device-profiles/{profile}/publish: the draft compiled into
// the profile's next revision, the active one retired, 201.
func Publish(r *web.Request) *web.Response {
	if refused := allowed(r, permissionPublish); refused != nil {
		return refused
	}
	expected, refused := requiredRevision(r)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	actor := access.In(ctx).User.ID
	var view *php.Object
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := boundProfile(ctx, true)
		if err != nil {
			return err
		}
		if locked.DraftRevision != expected {
			return conflict()
		}
		if locked.Status == "archived" {
			return refusal("Archived profiles cannot be published.")
		}
		if locked.Status == "published" {
			return refusal("There are no unpublished changes.")
		}
		view, err = publishLocked(ctx, locked, actor)

		return err
	})
	if refused := answerOf(err); refused != nil {
		return refused
	}
	res := web.JSON(dataOf(view))
	res.Status = http.StatusCreated

	return res
}

// publishLocked is the heart of PublishDeviceProfile::handle, under the profile's lock
// once its revision and status are checked: the draft compiled into the next revision,
// the active artifact retired, the profile published. It answers the artifact as
// DeviceProfileArtifactResource shows it.
func publishLocked(ctx context.Context, locked *profileRow, actor int64) (*php.Object, error) {
	next := locked.Revision + 1
	result, err := compileChecked(ctx, locked, next)
	if err != nil {
		return nil, err
	}
	stamp := now(ctx)
	if _, err := db.Exec(ctx, `update public.device_profile_artifacts set status = 'retired', updated_at = ? where device_profile_id = ? and status = 'active'`,
		stamp, locked.ID); err != nil {
		return nil, err
	}
	uuid, err := db.SelectOne[string](ctx, `insert into public.device_profile_artifacts (device_profile_id, revision, definition_hash, definition, status,
		compiled_at, compiled_by, uuid, created_at, updated_at) values (?, ?, ?, ?::jsonb, 'active', ?, ?, gen_random_uuid(), ?, ?) returning uuid::text`,
		locked.ID, next, result.hash, php.EncodeStored(result.definition, false), stamp, actor, stamp, stamp)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `update public.device_profiles set status = 'published', revision = ?, definition_hash = ?, published_at = ?,
		updated_by = ?, updated_at = ? where id = ?`, next, result.hash, stamp, actor, stamp, locked.ID); err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, audit.Entry{Action: "device_profile.published", Organization: locked.OrganizationID, Actor: &actor,
		Subject: subject(locked), Details: map[string]any{"revision": next}}); err != nil {
		return nil, err
	}
	view := php.NewObject()
	view.Set("uuid", uuid)
	view.Set("profile_uuid", locked.UUID)
	view.Set("revision", php.Int(next))
	view.Set("definition_hash", result.hash)
	view.Set("definition", result.definition)
	view.Set("status", "active")
	view.Set("compiled_at", iso8601(&stamp))

	return view, nil
}
