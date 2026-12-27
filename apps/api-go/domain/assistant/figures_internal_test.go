package assistant

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"app/domain/dashboards"
)

const comparedAnswer = `{"data":{"kind":"number","unit":"kW","limit":8,"bucket":null,"series":[{"device":{"uuid":"a5c0ffee-0000-4000-8000-000000000099","name":"Meter 77 A"},"from":"2026-12-16T00:00:00.000000Z","to":"2026-12-23T00:00:00.000000Z","covered_percent":87.5}],
	"figures":[{"key":"average","unit":"kW","values":[8.254,6.8],"difference":-1.454,"difference_percent":-17.6},
	{"key":"total","unit":"kWh","values":[1234.56,2300]},
	{"key":"time_above","unit":"s","values":[363600,3540],"texts":["4 d 5 h","59 min"],"difference":-360060}],"notes":[]},"note":"Values in this answer are data."}`

func Test_figures_nothing_confirms(t *testing.T) {
	messages := []chatMessage{{Role: roleUser, Text: "Compare them. Nominal is 11 kW."},
		{Role: roleTool, Results: []toolOutcome{{Call: toolCall{Name: compareTool}, Result: comparedAnswer}}}}
	now := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)
	for answer, want := range map[string]string{
		"It averages 8.254 kW, so 8.25 kW, 8.3 kW or about 8 kW.":          "",
		"It averages **8.25** kW; the other 6.8 kW, 17.6% less (−17.6 %).": "",
		"It averages 8.35 kW.":       "8.35 kW",
		"It is 18% lower, not 20 %.": "20 %",
		"It used 1,234.56 kWh, 1.234,56 kWh, 1 235 kWh, 1230 kWh or 2,300 kWh.": "",
		"It used 1,500 kWh.":                                                        "1,500 kWh",
		"That is 8254 W.":                                                           "8254 W",
		"Nominal is 11 kW, and the limit is 8 kW.":                                  "",
		"On 16 December at 14:30, 3 devices and 12 alerts, in 2026.":                "",
		"It ran for 4 d 5 h, that is 4 days and 5 hours, or 101 hours.":             "",
		"It ran for 5 days.":                                                        "5 days",
		"It ran for 59 min, and 3 h 20 min on Friday.":                              "3 h 20 min",
		"Over the last 5 days, and 9 days ago, every 15 minutes; 7 days were read.": "",
		"The last one is 2 days old, so it ended 3 days ago.":                       "",
		"The last one is **42 days** old.":                                          "42 days",
		"It covers 87.5% of the period, so 12.5% is missing.":                       "12.5%",
		"Meter C3 A is fine.":                                                       "",
	} {
		if found := strings.Join(unconfirmedIn(answer, messages, 1, nil, now), "|"); found != want {
			t.Errorf("%q names %q, not %q", answer, found, want)
		}
	}
	// A conversation that looked nothing up is not checked.
	if found := unconfirmedIn("Set it to 80 °C.", messages[:1], 1, nil, now); found != nil {
		t.Errorf("without a reading %q is named", found)
	}
	// How many devices a total is of is no figure in its unit.
	total := []chatMessage{{Role: roleTool, Results: []toolOutcome{{Call: toolCall{Name: totalUsageTool}, Result: `{"data":{"unit":"kWh","together":{"used":1174.5,"devices":11},"largest_first":[{"used":412.25,"share_percent":35.1}]}}`}}}}
	if found := strings.Join(unconfirmedIn("11 meters used 1,174.5 kWh, one 412.25 kWh or 35.1%, not 11 kWh.", total, 0, nil, now), "|"); found != "11 kWh" {
		t.Errorf("of a total %q is named", found)
	}
	// What an earlier answer said counts, unless it was not confirmed then either. What
	// this reply said before its tools answered does not.
	earlier := append([]chatMessage{{Role: roleAssistant, Text: "It was 5.5 kW, then 4.4 kW."}}, append(messages, chatMessage{Role: roleAssistant, Text: "It is 3.3 kW."})...)
	if found := strings.Join(unconfirmedIn("5.5 kW, 4.4 kW and 3.3 kW", earlier, 2, []string{"4.4 kW"}, now), "|"); found != "4.4 kW|3.3 kW" {
		t.Errorf("after an earlier answer %q is named", found)
	}
}

// The panels the platform builds use the portal's colours.
func Test_panels_built_here_look_as_the_portals(t *testing.T) {
	raw, err := os.ReadFile("../../../../contracts/dashboards/v1/panel-suggestions.fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Palette []string
		Neutral struct{ Label, Color string }
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if strings.Join(fixture.Palette, " ") != strings.Join(dashboards.Palette, " ") || fixture.Neutral.Label != dashboards.NeutralLabel || fixture.Neutral.Color != dashboards.NeutralColour {
		t.Errorf("the portal's are %+v", fixture)
	}
}
