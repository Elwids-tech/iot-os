package dashboards

import (
	"strings"
	"testing"

	"app/support/php"
)

// What a State history panel keeps of its layout, and what its readings must say, is settled
// when it is saved (spec 051).
func Test_state_board_settings(t *testing.T) {
	const profile = `{"parameters":[{"uuid":"on","label":"Running","data_type":"boolean"},{"uuid":"mode","label":"Mode","data_type":"enum"},
		{"uuid":"phase","label":"Phase","data_type":"enum","display":{"states":[{"value":"wash","tone":"good"},{"value":"dry","tone":"good"},{"value":"idle","tone":"warning"}]}}]}`
	text, configuration, id := profile, "c1", int64(1)
	devices := map[string]boardDevice{"m1": {ID: id, ConfigurationUUID: &configuration, ConfigurationDevice: &id, Profile: &text}}
	settled := func(config string) (string, *refused) {
		t.Helper()
		read, _ := php.Decode([]byte(config))
		object, _ := php.ObjectOf(read)
		sources, _ := php.ObjectOf(get(object, "sources"))
		for _, si := range sources.Keys {
			source, _ := php.ObjectOf(sources.Values[si])
			if problem := checkLabels("w.config.sources."+si, source); problem != nil {
				return "", problem
			}
			sources.Set(si, source)
		}
		problem := checkBoard("w", object, sources, devices)
		object.Set("sources", php.Array(sources))

		return string(php.EncodeCanonical(object)), problem
	}
	source := func(parameter, kind, more string) string {
		return `{"data_type":"` + kind + `","device_uuid":"m1","label":"R","parameter_uuid":"` + parameter + `"` + more + `}`
	}
	on, phase := source("on", "boolean", ""), source("phase", "enum", "")
	for _, one := range []struct{ name, config, want string }{
		{"timelines keep nothing of a board", `{"layout":"timeline","order":"fixed","text_size":"large","period":"today","sources":[` + source("on", "boolean", `,"running_values":[false]`) + `]}`, `{"sources":[` + on + `]}`},
		{"a panel from before stays as it was", `{"columns":2,"sources":[` + on + `]}`, `{"columns":2,"sources":[` + on + `]}`},
		{"what is usual is not stored", `{"layout":"board","order":"attention","text_size":"normal","period":"dashboard","sources":[` + source("on", "boolean", `,"running_values":[true]`) + `]}`, `{"layout":"board","sources":[` + on + `]}`},
		{"what is chosen is", `{"layout":"board","order":"fixed","text_size":"large","period":"7d","sources":[` + source("on", "boolean", `,"running_values":[false]`) + `]}`,
			`{"layout":"board","order":"fixed","period":"7d","sources":[` + source("on", "boolean", `,"running_values":[false]`) + `],"text_size":"large"}`},
		{"a wall has no order and no period", `{"layout":"wall","order":"fixed","period":"7d","sources":[` + on + `]}`, `{"layout":"wall","sources":[` + on + `]}`},
		{"the profile's good states are running", `{"layout":"board","sources":[` + phase + `]}`, `{"layout":"board","sources":[` + phase + `]}`},
		{"names without text are left out", `{"layout":"board","sources":[` + source("on", "boolean", `,"state_labels":[{"value":true,"label":" Open "},{"value":false,"label":" "}]`) + `]}`,
			`{"layout":"board","sources":[` + source("on", "boolean", `,"state_labels":[{"label":"Open","value":true}]`) + `]}`},
	} {
		if got, problem := settled(one.config); problem != nil || got != one.want {
			t.Errorf("%s: %s, not %s (%v)", one.name, got, one.want, problem)
		}
	}
	many := strings.TrimSuffix(strings.Repeat(on+",", MaxBoardReadings+1), ",")
	for _, one := range []struct{ config, field string }{
		{`{"layout":"board","sources":[` + source("mode", "enum", "") + `]}`, "w.config.sources.0.running_values"},
		{`{"layout":"board","sources":[` + source("mode", "enum", `,"running_values":["a","a"]`) + `]}`, "w.config.sources.0.running_values.1"},
		{`{"layout":"board","sources":[` + source("mode", "enum", `,"running_values":[true]`) + `]}`, "w.config.sources.0.running_values.0"},
		{`{"layout":"wall","sources":[` + source("on", "boolean", `,"running_values":["on"]`) + `]}`, "w.config.sources.0.running_values.0"},
		{`{"layout":"wall","sources":[` + source("on", "boolean", `,"running_values":[true,false]`) + `]}`, "w.config.sources.0.running_values"},
		{`{"sources":[` + source("on", "boolean", `,"state_labels":[{"value":"on","label":"Open"}]`) + `]}`, "w.config.sources.0.state_labels.0.value"},
		{`{"layout":"board","period":"12mo","sources":[` + on + `]}`, "w.config.period"},
		{`{"layout":"board","sources":[` + many + `]}`, "w.config.sources"},
	} {
		if _, problem := settled(one.config); problem == nil || problem.field != one.field {
			t.Errorf("%s is refused at %v, not %s", one.config[:min(len(one.config), 90)], problem, one.field)
		}
	}
}
