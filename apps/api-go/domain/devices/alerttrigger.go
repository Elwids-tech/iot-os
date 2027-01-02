package devices

import (
	"context"
	"slices"

	"go.laravel.com/db"

	"app/support/php"
	"app/support/rules"
)

// alertTrigger is AlertTrigger::for: what an automation alert watches, read from the
// frozen definition of the execution that raised it. The readings that feed its alert
// step and, when one comparison of one reading decides it, the limit. Null when there
// is no alert step or no reading.
func alertTrigger(ctx context.Context, organization int64, alert alertRecord) (php.Value, error) {
	watches, err := alertWatches(ctx, organization, []alertRecord{alert})
	if err != nil || watches[0].trigger == nil {
		return nil, err
	}

	return watches[0].trigger, nil
}

// alertWatch is what one alert watches: its trigger, nil without one, and the decimals its
// profile shows each of the trigger's readings with, nil where it does not say.
type alertWatch struct {
	trigger   *php.Object
	precision []php.Value
}

// alertWatches is alertTrigger for many alerts, in their order, with as many queries for a
// hundred as for one.
func alertWatches(ctx context.Context, organization int64, alerts []alertRecord) ([]alertWatch, error) {
	named, err := activationSteps(ctx, alerts)
	if err != nil {
		return nil, err
	}
	found := make([]*watched, len(alerts))
	var bindings []*php.Object
	for i, alert := range alerts {
		if found[i] = watchedBy(alert, named[alert.ID]); found[i] != nil {
			bindings = append(bindings, found[i].sources...)
		}
	}
	names, err := readingNames(ctx, organization, bindings)
	if err != nil {
		return nil, err
	}
	watches := make([]alertWatch, len(alerts))
	for i, one := range found {
		if one != nil {
			watches[i] = one.stated(names)
		}
	}

	return watches, nil
}

// watched is what feeds an alert's step: the steps before it, nearest first, and the
// bindings of its readings.
type watched struct {
	upstream []*php.Object
	sources  []*php.Object
}

// watchedBy reads an alert's definition; nil when it has no alert step or no reading.
func watchedBy(alert alertRecord, named string) *watched {
	var definition php.Value
	if alert.workflow() {
		definition = alert.definition()
	}
	// The steps by id, as `keyBy('id')` keeps them: the first place, the last value.
	nodes := php.NewObject()
	if listed, isArray := php.ObjectOf(keyed(definition, "nodes")); isArray {
		for _, key := range listed.Keys {
			node, isNode := php.ObjectOf(listed.Values[key])
			id, hasID := node.Get("id")
			kind, hasType := node.Get("type")
			if !isNode || !hasID || id == nil || !hasType || kind == nil {
				continue
			}
			nodes.Set(rules.String(id), node)
		}
	}
	step := alertStep(named, nodes)
	if step == "" {
		return nil
	}
	var upstream []*php.Object
	for _, id := range upstreamOf(step, keyed(definition, "edges")) {
		if node, found := nodes.Get(id); found {
			upstream = append(upstream, node.(*php.Object))
		}
	}
	bindings := php.NewObject()
	if listed, isArray := php.ObjectOf(keyed(definition, "bindings")); isArray {
		for _, key := range listed.Keys {
			binding, isBinding := php.ObjectOf(listed.Values[key])
			if role, hasRole := binding.Get("role"); isBinding && hasRole && role != nil {
				bindings.Set(rules.String(role), binding)
			}
		}
	}
	var sources []*php.Object
	seen := map[string]bool{}
	for _, node := range upstream {
		if stepType(node) != "source.parameter.v1" {
			continue
		}
		config, _ := node.Get("config")
		role, _ := keyOf(config, "binding")
		if role == nil {
			continue
		}
		found, _ := bindings.Get(rules.String(role))
		binding, isBinding := found.(*php.Object)
		device, hasDevice := binding.Get("device_uuid")
		parameter, hasParameter := binding.Get("parameter_uuid")
		if !isBinding || !hasDevice || device == nil || !hasParameter || parameter == nil {
			continue
		}
		key := rules.String(device) + "|" + rules.String(parameter)
		if seen[key] {
			continue
		}
		seen[key] = true
		sources = append(sources, binding)
	}
	if len(sources) == 0 {
		return nil
	}

	return &watched{upstream, sources}
}

func stepType(node *php.Object) string {
	kind, _ := node.Get("type")

	return rules.String(kind)
}

