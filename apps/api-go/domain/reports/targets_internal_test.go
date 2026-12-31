package reports

import (
	"slices"
	"strings"
	"testing"

	"app/domain/devices"
)

func TestATargetIsMetOrMissedByWhatIsWritten(t *testing.T) {
	for _, one := range []struct {
		figure, better string
		target, value  float64
		want           string
		met            bool
	}{
		{"total", "lower", 1000, 900, "100 kWh under target", true},
		{"total", "lower", 1000, 1100, "100 kWh over target", false},
		{"total", "higher", 1000, 1100, "100 kWh over target", true},
		{"total", "higher", 1000, 900, "100 kWh under target", false},
		// What a reader sees is equal, so it is met.
		{"total", "lower", 1000, 1000.2, "On target", true},
		{"time_above", "lower", 3600, 7800, "1 h 10 min over target", false},
		{"times_above", "lower", 5, 7, "2 over target", false},
		{"share:time_in:true", "higher", 80, 75.5, "4.5 points under target", false},
	} {
		target := &Target{Figure: one.figure, Value: &one.target, Better: one.better}
		shown := target.against(one.value, scaleOf(one.figure, "kWh", &one.value, &one.target), true)
		if shown.DifferenceText != one.want || shown.Met == nil || *shown.Met != one.met {
			t.Errorf("%s of %v against %v is %q, met %v", one.figure, one.value, one.target, shown.DifferenceText, *shown.Met)
		}
		if thin := target.against(one.value, scaleOf(one.figure, "kWh", &one.value), false); thin.Met != nil {
			t.Errorf("%s is judged from too few readings", one.figure)
		}
	}
}

func TestATargetForAnotherLengthOfPeriodIsAskedForAgain(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", nil), energyOf("per_day", nil)))
	d.answer = steadyMeters(t)
	d.definition.Targets = []Target{{Measure: "energy", Figure: "total", Value: new(1000.0), Better: "lower", For: "week"},
		{Measure: "energy", Figure: "per_day", Value: new(140.0), Better: "lower", For: "week"}}
	c, content := d.write()
	shown := pageOf(t, content, "one").Figures
	if shown[0].Target != nil {
		t.Errorf("the week's target is used for a month: %+v", shown[0].Target)
	}
	// Which way is better does not depend on the length.
	same(t, "the verdict", said(shown[0].Verdict), "better")
	same(t, "a day's target", shown[1].Target.DifferenceText, "10 kWh over target")
	_, warnings, _ := c.remarks(content, &calculationRow{Status: calculationReady}, d.now)
	if len(warnings) != 1 || warnings[0].Code != "target_for_other_period" || warnings[0].Message != "The targets of Energy are for a week. Set them for a month." {
		t.Errorf("the warnings are %+v", warnings)
	}
}

func TestADailyTrendShowsTheTargetForADay(t *testing.T) {
	trend := func(bucket string, series ...any) map[string]any {
		return map[string]any{"id": "days", "component": "trend", "measure": "energy", "bucket": bucket, "series": series}
	}
	d := newDesk(t, trend("1d", map[string]any{"group": "g1"}))
	d.answer = steadyMeters(t)
	d.definition.Targets = []Target{{Measure: "energy", Figure: "total", Group: new("g1"), Value: new(3100.0), Better: "lower", For: "month"}}
	shown := d.page("days").Trend
	if len(shown.Lines) != 1 || shown.Lines[0].Label != "Target, 103.3 kWh a day" || shown.Lines[0].Value != 103.33 {
		t.Errorf("the lines are %+v", shown.Lines)
	}
	if shown.Axis.Lowest != 0 || shown.Axis.Highest < 103.33 {
		t.Errorf("the axis is %+v", shown.Axis)
	}
	// Two groups have two targets, and one line would be of neither.
	d = newDesk(t, trend("1d", map[string]any{"group": "g1"}, map[string]any{"group": "g2"}))
	d.answer = steadyMeters(t)
	d.definition.Targets = []Target{{Measure: "energy", Figure: "total", Group: new("g1"), Value: new(3100.0), Better: "lower", For: "month"}}
	if shown := d.page("days").Trend; len(shown.Lines) != 0 || len(shown.Series) != 2 {
		t.Errorf("two groups have %+v", shown.Lines)
	}
}

