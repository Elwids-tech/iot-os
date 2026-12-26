package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/devices"
	"app/domain/thresholds"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Thresholds through the assistant (spec 048, story 8). It reads what watches a profile's
// readings and proposes what should; only the person's Save writes it (FR-036).

const (
	readThresholdsTool    = "read_thresholds"
	proposeThresholdsTool = "propose_thresholds"
	thresholdsSection     = "thresholds"
	// maxThresholdsAtOnce is how many readings one proposal covers.
	maxThresholdsAtOnce = 20
)

const (
	forDevice  = "device"
	forProfile = "profile"
)

const (
	thresholdsMoved = "These thresholds were changed since this was proposed. Ask for a new proposal."
	chooseWhom      = "Choose whether this is for that device only or for every device of the profile."
	coloursOnly     = "Thresholds colour the panels that follow them. Alerts from thresholds are not sent yet."
)

const (
	readThresholdsText = `Read the thresholds of a device profile's readings: what counts as normal, warning or critical for each, with names and colours, and the devices that have their own. Give device_uuid for one device and its profile, or profile_uuid. Read before you propose.`

	proposeThresholdsText = `Propose thresholds for one or several readings. Nothing is saved: below your answer the person sees the ranges and saves or discards them. Give every reading in one call; a new call replaces the proposal that waits.
For a number give ranges, lowest first: the lowest has no "from", each other one starts at its "from". For an on/off or choice reading give values, with "true" and "false" for on/off. Level is normal, warning or critical. Give a color only when the person asks for one.
Give device_uuid when they speak of one device. Naming a device does not say whether the change is for it alone: leave applies_to out unless they said "only this device" or "all of them", and say that they choose that below your answer.
basis says to the person what the values come from, such as "You gave 95 % as fully shut.": their words, a dashboard's ranges, the profile, or readings you looked at. Without one, ask instead.`
)

const thresholdsPrompt = `Thresholds. A reading of a device profile has thresholds: ranges of a number, or a level for each value of an on/off or choice reading. Every dashboard panel that follows them draws them, and a device may have its own. When the person speaks of limits, thresholds, what is normal or too high for a reading, device or profile, read them with read_thresholds and change them with propose_thresholds. Ranges in a panel's reading_settings are only for that one panel's own colours: use them when they speak of the panel. Never invent a limit: take it from the person, a dashboard, the profile or past readings, and ask when there is none, or when you cannot tell which side is bad. A proposal is not saved until they press Save below your answer: never say that it is. Say that thresholds colour panels, and that alerts from them are not sent yet, when they ask to be alerted; an automation can alert them today.`

// thresholdRow is a range, or a value's row, as the tool takes it.
func thresholdRow(first string, firstSchema *php.Object, required string) *php.Object {
	text := func(description string) *php.Object { return described(description, "type", "string") }
	properties := object(first, firstSchema,
		"label", text("Its name, such as Too warm."),
		"level", object("type", "string", "enum", enumerated("normal", "warning", "critical")),
		"color", text("#rrggbb, only for a colour of its own. Without it, its level's."))
	asked := php.List{"label", "level"}
	if required != "" {
		asked = append(php.List{required}, asked...)
	} else {
		properties.Set("key", text("The key of the row this one replaces, as read."))
	}

	return object("type", "object", "properties", properties, "required", asked)
}

func thresholdToolsOf(a *workspaceReply) []tool {
	text := func(description string) *php.Object { return described(description, "type", "string") }
	id := func() *php.Object { return object("type", "string", "format", "uuid") }
	item := object("type", "object", "properties", object(
		"profile_uuid", id(), "parameter_uuid", id(), "device_uuid", id(),
		"applies_to", object("type", "string", "enum", enumerated(forDevice, forProfile)),
		"ranges", object("type", "array", "items", thresholdRow("from", object("type", "number", "description", "Where the range starts. Leave out for the lowest."), "")),
		"values", object("type", "array", "items", thresholdRow("value", text("The reading's value."), "value")),
		"hold_seconds", object("type", "integer", "minimum", 0, "maximum", 86400, "description", "How long a level must last. Leave out to keep it."),
		"margin", object("type", "number", "minimum", 0, "description", "How far back a number must come to clear. Leave out to keep it."),
		"basis", text("One sentence: what these values come from."),
	), "required", php.List{"profile_uuid", "parameter_uuid", "basis"})

	return []tool{
		{Name: readThresholdsTool, Description: readThresholdsText, Required: php.List{},
			Properties: object("profile_uuid", id(), "device_uuid", id()), Handle: a.onDashboards(readThresholdsTool, a.readThresholds), Read: a.readThresholds},
		{Name: proposeThresholdsTool, Description: proposeThresholdsText, Required: php.List{"thresholds"},
			Properties: object("thresholds", object("type", "array", "maxItems", maxThresholdsAtOnce, "items", item)),
			Handle:     a.onDashboards(proposeThresholdsTool, a.proposeThresholds)},
	}
}

