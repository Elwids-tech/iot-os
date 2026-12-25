package dashboards

import (
	"testing"

	"app/support/php"
)

// A panel may follow its reading's thresholds and recolour their levels (spec 048
// FR-013 to FR-016). Only panels that draw ranges keep the two keys.

func thresholdDevices(dataType string) map[string]boardDevice {
	id, configuration := int64(1), "configuration"
	profile := `{"parameters":[{"uuid":"parameter","label":"Reading","data_type":"` + dataType + `","unit":"°C"}]}`

	return map[string]boardDevice{"device": {
		ID: 1, UUID: "device", Name: "Sensor", ConfigurationDevice: &id, ConfigurationUUID: &configuration, Profile: &profile,
	}}
}

func checkedSource(t *testing.T, kind, dataType, settings string) *php.Object {
	t.Helper()
	decoded, ok := php.Decode([]byte(`{"device_uuid":"device","parameter_uuid":"parameter","label":"Reading",` +
		`"color":"#2563eb","base":{"label":"Normal","color":"#64748b"},"thresholds":[]` + settings + `}`))
	if !ok {
		t.Fatal("the source is not JSON")
	}
	source, _ := php.ObjectOf(decoded)
	if refusal := checkSource("widgets.0.config.sources.0", kind, source, thresholdDevices(dataType), map[string]bool{}); refusal != nil {
		t.Fatalf("%s was refused: %s %s", kind, refusal.field, refusal.message)
	}

	return source
}

func TestAFollowingSourceKeepsItsColoursAndNoRanges(t *testing.T) {
	for kind, dataType := range map[string]string{"status": "number", "timeseries": "number", "gauge": "integer", "table": "number", "state_history": "boolean"} {
		source := checkedSource(t, kind, dataType, `,"follow_thresholds":true,"range_colors":[{"key":"r2","color":"#3b82f6"}]`)
		if get(source, "follow_thresholds") != true {
			t.Errorf("%s lost follow_thresholds", kind)
		}
		colours, _ := get(source, "range_colors").(php.List)
		if len(colours) != 1 {
			t.Errorf("%s lost its colours", kind)
		}
	}
}

func TestAFollowingSourceStoresNoRangesOfItsOwn(t *testing.T) {
	source := checkedSource(t, "status", "number", `,"follow_thresholds":true,"thresholds":[{"value":5,"label":"Warm","color":"#f59e0b"}]`)
	stored, _ := php.ObjectOf(get(source, "thresholds"))
	if stored != nil && len(stored.Keys) != 0 {
		t.Errorf("own ranges were stored: %d", len(stored.Keys))
	}
}

func TestPanelsWithoutRangesDropBothKeys(t *testing.T) {
	for kind, dataType := range map[string]string{"location": "number", "device_health": "number", "text": "number"} {
		source := checkedSource(t, kind, dataType, `,"follow_thresholds":true,"range_colors":[{"key":"r1","color":"#22c55e"}]`)
		if _, kept := source.Get("follow_thresholds"); kept {
			t.Errorf("%s kept follow_thresholds", kind)
		}
		if _, kept := source.Get("range_colors"); kept {
			t.Errorf("%s kept range_colors", kind)
		}
	}
}

// "Own colours only" is the absent key, so a dashboard saved before this never gains one.
func TestASourceThatDoesNotFollowHasNeitherKey(t *testing.T) {
	source := checkedSource(t, "status", "number", `,"follow_thresholds":false,"range_colors":{"critical":"#ef4444"}`)
	for _, key := range []string{"follow_thresholds", "range_colors"} {
		if _, kept := source.Get(key); kept {
			t.Errorf("kept %s", key)
		}
	}
}