func TestBetterIsWhatTheAuthorSaid(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", nil))).definition
	if better := d.better("energy", "total", nil); better != "" {
		t.Errorf("nobody said, and %s is better", better)
	}
	d.Targets = []Target{{Measure: "energy", Figure: "total", Group: new("g1"), Better: "lower", For: "month"}}
	for _, of := range []*Of{nil, {Group: new("g1")}, {Group: new("g2")}, {Device: new(lineOne)}} {
		if better := d.better("energy", "total", of); better != "lower" {
			t.Errorf("for %+v %q is better", of, better)
		}
	}
	d.Targets = append(d.Targets, Target{Measure: "energy", Figure: "total", Group: new("g2"), Better: "higher", For: "month"})
	if better := d.better("energy", "total", nil); better != "" {
		t.Errorf("the groups disagree, and %s is better for all", better)
	}
	if better := d.better("energy", "cost", nil); better != "" {
		t.Errorf("nobody said it of the cost, and %s is better", better)
	}
}

func TestAnAxisHoldsItsValuesInRoundSteps(t *testing.T) {
	for _, one := range []struct {
		fromZero bool
		values   []float64
		want     []float64
	}{
		{true, []float64{541, 763}, []float64{0, 200, 400, 600, 800}},
		{false, []float64{-21.3, -17.2}, []float64{-22, -21, -20, -19, -18, -17}},
		{true, []float64{0.3}, []float64{0, 0.1, 0.2, 0.3}},
		{true, nil, []float64{0, 0.2, 0.4, 0.6, 0.8, 1}},
		{false, []float64{4, 4}, []float64{3, 3.5, 4, 4.5, 5}},
	} {
		if axis := axisOf(one.fromZero, one.values...); !slices.Equal(axis.Steps, one.want) {
			t.Errorf("%v has the steps %v, not %v", one.values, axis.Steps, one.want)
		}
	}
	if axis := timeAxisOf(7800); axis.Highest != 9000 || axis.Steps[1] != 1800 {
		t.Errorf("2 h 10 min has the axis %+v", axis)
	}
}

func TestValuesAreWrittenForPeople(t *testing.T) {
	for want, got := range map[string]string{
		"138,800": number(138800.4, 0), "−18.5": number(-18.5, 1), "0": number(-0.2, 0), "1,234,567": number(1234567, 0),
		"6.2% less than October":       scaleOf("total", "kWh", new(148000.0)).difference(138800, 148000, "October"),
		"8 fewer than October":         scaleOf("times_above", "").difference(14, 22, "October"),
		"3 h 20 min less than October": scaleOf("time_above", "").difference(7800, 19800, "October"),
		"2.1 points more than October": scaleOf("share:time_above", "").difference(12.1, 10, "October"),
		"+13.2%":                       scaleOf("total", "kWh", new(18900.0)).change(18900, 16700),
		"At 0.2075 EUR for each kWh":   priceText(&Price{0.2075, "EUR", ""}, "kWh"),
		"energy":                       lowered("Energy"), "CO2 level": lowered("CO2 level"),
	} {
		same(t, "a value", got, want)
	}
}

