package adapters

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/profiles"
	"app/support/api"
	"app/support/input"
	"app/support/logic"
	"app/support/php"
	"app/support/rules"
)

// An OPC UA data source saved (spec 038 US3, spec 040 FR-005): PointMaps::source holds
// its point map to the contract, the device type and the organization's point limit, and
// PointMaps::deviceTypeFor publishes a device type revision whose command points'
// parameters accept commands, when the one chosen does not.

// pointMapSource is PointMaps::source: the source of an OPC UA data source, its
// connection the organization's and its map one that may run on this device type.
func pointMapSource(ctx context.Context, organization int64, source php.Value, artifact *artifactRow, adapter int64) (*php.Object, *connectionRow, *web.Response, error) {
	connection, refused, err := pointConnection(ctx, organization, text(get(source, "connection_uuid")))
	if refused != nil || err != nil {
		return nil, nil, refused, err
	}
	pointMap := get(source, "point_map")
	if !rules.IsArray(pointMap) {
		return nil, nil, api.Refused("source.point_map", "Choose the equipment and readings to collect."), nil
	}
	invalid, err := validatePointMap(ctx, pointMap)
	if err != nil {
		return nil, nil, nil, err
	}
	if invalid != nil {
		return nil, nil, invalid.Response(), nil
	}
	published := map[string]bool{}
	for _, parameter := range list(get(stored(&artifact.Definition), "parameters")) {
		if get(parameter, "reports_state") != false && get(parameter, "kind") != "derived" {
			if key, isText := get(parameter, "key").(string); isText {
				published[key] = true
			}
		}
	}
	unknown := &api.Invalid{}
	readings := asObject(get(pointMap, "readings"))
	for _, i := range readings.Keys {
		key, isText := get(readings.Values[i], "key").(string)
		if !isText || !published[key] {
			unknown.Add("source.point_map.readings."+i+".key", "The device type has no reading called "+rules.String(get(readings.Values[i], "key"))+".")
		}
	}
	if unknown.Any() {
		return nil, nil, unknown.Response(), nil
	}
	limit, err := pointLimit(ctx, organization, pointMap, adapter)
	if err != nil {
		return nil, nil, nil, err
	}
	number := func(key string) string { return strconv.FormatInt(int64(limit.Values[key].(php.Int)), 10) }
	if limit.Values["over"].(php.Int) > 0 {
		return nil, nil, unprocessable("This map reads " + number("adding") + " points; with the " + number("used") + " other data sources read, that is " +
			number("over") + " over this organization's limit of " + number("max") + "."), nil
	}
	out := php.NewObject()
	out.Set("type", "opcua")
	out.Set("connection_uuid", connection.UUID)
	out.Set("point_map", pointMap)

	return out, connection, nil, nil
}

// arrayIndex is the array key `$names[$value]` reads, as text.
func arrayIndex(value php.Value) (string, bool) {
	switch v := value.(type) {
	case php.Int:
		return strconv.FormatInt(int64(v), 10), true
	case string:
		return v, true
	case bool:
		if v {
			return "1", true
		}

		return "0", true
	}

	return "", false
}

// stateNameOf is a server's name for a state as a label keeps it, or empty.
func stateNameOf(name php.Value) string {
	text, _ := name.(string)
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > 64 {
		text = string([]rune(text)[:64])
	}

	return text
}

// serverStates are a server's names for a point's states: by their numbers, and in the
// order it lists them where that is another.
type serverStates struct{ names, listed php.Value }

// mislabelled are the states a command sends whose label is what the server calls another
// state: a control that says Auto must not send the number for off. kept says that all of
// them stand at their names' places in the server's list, and every label within it, as
// earlier versions kept them; the save corrects those. States that only exchange their
// names, as equipment wired the other way round needs, are a person's and right.
func (s serverStates) mislabelled(sent php.List, labels map[int64]string) (wrong []int64, kept bool) {
	named := map[string]bool{}
	for _, name := range append(append(php.List{}, list(s.names)...), list(s.listed)...) {
		named[stateNameOf(name)] = true
	}
	kept = true
	later := false
	exchanged := map[string]int{}
	for _, value := range sent {
		number, _ := value.(php.Int)
		state, at := int64(number), strconv.FormatInt(int64(number), 10)
		label, name := labels[state], stateNameOf(get(s.names, at))
		if label == "" {
			continue
		}
		later = later || state >= int64(len(list(s.listed)))
		if label != name && named[label] {
			wrong = append(wrong, state)
			kept = kept && label == stateNameOf(get(s.listed, at))
			exchanged[label]++
			exchanged[name]--
		}
	}
	if kept && !later {
		return wrong, true
	}
	for _, difference := range exchanged {
		if difference != 0 {
			return wrong, false
		}
	}

	return nil, false
}

