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
	step, err := alertStep(ctx, alert, nodes)
	if err != nil || step == "" {
		return nil, err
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
	typeOf := func(node *php.Object) string { kind, _ := node.Get("type"); return rules.String(kind) }
	var sources []*php.Object
	seen := map[string]bool{}
	for _, node := range upstream {
		if typeOf(node) != "source.parameter.v1" {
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
		return nil, nil
	}
	names, err := readingNames(ctx, organization, sources)
	if err != nil {
		return nil, err
	}
	var limits []*php.Object
	plain := true
	var window, sustained *php.Object
	for _, node := range upstream {
		kind := typeOf(node)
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
	simple := len(sources) == 1 && len(limits) == 1 && plain

	readings := php.List{}
	for i, binding := range sources {
		if i == 5 {
			break
		}
		device, _ := binding.Get("device_uuid")
		parameter, _ := binding.Get("parameter_uuid")
		reading := php.NewObject()
		reading.Set("device_uuid", rules.String(device))
		reading.Set("parameter_uuid", rules.String(parameter))
		if name, known := names[rules.String(device)+"|"+rules.String(parameter)]; known {
			reading.Set("name", name)
		} else {
			reading.Set("name", nil)
		}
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

	return trigger, nil
}

// keyed is `$value[$key] ?? null`.
func keyed(value php.Value, key string) php.Value {
	found, _ := keyOf(value, key)

	return found
}

// alertStep is the alert step that raised this episode: the one its activation names,
// else the definition's only one.
func alertStep(ctx context.Context, alert alertRecord, nodes *php.Object) (string, error) {
	var steps []string
	for _, id := range nodes.Keys {
		if kind, _ := keyOf(nodes.Values[id], "type"); kind == "action.alert.v1" {
			steps = append(steps, id)
		}
	}
	if alert.ActivationTransitionID != nil && *alert.ActivationTransitionID != "" {
		named, err := db.Select[*string](ctx, `select node_id from public.automation_actions where id = ? and automation_deployment_id = ? limit 1`,
			*alert.ActivationTransitionID, alert.DeploymentID)
		if err != nil {
			return "", err
		}
		if len(named) > 0 && named[0] != nil && slices.Contains(steps, *named[0]) {
			return *named[0], nil
		}
	}
	if len(steps) == 1 {
		return steps[0], nil
	}

	return "", nil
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

// readingNames are the readings' names from the configuration each binding was made
// against, for devices of this organization only.
func readingNames(ctx context.Context, organization int64, bindings []*php.Object) (map[string]string, error) {
	uuids := []string{}
	for _, binding := range bindings {
		device, _ := binding.Get("device_uuid")
		uuids = append(uuids, rules.String(device))
	}
	devices, err := db.Select[struct {
		ID      int64
		UUID    string
		Applied *string
	}](ctx, `select id, uuid::text as uuid, applied_configuration_uuid::text as applied from public.devices where organization_id = ? and uuid in (?)`, organization, many(uuids))
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, binding := range bindings {
		device, _ := binding.Get("device_uuid")
		parameter, _ := binding.Get("parameter_uuid")
		index := slices.IndexFunc(devices, func(d struct {
			ID      int64
			UUID    string
			Applied *string
		}) bool {
			return d.UUID == rules.String(device)
		})
		if index < 0 {
			continue
		}
		found := devices[index]
		configured, _ := binding.Get("configuration_uuid")
		chosen := []string{}
		if configured != nil && configured != "" {
			chosen = append(chosen, rules.String(configured))
		}
		if found.Applied != nil && *found.Applied != "" {
			chosen = append(chosen, *found.Applied)
		}
		preferred := ""
		if configured != nil {
			preferred = rules.String(configured)
		}
		profiles, err := db.Select[*string](ctx, `select definition->>'profile_canonical_json' from public.device_configurations
			where device_id = ? and uuid in (?) order by case when uuid = ? then 0 else 1 end limit 1`, found.ID, many(chosen), preferred)
		if err != nil {
			return nil, err
		}
		if len(profiles) == 0 || profiles[0] == nil {
			continue
		}
		decoded, _ := php.Decode([]byte(*profiles[0]))
		parameters, _ := php.ObjectOf(keyed(decoded, "parameters"))
		if parameters == nil {
			continue
		}
		for _, key := range parameters.Keys {
			candidate := parameters.Values[key]
			if uuid := keyed(candidate, "uuid"); uuid == nil || rules.String(uuid) != rules.String(parameter) {
				continue
			}
			name := keyed(candidate, "label")
			if name == nil {
				name = keyed(candidate, "name")
			}
			if name == nil {
				name = keyed(candidate, "key")
			}
			if text, isText := name.(string); isText && text != "" {
				names[rules.String(device)+"|"+rules.String(parameter)] = text
			}

			break
		}
	}

	return names, nil
}
