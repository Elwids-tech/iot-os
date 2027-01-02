package devices

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// readingsNow are the newest readings of an organization's devices, by device UUID, each
// device's in the runtime's order. The caller names devices of this organization only, each
// once: the runtime refuses a request that names another's. False when it did not answer,
// which is not the same as a device that never reported.
func readingsNow(ctx context.Context, organizationUUID string, devices []string) (map[string][]*php.Object, bool, error) {
	readings := map[string][]*php.Object{}
	for chunk := range slices.Chunk(devices, 100) {
		named := strings.Join(chunk, ",")
		answer, refused, err := runtime.Get(ctx, "/internal/measurements/latest-batch", []runtime.Param{
			{Name: "organization_uuid", Value: &organizationUUID}, {Name: "devices", Value: &named}})
		if err != nil {
			return nil, false, err
		}
		if refused != nil {
			return nil, false, nil
		}
		for _, device := range chunk {
			listed, _ := lookupPath(answer, "data", device, "data").(php.List)
			for _, item := range listed {
				if reading, isArray := php.ObjectOf(item); isArray {
					readings[device] = append(readings[device], reading)
				}
			}
		}
	}

	return readings, true, nil
}

// readingsAsked are the UUIDs a request for readings names in `name[]`: 1 to 100, each once.
func readingsAsked(r *web.Request, name string) ([]string, *web.Response) {
	fields := alertQueryFields(r)
	if invalid := rules.Validate(fields, [][2]string{{name, "required|array|min:1|max:100"}, {name + ".*", "string|uuid|distinct"}}); invalid.Any() {
		return nil, invalid.Response()
	}
	sent, _ := fields.Get(name)
	listed, _ := php.ObjectOf(sent)
	asked := []string{}
	for _, key := range listed.Keys {
		asked = append(asked, rules.String(listed.Values[key]))
	}

	return asked, nil
}

// devicesOwned are those of the devices that are this organization's, each once.
func devicesOwned(ctx context.Context, organization int64, uuids []string) ([]string, error) {
	if len(uuids) == 0 {
		return nil, nil
	}

	return db.Select[string](ctx, `select uuid::text from public.devices where organization_id = ? and uuid in (?) order by uuid`, organization, many(uuids))
}

// readingsMeta says whether the runtime answered: when it did not, no value is known, which
// is not the same as never reported.
type readingsMeta struct {
	Available bool `json:"readings_available"`
}

// readingNow is a reading as the lists on a phone show it (spec 056): its value, how far to
// trust it, and when it was measured and received.
type readingNow struct {
	Value      json.RawMessage `json:"value"`
	Quality    string          `json:"quality"`
	Uncertain  bool            `json:"uncertain"`
	SourceBad  bool            `json:"source_bad"`
	ObservedAt json.RawMessage `json:"observed_at"`
	ReceivedAt json.RawMessage `json:"received_at"`
}

func readingNowOf(reading *php.Object) readingNow {
	now := readingNow{Quality: rules.String(keyed(reading, "quality")), SourceBad: keyed(reading, "source_bad") == true,
		ObservedAt: asJSON(keyed(reading, "observed_at")), ReceivedAt: asJSON(keyed(reading, "received_at"))}
	// A stale reading keeps what its source said of it in a field of its own.
	now.Uncertain = now.Quality == "uncertain" || keyed(reading, "uncertain") == true
	// A source that calls its value bad gives none: the one it sent is not a measurement.
	value := keyed(reading, "value")
	if now.SourceBad || !scalar(value) {
		value = nil
	}
	now.Value = asJSON(value)

	return now
}

// asJSON is a decoded value as JSON again.
func asJSON(value php.Value) json.RawMessage { return json.RawMessage(php.Encode(value)) }