// labelled are the states a display gives a label, and those labels as text.
func labelled(states php.Value) (map[int64]php.Value, map[int64]string) {
	rows, labels := map[int64]php.Value{}, map[int64]string{}
	for _, state := range list(states) {
		number, whole := get(state, "value").(php.Int)
		if label := stateNameOf(get(state, "label")); rules.IsArray(state) && whole && label != "" {
			rows[int64(number)], labels[int64(number)] = state, label
		}
	}

	return rows, labels
}

// labelsFromServer is StateLabels::fromServer: for each state that may be sent, the
// label a person gave it, or else the server's name for it.
func labelsFromServer(values php.List, server serverStates, existing php.Value) php.List {
	rows, labels := labelled(existing)
	if wrong, kept := server.mislabelled(values, labels); kept {
		for _, state := range wrong {
			delete(rows, state)
		}
	}
	out := php.List{}
	for _, value := range values {
		if number, whole := value.(php.Int); whole {
			if state, found := rows[int64(number)]; found {
				out = append(out, state)

				continue
			}
		}
		index, _ := arrayIndex(value)
		if label := stateNameOf(get(server.names, index)); label != "" {
			row := php.NewObject()
			row.Set("value", value)
			row.Set("label", label)
			out = append(out, row)
		}
	}

	return out
}

// commandDisplay is the display configuration of PointMaps::commandAttributes: the
// command's limits and states over what the parameter shows.
func commandDisplay(reading php.Value, current php.Value, server serverStates) *php.Object {
	command := get(reading, "command")
	display := spread(current)
	if limits := get(command, "limits"); limits != nil {
		display.Set("min", get(limits, "0"))
		display.Set("max", get(limits, "1"))
		if get(reading, "unit") == "%" {
			if widget, _ := display.Get("widget"); widget == nil {
				display.Set("widget", "slider")
			}
		}
	}
	if states := get(command, "states"); states != nil {
		values := list(states)
		display.Set("options", values)
		var existing php.Value = php.List{}
		if current := get(display, "states"); rules.IsArray(current) {
			existing = current
		}
		if labels := labelsFromServer(values, server, existing); len(labels) > 0 {
			display.Set("states", labels)
		} else {
			display.Delete("states")
		}
	}

	return display
}

// commandReadings are the map's readings marked as commands, by key (the last of a key
// kept where the first stood).
func commandReadings(pointMap php.Value) *php.Object {
	readings := php.NewObject()
	for _, reading := range list(get(pointMap, "readings")) {
		command := get(reading, "command")
		if rules.IsArray(command) {
			readings.Set(rules.String(get(reading, "key")), reading)
		}
	}

	return readings
}

// labelsChecked is how long a save that holds its organization's row waits for the server
// when every state has a label already: only to correct one, which the review refuses.
const labelsChecked = 5 * time.Second

// stateNames is PointMaps::stateNames: the server's names for the states of each state
// command, also of one whose states all have a label, which may be another state's. An
// answer the server cannot give leaves the labels as they are.
func stateNames(ctx context.Context, connection *connectionRow, pointMap php.Value, readings *php.Object, parameters php.List) map[string]serverStates {
	named, unlabelled := false, false
	for _, parameter := range parameters {
		_, labels := labelled(get(get(parameter, "display"), "states"))
		for _, value := range list(get(get(readings.Values[rules.String(get(parameter, "key"))], "command"), "states")) {
			number, _ := value.(php.Int)
			named = true
			unlabelled = unlabelled || labels[int64(number)] == ""
		}
	}
	if !named {
		return nil
	}
	if !unlabelled && db.InTransaction(ctx) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, labelsChecked)
		defer cancel()
	}
	rows, refused, err := firstEquipment(ctx, connection, pointMap)
	if refused != nil || err != nil {
		return nil
	}

	return statesOf(rows)
}

// statesOf are the names of the states of each point of a check that has any, by key.
func statesOf(rows php.List) map[string]serverStates {
	names := map[string]serverStates{}
	for _, row := range rows {
		if states := get(row, "states"); states != nil || get(row, "listed_states") != nil {
			names[text(get(row, "key"))] = serverStates{names: states, listed: get(row, "listed_states")}
		}
	}

	return names
}

