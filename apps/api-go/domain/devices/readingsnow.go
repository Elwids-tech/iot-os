package devices

import (
	"context"
	"slices"
	"strings"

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

// readingNow is a reading as the lists on a phone show it (spec 056): its value, how far to
// trust it, and when it was measured and received.
type readingNow struct {
	Value      php.Value `json:"value"`
	Quality    string    `json:"quality"`
	Uncertain  bool      `json:"uncertain"`
	SourceBad  bool      `json:"source_bad"`
	ObservedAt php.Value `json:"observed_at"`
	ReceivedAt php.Value `json:"received_at"`
}

func readingNowOf(reading *php.Object) readingNow {
	now := readingNow{Quality: rules.String(keyed(reading, "quality")), SourceBad: keyed(reading, "source_bad") == true,
		ObservedAt: keyed(reading, "observed_at"), ReceivedAt: keyed(reading, "received_at")}
	// A stale reading keeps what its source said of it in a field of its own.
	now.Uncertain = now.Quality == "uncertain" || keyed(reading, "uncertain") == true
	// A source that calls its value bad gives none: the one it sent is not a measurement.
	if value := keyed(reading, "value"); !now.SourceBad && scalar(value) {
		now.Value = value
	}

	return now
}