// stated is the trigger as the API answers it.
func (w *watched) stated(names map[string]namedReading) alertWatch {
	var limits []*php.Object
	plain := true
	var window, sustained *php.Object
	for _, node := range w.upstream {
		kind := stepType(node)
		if kind == "compare.v1" || kind == "hysteresis.v1" {
			limits = append(limits, node)
		}
		if !slices.Contains([]string{"source.parameter.v1", "compare.v1", "hysteresis.v1", "sustained.v1", "cooldown.v1", "window.v1"}, kind) {
			plain = false
		}
		if kind == "window.v1" && window == nil {
			window = node
		}
		if kind == "sustained.v1" && sustained == nil {
			sustained = node
		}
	}
	// A limit is stated only when it is the whole story: one reading, one comparison,
	// nothing rescaling in between.
	simple := len(w.sources) == 1 && len(limits) == 1 && plain

	readings := php.List{}
	precision := []php.Value{}
	for i, binding := range w.sources {
		if i == 5 {
			break
		}
		device, _ := binding.Get("device_uuid")
		parameter, _ := binding.Get("parameter_uuid")
		reading := php.NewObject()
		reading.Set("device_uuid", rules.String(device))
		reading.Set("parameter_uuid", rules.String(parameter))
		named := names[rules.String(device)+"|"+rules.String(parameter)]
		if named.name != "" {
			reading.Set("name", named.name)
		} else {
			reading.Set("name", nil)
		}
		precision = append(precision, named.precision)
		unit, _ := binding.Get("unit")
		if unit != nil && unit != "" {
			reading.Set("unit", rules.String(unit))
		} else {
			reading.Set("unit", nil)
		}
		readings = append(readings, reading)
	}
	trigger := php.NewObject()
	trigger.Set("readings", readings)
	trigger.Set("condition", nil)
	trigger.Set("sustained_seconds", nil)
	trigger.Set("window", nil)
	if simple {
		trigger.Set("condition", limitOf(limits[0]))
		if sustained != nil {
			if seconds := keyed(keyed(sustained, "config"), "seconds"); seconds != nil {
				trigger.Set("sustained_seconds", php.Int(rules.Whole(seconds)))
			}
		}
		if window != nil {
			config := keyed(window, "config")
			stated := php.NewObject()
			stated.Set("aggregate", keyed(config, "aggregate"))
			if duration := keyed(config, "duration_seconds"); duration != nil {
				stated.Set("duration_seconds", php.Int(rules.Whole(duration)))
			} else {
				stated.Set("duration_seconds", nil)
			}
			trigger.Set("window", stated)
		}
	}

	return alertWatch{trigger, precision}
}

// keyed is `$value[$key] ?? null`.
func keyed(value php.Value, key string) php.Value {
	found, _ := keyOf(value, key)

	return found
}

// activationSteps are the steps the alerts' activations name, by alert.
func activationSteps(ctx context.Context, alerts []alertRecord) (map[int64]string, error) {
	steps := map[int64]string{}
	ids := []string{}
	for _, alert := range alerts {
		if alert.workflow() && alert.ActivationTransitionID != nil && *alert.ActivationTransitionID != "" {
			ids = append(ids, *alert.ActivationTransitionID)
		}
	}
	if len(ids) == 0 {
		return steps, nil
	}
	actions, err := db.Select[struct {
		ID           string
		DeploymentID *int64
		NodeID       *string
	}](ctx, `select id, automation_deployment_id as deployment_id, node_id from public.automation_actions where id in (?)`, many(ids))
	if err != nil {
		return nil, err
	}
	for _, alert := range alerts {
		for _, action := range actions {
			if alert.ActivationTransitionID != nil && action.ID == *alert.ActivationTransitionID && action.NodeID != nil &&
				alert.DeploymentID != nil && action.DeploymentID != nil && *alert.DeploymentID == *action.DeploymentID {
				steps[alert.ID] = *action.NodeID
			}
		}
	}

	return steps, nil
}

// alertStep is the alert step that raised this episode: the one its activation names,
// else the definition's only one.
func alertStep(named string, nodes *php.Object) string {
	var steps []string
	for _, id := range nodes.Keys {
		if kind, _ := keyOf(nodes.Values[id], "type"); kind == "action.alert.v1" {
			steps = append(steps, id)
		}
	}
	if slices.Contains(steps, named) {
		return named
	}
	if len(steps) == 1 {
		return steps[0]
	}

	return ""
}

// upstreamOf is every step that feeds `step`, nearest first.
func upstreamOf(step string, edges php.Value) []string {
	seen := map[string]bool{step: true}
	queue := []string{step}
	var found []string
	listed, _ := php.ObjectOf(edges)
	for len(queue) > 0 {
		target := queue[0]
		queue = queue[1:]
		if listed == nil {
			break
		}
		for _, key := range listed.Keys {
			edge := listed.Values[key]
			source, isText := keyed(edge, "source").(string)
			to, _ := keyed(edge, "target").(string)
			if to != target || !isText || seen[source] {
				continue
			}
			seen[source] = true
			found = append(found, source)
			queue = append(queue, source)
		}
	}

	return found
}

// limitOf is AlertTrigger::condition: the comparison a limit step makes.
func limitOf(node *php.Object) php.Value {
	config := keyed(node, "config")
	if kind, _ := node.Get("type"); kind == "compare.v1" {
		operator, value := keyed(config, "operator"), keyed(config, "value")
		if operator == nil || value == nil || !isNumeric(value) {
			return nil
		}
		condition := php.NewObject()
		condition.Set("kind", "compare")
		condition.Set("operator", rules.String(operator))
		condition.Set("value", plusZero(value))

		return condition
	}
	above, below := keyed(config, "activate_above"), keyed(config, "clear_below")
	if above == nil || below == nil || !isNumeric(above) || !isNumeric(below) {
		return nil
	}
	condition := php.NewObject()
	condition.Set("kind", "hysteresis")
	condition.Set("activate_above", plusZero(above))
	condition.Set("clear_below", plusZero(below))

	return condition
}