// The platform's words say more or less, and better only with the author's word for it.
func TestTheMessagesAndTheSummary(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", nil)),
		map[string]any{"id": "two", "component": "comparison", "rows": "groups", "columns": []any{map[string]any{"measure": "energy", "figure": "total"}}},
		map[string]any{"id": "three", "component": "comparison", "draw": "doughnut", "rows": "devices", "columns": []any{map[string]any{"measure": "energy", "figure": "total"}}},
		map[string]any{"id": "days", "component": "trend", "measure": "energy"},
		map[string]any{"id": "alerts", "component": "alerts"},
		map[string]any{"id": "next", "component": "actions"})
	d.answer = steadyMeters(t)
	c, content := d.write()
	if pageOf(t, content, "alerts").Message != nil || content.Pages[0].Body != nil {
		t.Error("there is a message about alerts that are not read")
	}
	d.alerts = &alertsRead{Current: []alertSet{{Devices: []string{lineOne}, Count: 14, Muted: 2}}, Compared: []alertSet{{Devices: []string{lineOne, lineTwo}, Count: 22}}}
	d.texts = Texts{"next": {Actions: []Action{{ID: "a", What: "Repair", State: "open"}, {ID: "b", What: "Ask", State: "done"}}, Decision: new("Buy a dryer.")}}
	c, content = d.write()
	for page, want := range map[string]string{
		"one":    "Energy was 4,500 kWh, 9.3% less than October",
		"two":    "Energy was highest at Line 1, with 3,000 kWh",
		"three":  "Line 1 has 66.7% of energy",
		"days":   "Energy was highest on 1 November, with 150 kWh",
		"alerts": "14 alerts, 8 fewer than in October",
		"next":   "1 open action, and one decision to make",
		"about":  "2 devices stand behind these pages",
	} {
		message := pageOf(t, content, page).Message
		if message == nil || message.Text != want || message.By != "platform" {
			t.Errorf("the message of %s is %+v, not %q", page, message, want)
		}
	}
	same(t, "the summary", content.Pages[0].Body.Text, "This report covers 2 devices in November 2026, compared with October, which is 1 day longer. Energy was 4,500 kWh, 9.3% less than October. "+
		"14 alerts were raised, 8 fewer than in October.")
	if strings.Contains(content.Pages[0].Body.Text, "better") {
		t.Error("the platform calls it better")
	}
	if !slices.ContainsFunc(c.noted, func(note Note) bool { return note.Code == noteMuted }) {
		t.Errorf("the notes are %v", c.noted)
	}

	// The author's words stand instead.
	d.texts["one"] = PageTexts{Message: &Text{Text: "We saved", By: "person"}, Body: &Text{Text: "All of it.", By: "person"}}
	_, content = d.write()
	if page := content.Pages[0]; page.Message.Text != "We saved" || page.Body.Text != "All of it." || page.Body.By != "person" {
		t.Errorf("the author's page is %+v", page)
	}

	d.definition.Targets = []Target{{Measure: "energy", Figure: "total", Group: new("g1"), Value: new(2000.0), Better: "lower", For: "month"},
		{Measure: "energy", Figure: "total", Group: new("g2"), Value: new(2000.0), Better: "lower", For: "month"}}
	same(t, "the missed target", d.page("two").Message.Text, "Energy: Line 1 missed the target")
	d.texts = Texts{}
	_, content = d.write()
	if !strings.Contains(content.Pages[0].Body.Text, "9.3% less than October, which is better.") {
		t.Errorf("the summary is %s", content.Pages[0].Body.Text)
	}
}

func TestAQuestionKeepsADraftFromBeingIssued(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", nil)), map[string]any{"id": "words", "component": "text"})
	d.answer = steadyMeters(t)
	d.texts = Texts{"one": {Body: &Text{Text: "It rose by 17.3%. [[Why?]]", By: "agent"}}}
	c, content := d.write()
	blocks, warnings, _ := c.remarks(content, &calculationRow{Status: calculationReady}, d.now)
	var codes []string
	for _, one := range slices.Concat(blocks, warnings) {
		codes = append(codes, one.Code)
	}
	if !slices.Equal(codes, []string{"open_question", "unconfirmed_number", "empty_page"}) {
		t.Errorf("the remarks are %v", codes)
	}
	if blocks, _, _ := c.remarks(content, nil, d.now); blocks[0].Code != "figures_changed" {
		t.Errorf("without a calculation the blocks are %+v", blocks)
	}
	if devices.LowCoverage != 90 {
		t.Error("the limit of low coverage is no longer the comparison's")
	}
}