// definitionOf is a stored definition as the model reads it, nil for a set that is not there.
func definitionOf(current thresholds.Current) php.Value {
	if current.Revision == 0 {
		return nil
	}
	decodedDefinition, _ := php.Decode(current.Definition)

	return decodedDefinition
}

func (a *workspaceReply) readThresholds(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{{"profile_uuid", "sometimes|uuid"}, {"device_uuid", "sometimes|uuid"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	profile, device := rules.String(arguments.Values["profile_uuid"]), rules.String(arguments.Values["device_uuid"])
	if profile == "" && device == "" {
		return nil, invalidArgument("profile_uuid", "Give a profile_uuid or a device_uuid."), nil
	}
	watched, err := thresholds.Watching(ctx, in.OrganizationID, profile, device)
	if err != nil {
		return nil, nil, err
	}
	if watched == nil {
		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}
	readings := php.List{}
	for _, each := range watched.Readings {
		reading := object("parameter_uuid", each.ParameterUUID, "key", each.Key, "label", each.Label, "unit", each.Unit, "kind", each.Kind,
			"profile_thresholds", definitionOf(each.Profile), "devices_with_their_own", php.Int(each.Overrides))
		if each.Options != nil {
			reading.Set("takes", texts(each.Options))
		}
		if watched.DeviceUUID != "" {
			reading.Set("this_devices_own", definitionOf(each.Device))
		}
		readings = append(readings, reading)
	}
	shown := object("profile", object("uuid", watched.ProfileUUID, "name", watched.ProfileName, "devices", php.Int(watched.Devices)),
		"readings", readings, "may_save", in.Can(authorization.ThresholdManage), "about_alerts", coloursOnly)
	if watched.DeviceUUID != "" {
		shown.Set("device", object("uuid", watched.DeviceUUID, "name", watched.DeviceName))
	}
	last, err := db.Select[struct{ Status, Summary string }](ctx, `select status, summary from public.assistant_proposals
		where conversation_id = ?::uuid and section = ? order by created_at desc, id desc limit 1`, a.conversation.ID, thresholdsSection)
	if err != nil {
		return nil, nil, err
	}
	if len(last) > 0 {
		shown.Set("last_proposal", object("status", last[0].Status, "summary", last[0].Summary))
	}

	return &devices.AgentResult{Data: shown}, nil, nil
}

func texts(all []string) php.List {
	list := php.List{}
	for _, one := range all {
		list = append(list, one)
	}

	return list
}

// rowsOf are the rows of a definition under a key.
func rowsOf(definition php.Value, key string) []*php.Object {
	var rows []*php.Object
	for _, one := range values(lookup(definition, key)) {
		if row, isObject := php.ObjectOf(one); isObject {
			rows = append(rows, row)
		}
	}

	return rows
}

// proposedDefinition is the definition as the editor would send it. A row that replaces one
// that is there keeps its key and whether it alerts, which a proposal does not set, and
// what was not said keeps what was.
func proposedDefinition(item *php.Object, kind string, was php.Value) *php.Object {
	field, at := "ranges", "from"
	if kind == thresholds.KindValues {
		field, at = "values", "value"
	}
	before := rowsOf(was, field)
	same := func(a, b php.Value) bool { return php.EncodeCanonical(a) == php.EncodeCanonical(b) }
	var rows []*php.Object
	for _, sent := range values(item.Values[field]) {
		row, isObject := php.ObjectOf(sent)
		if !isObject {
			continue
		}
		made := object("label", row.Values["label"], "level", row.Values["level"])
		made.Set(at, row.Values[at])
		if color := row.Values["color"]; color != nil && color != "" {
			made.Set("color", color)
		}
		key, _ := row.Values["key"].(string)
		for _, old := range before {
			if key != "" && old.Values["key"] != key || key == "" && !same(old.Values[at], row.Values[at]) {
				continue
			}
			if kind == thresholds.KindNumeric {
				made.Set("key", old.Values["key"])
			}
			if old.Values["alert"] == true && row.Values["level"] != "normal" {
				made.Set("alert", true)
			}

			break
		}
		if made.Values["key"] == nil && key != "" {
			made.Set("key", key)
		}
		rows = append(rows, made)
	}
	if kind == thresholds.KindNumeric {
		// The lowest has no start and goes first; the rest by where they start.
		slices.SortStableFunc(rows, func(a, b *php.Object) int {
			return cmpFrom(a.Values["from"], b.Values["from"])
		})
	}
	listed := php.List{}
	for _, row := range rows {
		listed = append(listed, row)
	}
	definition := object(field, listed)
	for _, setting := range []string{"hold_seconds", "margin"} {
		if setting == "margin" && kind != thresholds.KindNumeric {
			continue
		}
		if value := item.Values[setting]; value != nil {
			definition.Set(setting, value)
		} else if old := lookup(was, setting); old != nil {
			definition.Set(setting, old)
		}
	}

	return definition
}

func cmpFrom(a, b php.Value) int {
	number := func(value php.Value) (float64, bool) {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(php.EncodeCanonical(value)), 64)

		return parsed, err == nil
	}
	left, hasLeft := number(a)
	right, hasRight := number(b)
	switch {
	case !hasLeft && !hasRight:
		return 0
	case !hasLeft:
		return -1
	case !hasRight:
		return 1
	case left < right:
		return -1
	case left > right:
		return 1
	}

	return 0
}

func (a *workspaceReply) proposeThresholds(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !in.Can(authorization.ThresholdManage) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{
		{"thresholds", "required|array|min:1|max:" + strconv.Itoa(maxThresholdsAtOnce)},
		{"thresholds.*.profile_uuid", "required|uuid"},
		{"thresholds.*.parameter_uuid", "required|uuid"},
		{"thresholds.*.device_uuid", "sometimes|nullable|uuid"},
		{"thresholds.*.applies_to", "sometimes|nullable|in:" + forDevice + "," + forProfile},
		{"thresholds.*.basis", "required|string|max:500"},
	}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	items, proposed, seen := php.List{}, php.List{}, map[string]bool{}
	var names []string
	changed := false
	for i, sent := range values(arguments.Values["thresholds"]) {
		field := "thresholds." + strconv.Itoa(i)
		item, isObject := php.ObjectOf(sent)
		if !isObject {
			return nil, invalidArgument(field, "Give each reading's thresholds."), nil
		}
		profile, device := rules.String(item.Values["profile_uuid"]), rules.String(item.Values["device_uuid"])
		parameter := strings.ToLower(rules.String(item.Values["parameter_uuid"]))
		watched, err := thresholds.Watching(ctx, in.OrganizationID, profile, device)
		if err != nil {
			return nil, nil, err
		}
		if watched == nil {
			return nil, invalidArgument(field+".profile_uuid", "No such profile, or the device does not use it."), nil
		}
		at := slices.IndexFunc(watched.Readings, func(r thresholds.Reading) bool { return r.ParameterUUID == parameter })
		if at < 0 {
			return nil, invalidArgument(field+".parameter_uuid", "This profile has no such reading that can have thresholds."), nil
		}
		reading := watched.Readings[at]
		if reading.Kind == thresholds.KindCounter {
			return nil, invalidArgument(field+".parameter_uuid", "Usage limits of a counter such as energy cannot be set yet."), nil
		}
		target := watched.ProfileUUID + "/" + parameter + "/" + watched.DeviceUUID
		if seen[target] {
			return nil, invalidArgument(field, "Give each reading once."), nil
		}
		seen[target] = true
		appliesTo := rules.String(item.Values["applies_to"])
		if watched.DeviceUUID == "" {
			appliesTo = ""
		}
		was := definitionOf(reading.Profile)
		if appliesTo == forDevice && reading.Device.Revision > 0 {
			was = definitionOf(reading.Device)
		}
		change := thresholds.Change{ProfileUUID: watched.ProfileUUID, ParameterUUID: parameter, Definition: proposedDefinition(item, reading.Kind, was)}
		if appliesTo == forDevice {
			change.DeviceUUID = watched.DeviceUUID
		}
		prepared, refused, err := thresholds.Prepare(ctx, in.OrganizationID, change)
		if err != nil {
			return nil, nil, err
		}
		if refused != nil {
			return nil, &devices.AgentRefusal{Status: http.StatusUnprocessableEntity, Message: reading.Label + ": " + saidIn(refused)}, nil
		}
		encoded, err := json.Marshal(prepared.Definition)
		if err != nil {
			return nil, nil, err
		}
		definition, _ := php.Decode(encoded)
		if was == nil || php.EncodeCanonical(was) != php.EncodeCanonical(definition) {
			changed = true
		}
		var whose, choice php.Value
		if watched.DeviceUUID != "" {
			whose = object("uuid", watched.DeviceUUID, "name", watched.DeviceName)
		}
		if appliesTo != "" {
			choice = appliesTo
		}
		items = append(items, object(
			"profile", object("uuid", watched.ProfileUUID, "name", watched.ProfileName, "devices", php.Int(watched.Devices)),
			"device", whose, "applies_to", choice,
			"parameter", object("uuid", parameter, "key", reading.Key, "label", reading.Label, "unit", reading.Unit, "kind", reading.Kind),
			"definition", definition, "basis", rules.String(item.Values["basis"]),
			"revision", object("profile", php.Int(reading.Profile.Revision), "device", php.Int(reading.Device.Revision)),
			"current", object("profile", definitionOf(reading.Profile), "device", definitionOf(reading.Device)),
		))
		proposed = append(proposed, object("reading", reading.Label, "unit", reading.Unit, "profile", watched.ProfileName,
			"devices_of_the_profile", php.Int(watched.Devices), "device", whose, "definition", definition))
		names = append(names, reading.Label)
	}
	if !changed {
		return nil, &devices.AgentRefusal{Status: http.StatusConflict, Message: "Nothing changes: the thresholds are already like this."}, nil
	}
	summary := "Thresholds for " + names[0]
	if len(names) > 1 {
		summary = "Thresholds for " + strconv.Itoa(len(names)) + " readings"
	}
	if err := a.keepThresholds(ctx, summary, object("items", items)); err != nil {
		return nil, nil, err
	}

	if a.run.Agent != nil {
		return &devices.AgentResult{Data: object("proposed", proposed, "saved", false, "about_alerts", coloursOnly)}, nil, nil
	}

	return &devices.AgentResult{Data: object("proposed", proposed, "saved", false,
		"shown_below_your_answer", "The ranges with Save and Discard. Nothing is saved until the person presses Save.",
		"about_alerts", coloursOnly, "write_next", wholeAnswer)}, nil, nil
}

// saidIn is what a refused save says.
func saidIn(answer *web.Response) string {
	decodedAnswer, _ := php.Decode(answer.Body)
	message, _ := lookup(decodedAnswer, "message").(string)

	return message
}

// keepThresholds keeps the proposal, in place of any that waits. An agent's takes the place
// only of one it covers: thresholds it proposed for other readings wait too.
func (a *workspaceReply) keepThresholds(ctx context.Context, summary string, changes *php.Object) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(php.EncodeCanonical(php.List{a.conversation.ID, id.String(), thresholdsSection, changes})))
	at := date.Now(ctx).UTC().Truncate(time.Second)

	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockConversation(ctx, a.conversation.ID); err != nil {
			return err
		}
		waits, err := db.Select[struct{ ID, Changes string }](ctx, `select id::text as id, changes::text as changes from public.assistant_proposals
			where conversation_id = ?::uuid and section = ? and status = 'pending'`, a.conversation.ID, thresholdsSection)
		if err != nil {
			return err
		}
		covered := readingsIn(changes)
		for _, one := range waits {
			if a.run.Agent != nil && slices.ContainsFunc(readingsIn(decoded(&one.Changes)), func(reading string) bool { return !slices.Contains(covered, reading) }) {
				continue
			}
			if _, err := db.Exec(ctx, `update public.assistant_proposals set status = 'superseded', updated_at = ? where id = ?::uuid`, at, one.ID); err != nil {
				return err
			}
		}
		_, err = db.Exec(ctx, `insert into public.assistant_proposals (id, conversation_id, run_id, section, summary, status, before, changes, evidence,
				diagnostics, content_hash, subject_id, created_at, updated_at)
			values (?::uuid, ?::uuid, ?::uuid, ?, ?, 'pending', '{}', ?::json, '[]', '[]', ?, ?::uuid, ?, ?)`,
			id.String(), a.conversation.ID, a.run.ID, thresholdsSection, summary, php.EncodeStored(changes, false), hex.EncodeToString(sum[:]),
			a.conversation.SubjectID, at, at)

		return err
	})
}

