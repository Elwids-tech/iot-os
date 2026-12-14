package profiles

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/db"

	"app/domain/organizations"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"

	"go.laravel.com/web"
)

// A new device type whose readings are a point map's (PointMaps::deviceType; spec 038
// FR-023, spec 040; spec 041, Part 13j): a profile with one parameter a reading,
// published at once so a data source can use it.

var (
	readingKey    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._-]*$`)
	startsPlainly = regexp.MustCompile(`^[a-z0-9]`)
)

// DeviceTypeFromReadings is PointMaps::deviceType: the readings as validated (key,
// name, data_type, unit, command, state_names), made into a published profile. It
// answers the artifact's and profile's UUIDs, the name and the revision.
func DeviceTypeFromReadings(ctx context.Context, organization, actor int64, name string, readings php.List) (*php.Object, error) {
	if len(readings) == 0 || len(readings) > 500 {
		return nil, input.Refuse(api.Message(http.StatusUnprocessableEntity, "A device type needs 1 to 500 readings."))
	}
	out := php.NewObject()
	err := db.Transaction(ctx, func(ctx context.Context) error {
		code := organizations.Slug(name)
		if !startsPlainly.MatchString(code) {
			code = "device-type"
		}
		base := code
		for n := 2; ; n++ {
			taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_profiles where organization_id = ? and code = ? and deleted_at is null)`,
				organization, code)
			if err != nil {
				return err
			}
			if !taken {
				break
			}
			code = base + "-" + strconv.Itoa(n)
		}
		values := php.NewObject()
		values.Set("code", code)
		values.Set("name", name)
		values.Set("category", nil)
		id, err := createProfile(ctx, ProposalTarget{Organization: organization, Actor: actor}, values)
		if err != nil {
			return err
		}
		for i, reading := range readings {
			parameter, refused := readingParameter(reading, i)
			if refused != nil {
				return input.Refuse(refused)
			}
			if invalid := configurationErrors(parameter); invalid.Any() {
				prefixed := &api.Invalid{}
				for _, field := range invalid.Fields() {
					for _, message := range invalid.Messages(field) {
						prefixed.Add("readings."+strconv.Itoa(i)+"."+field, message)
					}
				}

				return input.Refuse(prefixed.Response())
			}
			if err := insertParameter(ctx, id, parameter); err != nil {
				return err
			}
		}
		locked, err := profileByID(ctx, id, true)
		if err != nil {
			return err
		}
		artifact, err := publishLocked(ctx, locked, actor)
		if err != nil {
			return err
		}
		out.Set("artifact_uuid", artifact.Values["uuid"])
		out.Set("profile_uuid", locked.UUID)
		out.Set("name", locked.Name)
		out.Set("revision", artifact.Values["revision"])

		return nil
	})

	return out, err
}

// readingParameter is PointMaps::parameter: a reading as a parameter's attributes.
func readingParameter(reading php.Value, order int) (*php.Object, *web.Response) {
	key := rules.String(at(reading, "key"))
	if !readingKey.MatchString(key) {
		return nil, api.Message(http.StatusUnprocessableEntity, key+" cannot be a reading key.")
	}
	kind, dataType := "measurement", "number"
	switch rules.String(orElse(at(reading, "data_type"), "number")) {
	case "boolean":
		kind, dataType = "state", "boolean"
	case "state":
		kind, dataType = "state", "integer"
	case "text":
		kind, dataType = "state", "string"
	}
	label := rules.String(orElse(at(reading, "name"), key))
	parameter := php.NewObject()
	parameter.Set("key", key)
	parameter.Set("label", php.Limit(label, 255))
	parameter.Set("kind", kind)
	parameter.Set("data_type", dataType)
	var unit php.Value
	if dataType == "number" {
		unit = at(reading, "unit")
	}
	parameter.Set("unit", unit)
	parameter.Set("reports_state", true)
	parameter.Set("accepts_command", false)
	parameter.Set("sort_order", php.Int(order))
	if _, isArray := php.ObjectOf(at(reading, "command")); isArray && dataType != "string" {
		parameter.Set("reports_state", true)
		parameter.Set("accepts_command", true)
		parameter.Set("display_config", commandDisplay(reading))
	}

	return parameter, nil
}

// commandDisplay is the display_config of PointMaps::commandAttributes for a new
// parameter: the command's limits as min and max (a slider for a percentage), its states
// as options, labelled with the server's names.
func commandDisplay(reading php.Value) php.Value {
	command := at(reading, "command")
	display := php.NewObject()
	if limits := at(command, "limits"); limits != nil {
		display.Set("min", at(limits, "0"))
		display.Set("max", at(limits, "1"))
		if at(reading, "unit") == "%" {
			display.Set("widget", "slider")
		}
	}
	if states := at(command, "states"); states != nil {
		values := php.List(listOf(states))
		display.Set("options", values)
		if labels := serverLabels(values, at(reading, "state_names")); len(labels) > 0 {
			display.Set("states", labels)
		}
	}

	return php.Array(display)
}

// serverLabels is StateLabels::fromServer with no labels kept: each state the server
// names, with its name trimmed to 64 characters.
func serverLabels(values php.List, names php.Value) php.List {
	labels := php.List{}
	for _, value := range values {
		name, isText := at(names, rules.String(value)).(string)
		name = strings.Trim(name, " \t\n\r\x00\x0b")
		if !isText || name == "" {
			continue
		}
		label := php.NewObject()
		label.Set("value", value)
		label.Set("label", firstRunes(name, 64))
		labels = append(labels, label)
	}

	return labels
}

// insertParameter is `$profile->parameters()->create($values)`: the saving hook's
// ingress check, a new UUID.
func insertParameter(ctx context.Context, profile int64, parameter *php.Object) error {
	conversion, err := ingress(parameter)
	if err != nil {
		return err
	}
	parameter.Set("ingress_conversion", conversion)
	columns, marks, args := []string{"device_profile_id"}, []string{"?"}, []any{profile}
	for _, key := range parameter.Keys {
		columns, marks, args = append(columns, key), append(marks, "?"), append(args, column(key, parameter.Values[key]))
		if jsonFields[key] {
			marks[len(marks)-1] = "?::jsonb"
		}
	}
	stamp := now(ctx)
	columns, marks, args = append(columns, "uuid", "created_at", "updated_at"), append(marks, "gen_random_uuid()", "?", "?"), append(args, stamp, stamp)
	_, err = db.Exec(ctx, `insert into public.profile_parameters (`+strings.Join(columns, ", ")+`) values (`+strings.Join(marks, ", ")+`)`, args...)

	return err
}

// orElse is `$value ?? $fallback`.
func orElse(value, fallback php.Value) php.Value {
	if value == nil {
		return fallback
	}

	return value
}

// firstRunes is mb_substr($text, 0, $n).
func firstRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) > n {
		runes = runes[:n]
	}

	return string(runes)
}