// mislabelledCommands are the problems of a review's commands that the device type labels
// with another state's name on any of the equipment, one for each reading.
func mislabelledCommands(definition, pointMap, checked php.Value) php.List {
	problems := php.List{}
	readings := commandReadings(pointMap)
	labels := map[string]map[int64]string{}
	for _, parameter := range list(get(definition, "parameters")) {
		if get(parameter, "kind") != "derived" {
			_, labels[rules.String(get(parameter, "key"))] = labelled(get(get(parameter, "display"), "states"))
		}
	}
	for i, equipment := range list(get(checked, "equipment")) {
		server := statesOf(list(get(equipment, "readings")))
		for _, key := range readings.Keys {
			wrong, kept := server[key].mislabelled(list(get(get(readings.Values[key], "command"), "states")), labels[key])
			if len(wrong) == 0 {
				continue
			}
			fix := "Correct the label in the device type, or collect this equipment with a device type whose labels fit it."
			if kept && i == 0 { // the equipment a save asks about
				fix = "Save this data source again to correct its labels."
			}
			row := php.NewObject()
			row.Set("source_id", get(equipment, "source_id"))
			row.Set("key", key)
			row.Set("problem", "The command "+rules.String(get(readings.Values[key], "name"))+" calls state "+strconv.FormatInt(wrong[0], 10)+" "+labels[key][wrong[0]]+
				", which is another state on the server. "+fix)
			problems = append(problems, row)
			delete(labels, key)
		}
	}

	return problems
}

// deviceTypeFor is PointMaps::deviceTypeFor: the device type revision a map with command
// points runs on, the given one or a new one published with exactly the change.
func deviceTypeFor(ctx context.Context, artifact *artifactRow, pointMap php.Value, connection *connectionRow) (*artifactRow, *web.Response, error) {
	readings := commandReadings(pointMap)
	definition := stored(&artifact.Definition)
	parameters := php.List{}
	for _, parameter := range list(get(definition, "parameters")) {
		if _, command := readings.Get(rules.String(get(parameter, "key"))); command && get(parameter, "kind") != "derived" {
			parameters = append(parameters, parameter)
		}
	}
	names := stateNames(ctx, connection, pointMap, readings, parameters)
	var changes []profiles.CommandChange
	changed := map[string]bool{}
	for _, parameter := range parameters {
		key := rules.String(get(parameter, "key"))
		var current php.Value = php.List{}
		if display := get(parameter, "display"); display != nil {
			current = display
		}
		want := commandDisplay(readings.Values[key], current, names[key])
		if !rules.Truthy(get(parameter, "accepts_command")) || !rules.Truthy(get(parameter, "reports_state")) || !logic.LooseEqual(current, php.Array(want)) {
			uuid := rules.String(get(parameter, "uuid"))
			changes = append(changes, profiles.CommandChange{UUID: uuid, Display: php.Array(want)})
			changed[uuid] = true
		}
	}
	if len(changes) == 0 {
		return artifact, nil, nil
	}
	type profileRow struct {
		Name     string
		Status   string
		Revision int64
		Artifact int64
	}
	profile, err := db.SelectOne[profileRow](ctx, `select p.name, p.status, p.revision, a.revision as artifact
		from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where a.id = ?`, artifact.ID)
	if err != nil {
		return nil, nil, err
	}
	keys := map[string]bool{}
	for _, parameter := range list(get(definition, "parameters")) {
		if changed[rules.String(get(parameter, "uuid"))] {
			keys[rules.String(get(parameter, "key"))] = true
		}
	}
	var labels []string
	for _, key := range readings.Keys {
		if keys[key] {
			labels = append(labels, rules.String(get(readings.Values[key], "name")))
		}
	}
	marking := "Marking " + strings.Join(labels, ", ") + " as a command publishes a new revision of the device type " + profile.Name
	if profile.Artifact != profile.Revision {
		return nil, unprocessable(marking + ". This data source uses revision " + strconv.FormatInt(profile.Artifact, 10) +
			"; choose revision " + strconv.FormatInt(profile.Revision, 10) + " first."), nil
	}
	if profile.Status != "published" {
		return nil, unprocessable(marking + ", which has unpublished changes. Publish or discard them first."), nil
	}
	uuid, err := profiles.PublishCommands(ctx, artifact.ProfileID, changes)
	if refused := input.AnswerOf(err); refused != nil {
		return nil, refused, nil
	}
	if err != nil {
		return nil, nil, err
	}
	made, err := db.SelectOne[artifactRow](ctx, `select a.id, a.uuid::text as uuid, a.device_profile_id as profile_id, a.definition_hash, a.definition::text as definition,
			p.status as profile_status
		from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where a.uuid = ?::uuid`, uuid)
	if err != nil {
		return nil, nil, err
	}

	return &made, nil, nil
}