// readingsIn are the readings a proposal of thresholds is for, each of a profile or of one
// device.
func readingsIn(changes php.Value) []string {
	var found []string
	for _, item := range values(lookup(changes, "items")) {
		whose := rules.String(lookup(item, "device", "uuid"))
		if whose == "" || lookup(item, "applies_to") == "profile" {
			whose = "profile " + rules.String(lookup(item, "profile", "uuid"))
		}
		found = append(found, whose+" "+rules.String(lookup(item, "parameter", "uuid")))
	}

	return found
}

var errThresholdsMoved = errors.New("the thresholds changed since they were proposed")

// decideThresholds saves or discards a proposal of thresholds, with the person's own
// permission at this moment. It goes with no kind of work, and starts no reply.
func decideThresholds(r *web.Request, in *access.Context, c *conversation, proposal *proposalRow) *web.Response {
	fields := allFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"decision", "required|in:approve,reject"}, {"content_hash", "required|string|size:64"},
		{"request_id", "required|uuid"}, {"scope", "sometimes|nullable|in:" + forDevice + "," + forProfile}}); invalid.Any() {
		return invalid.Response()
	}
	decision, scope := rules.String(fields.Values["decision"]), rules.String(fields.Values["scope"])
	if proposal.ContentHash != rules.String(fields.Values["content_hash"]) {
		return api.Message(http.StatusConflict, "Review the latest proposal.")
	}
	var result php.Value
	err := db.Transaction(r, func(ctx context.Context) error {
		if err := lockConversation(ctx, c.ID); err != nil {
			return err
		}
		fresh, err := proposalByID(ctx, proposal.ID, false)
		if err != nil {
			return err
		}
		if fresh.Status == "applied" && decision == "approve" {
			result = decoded(fresh.Result)

			return nil
		}
		if fresh.Status == "dismissed" && decision == "reject" {
			return nil
		}
		busy, err := replying(ctx, c.ID)
		if err != nil {
			return err
		}
		if busy {
			return refuse(api.Message(http.StatusConflict, "Wait for the current response before deciding."))
		}
		if fresh.Status != "pending" {
			return refuse(api.Message(http.StatusConflict, "This proposal is no longer available."))
		}
		at := date.Now(ctx).UTC().Truncate(time.Second)
		if decision == "reject" {
			_, err := db.Exec(ctx, `update public.assistant_proposals set status = 'dismissed', updated_at = ? where id = ?::uuid`, at, fresh.ID)

			return err
		}
		if !in.Can(authorization.ThresholdManage) {
			return refuse(api.Message(http.StatusForbidden, "You may not manage thresholds."))
		}
		saved := php.List{}
		for _, each := range values(lookup(decoded(fresh.Changes), "items")) {
			one, err := storeProposed(ctx, in, each, scope)
			if err != nil {
				return err
			}
			saved = append(saved, one)
		}
		done := object("saved", saved)
		result = done
		_, err = db.Exec(ctx, `update public.assistant_proposals set status = 'applied', result = ?::json, updated_at = ? where id = ?::uuid`,
			php.EncodeStored(done, false), at, fresh.ID)

		return err
	})
	if errors.Is(err, errThresholdsMoved) {
		if _, err := db.Exec(r, `update public.assistant_proposals set status = 'superseded', updated_at = ? where id = ?::uuid`,
			date.Now(r).UTC().Truncate(time.Second), proposal.ID); err != nil {
			return failed(r, err)
		}

		return api.Message(http.StatusConflict, thresholdsMoved)
	}
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return answered(r, err)
	}

	return respondData(object("result", result, "run", nil, "notice", nil), http.StatusOK)
}