// isNumeric is PHP's is_numeric.
func isNumeric(value php.Value) bool {
	switch value.(type) {
	case php.Int, php.Float:
		return true
	case string:
		_, numeric := rules.Numeric(value)

		return numeric
	}

	return false
}

// plusZero is `$value + 0`: a number as it is, numeric text as an integer when it is
// one, else as a float.
func plusZero(value php.Value) php.Value {
	text, isText := value.(string)
	if !isText {
		return value
	}
	if rules.Integer(text) {
		return php.Int(rules.Whole(text))
	}
	number, _ := rules.Numeric(text)

	return php.Float(number)
}

// namedReading is what a device's profile calls a reading and the decimals it is shown
// with; empty and nil where it does not say.
type namedReading struct {
	name      string
	precision php.Value
}

// readingNames are the readings' names, by "device|parameter", from the configuration each
// binding was made against, for devices of this organization only.
func readingNames(ctx context.Context, organization int64, bindings []*php.Object) (map[string]namedReading, error) {
	names := map[string]namedReading{}
	uuids := []string{}
	configurations := []string{}
	for _, binding := range bindings {
		device, _ := binding.Get("device_uuid")
		uuids = append(uuids, rules.String(device))
		if configured, _ := binding.Get("configuration_uuid"); configured != nil && configured != "" {
			configurations = append(configurations, rules.String(configured))
		}
	}
	if len(uuids) == 0 {
		return names, nil
	}
	type owned struct {
		ID      int64
		UUID    string
		Applied *string
	}
	rows, err := db.Select[owned](ctx, `select id, uuid::text as uuid, applied_configuration_uuid::text as applied from public.devices where organization_id = ? and uuid in (?)`, organization, many(uuids))
	if err != nil {
		return nil, err
	}
	devices := map[string]owned{}
	for _, device := range rows {
		devices[device.UUID] = device
		if device.Applied != nil && *device.Applied != "" {
			configurations = append(configurations, *device.Applied)
		}
	}
	if len(devices) == 0 || len(configurations) == 0 {
		return names, nil
	}
	slices.Sort(configurations)
	kept, err := db.Select[struct {
		UUID     string
		DeviceID int64
		Profile  *string
	}](ctx, `select uuid::text as uuid, device_id, definition->>'profile_canonical_json' as profile from public.device_configurations where uuid in (?)`, many(slices.Compact(configurations)))
	if err != nil {
		return nil, err
	}
	type of struct {
		device        int64
		configuration string
	}
	profiles := map[of]*string{}
	for _, configuration := range kept {
		profiles[of{configuration.DeviceID, configuration.UUID}] = configuration.Profile
	}
	// Devices of one profile hold the same text, which is read once.
	read := map[string]*php.Object{}
	parametersOf := func(profile string) *php.Object {
		parameters, known := read[profile]
		if !known {
			decoded, _ := php.Decode([]byte(profile))
			parameters, _ = php.ObjectOf(keyed(decoded, "parameters"))
			read[profile] = parameters
		}

		return parameters
	}
	for _, binding := range bindings {
		device, _ := binding.Get("device_uuid")
		parameter, _ := binding.Get("parameter_uuid")
		found, known := devices[rules.String(device)]
		if !known {
			continue
		}
		configured, _ := binding.Get("configuration_uuid")
		profile, chosen := profiles[of{found.ID, rules.String(configured)}]
		if !chosen && found.Applied != nil {
			profile = profiles[of{found.ID, *found.Applied}]
		}
		if profile == nil {
			continue
		}
		parameters := parametersOf(*profile)
		if parameters == nil {
			continue
		}
		for _, key := range parameters.Keys {
			candidate := parameters.Values[key]
			if uuid := keyed(candidate, "uuid"); uuid == nil || rules.String(uuid) != rules.String(parameter) {
				continue
			}
			names[rules.String(device)+"|"+rules.String(parameter)] = namedReading{parameterName(candidate), parameterPrecision(candidate)}

			break
		}
	}

	return names, nil
}

// parameterName is what a profile calls a parameter.
func parameterName(parameter php.Value) string {
	for _, key := range []string{"label", "name", "key"} {
		if name := keyed(parameter, key); name != nil {
			text, _ := name.(string)

			return text
		}
	}

	return ""
}

// parameterPrecision is the decimals a profile shows a parameter with, nil when it does not say.
func parameterPrecision(parameter php.Value) php.Value {
	if decimals, whole := keyed(keyed(parameter, "display"), "precision").(php.Int); whole && decimals >= 0 {
		return decimals
	}

	return nil
}
