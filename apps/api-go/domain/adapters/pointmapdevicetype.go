package adapters

import (
	"strconv"

	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/profiles"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// DeviceTypeLimiter is the device type route's `throttle:20,1`: twenty a minute for
// each person, counted with the person's other routes limited on the route itself.
var DeviceTypeLimiter = api.Throttle{
	Rules: []api.Rule{api.PerMinute(20, "user", func(r *web.Request) string {
		if user := authentication.Current(r); user != nil {
			return "person:" + strconv.FormatInt(user.ID, 10)
		}

		return "person:" + r.IP()
	})},
}

// PointMapDeviceType answers POST .../device-adapters/point-map/device-type: a new
// device type whose readings are the map's, published at once (spec 038 FR-023;
// PointMapController::deviceType).
func PointMapDeviceType(r *web.Request) *web.Response {
	if refused := allowed(r, "", authorization.DeviceManage, "DeviceProfile.create", "DeviceProfile.publish"); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"name", "required|string|max:255"}, {"readings", "required|array|min:1|max:500"},
		{"readings.*.key", `required|string|max:255|regex:/^[a-zA-Z][a-zA-Z0-9._-]*$/|distinct`}, {"readings.*.name", "required|string|max:120"},
		{"readings.*.data_type", "required|in:number,boolean,state,text"}, {"readings.*.unit", "nullable|string|max:32"},
		{"readings.*.command", "sometimes|array"}, {"readings.*.command.state_key", "sometimes|string|max:255"},
		{"readings.*.command.limits", "sometimes|array|size:2"}, {"readings.*.command.limits.*", "numeric"},
		{"readings.*.command.states", "sometimes|array|max:64"}, {"readings.*.command.states.*", "integer|min:0"},
		{"readings.*.state_names", "sometimes|nullable|array|max:64"}, {"readings.*.state_names.*", "nullable|string|max:255"},
	}); invalid.Any() {
		return invalid.Response()
	}
	in := access.In(r.Context())
	made, err := profiles.DeviceTypeFromReadings(r.Context(), in.OrganizationID, in.User.ID, rules.String(fields.Values["name"]), validatedReadings(fields.Values["readings"]))
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return failed(err)
	}

	return data(made)
}

// validatedReadings is what `$request->validate(...)` keeps of the readings: an array
// with rules under it is not kept whole, only what those rules name, so a reading keeps
// its key, name, data type, unit, the command's state key, limits and states, and its
// state names (an empty array, which has nothing under it, is kept as it is).
func validatedReadings(sent php.Value) php.List {
	readings := php.List{}
	for _, reading := range list(sent) {
		kept := php.NewObject()
		object, _ := php.ObjectOf(reading)
		for _, key := range []string{"key", "name", "data_type", "unit"} {
			if value, found := object.Get(key); found {
				kept.Set(key, value)
			}
		}
		command, _ := php.ObjectOf(get(reading, "command"))
		if command != nil {
			keptCommand := php.NewObject()
			if value, found := command.Get("state_key"); found {
				keptCommand.Set("state_key", value)
			}
			for _, key := range []string{"limits", "states"} {
				if value, found := command.Get(key); found {
					keptCommand.Set(key, keptArray(value))
				}
			}
			if len(keptCommand.Keys) > 0 {
				kept.Set("command", keptCommand)
			}
		}
		if value, found := object.Get("state_names"); found {
			kept.Set("state_names", keptArray(value))
		}
		readings = append(readings, kept)
	}

	return readings
}

// keptArray is an array the rules look inside: its elements, as the rules named them
// (a list stays a list, keyed elements keep their keys).
func keptArray(value php.Value) php.Value {
	object, isArray := php.ObjectOf(value)
	if !isArray {
		return value
	}

	return php.Array(object)
}