// storeProposed saves one reading of an approved proposal, for the device or the profile.
func storeProposed(ctx context.Context, in *access.Context, item php.Value, scope string) (*php.Object, error) {
	device, ofDevice := php.ObjectOf(lookup(item, "device"))
	target := forProfile
	if ofDevice && device != nil {
		choice, _ := lookup(item, "applies_to").(string)
		switch {
		case scope != "":
			target = scope
		case choice != "":
			target = choice
		case rules.Whole(lookup(item, "profile", "devices")) > 1:
			return nil, refuse(api.Message(http.StatusUnprocessableEntity, chooseWhom))
		}
	}
	change := thresholds.Change{ProfileUUID: rules.String(lookup(item, "profile", "uuid")),
		ParameterUUID: rules.String(lookup(item, "parameter", "uuid")), Definition: lookup(item, "definition")}
	if target == forDevice {
		change.DeviceUUID = rules.String(device.Values["uuid"])
	}
	prepared, refused, err := thresholds.Prepare(ctx, in.OrganizationID, change)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return nil, refuse(refused)
	}
	err = thresholds.Store(ctx, in, prepared, int(rules.Whole(lookup(item, "revision", target))))
	if answer := input.AnswerOf(err); answer != nil && answer.Status == http.StatusConflict {
		return nil, errThresholdsMoved
	} else if err != nil {
		return nil, err
	}
	var whose php.Value
	if target == forDevice {
		whose = change.DeviceUUID
	}

	return object("profile_uuid", change.ProfileUUID, "parameter_uuid", change.ParameterUUID, "device_uuid", whose), nil
}
