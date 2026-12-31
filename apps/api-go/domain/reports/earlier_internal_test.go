package reports

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"app/domain/devices"
)

// issuedDesk writes November with October's readings gone for some devices, beside the answers
// an issued October kept.
func issuedDesk(t *testing.T, d *desk, gone []string, change func(kept *keptAnswers)) (*composer, *Content) {
	t.Helper()
	d.period = "2026-10-01"
	october, _ := d.write()
	raw, err := json.Marshal(october.kept())
	if err != nil {
		t.Fatal(err)
	}
	kept := keptAnswers{}
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(&kept)
	}
	d.period = "2026-11-01"
	c, _ := d.write()
	missing := []string{}
	for key, answer := range c.answers {
		if answer.From.Equal(c.at.beforeFrom) && slices.Contains(gone, answer.DeviceUUID) {
			c.answers[key] = &devices.PeriodReading{DeviceUUID: answer.DeviceUUID, Device: answer.Device, Reading: answer.Reading, Kind: answer.Kind, OwnTimezone: answer.OwnTimezone, From: answer.From, Until: answer.Until,
				StartedAt: answer.From, Problem: &devices.ReadingProblem{Code: devices.ProblemNotKept, Message: "The readings are no longer kept for this period."}}
			missing = append(missing, key)
		}
	}
	if len(missing) == 0 {
		t.Fatal("nothing is gone")
	}
	earlier := &earlierEdition{UUID: "00000000-0000-4000-8000-0000000000ed", IssuedAt: time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)}
	if kept.CalculationVersion == calculationVersion {
		earlier.answers = kept.Answers
	}
	c.asked, c.noted = nil, nil
	c.without(missing, earlier)

	return c, c.compose()
}

func noted(content *Content) string {
	raw, _ := json.Marshal(content)

	return string(raw)
}

func TestOctoberComesFromItsEditionWhenItsReadingsAreGone(t *testing.T) {
	made := func() *desk {
		d := newDesk(t, figuresOn(energyOf("total", nil), energyOf("total", map[string]any{"device": lineTwo})))
		d.answer = steadyMeters(t)

		return d
	}
	_, content := issuedDesk(t, made(), []string{lineOne, lineTwo}, nil)
	shown := pageOf(t, content, "one").Figures
	same(t, "October's total", said(shown[0].ComparedText), "4,960 kWh in October")
	if !slices.Contains(shown[0].Marks, markFromEdition) || said(shown[0].FromEdition) != "00000000-0000-4000-8000-0000000000ed" {
		t.Errorf("the total is not marked: %+v", shown[0])
	}
	if !strings.Contains(noted(content), "are from the edition issued on 3 November 2026") {
		t.Errorf("no note says where October comes from")
	}
	// Only the figures that use the gone readings are marked.
	_, content = issuedDesk(t, made(), []string{lineOne}, nil)
	shown = pageOf(t, content, "one").Figures
	if !slices.Contains(shown[0].Marks, markFromEdition) || slices.Contains(shown[1].Marks, markFromEdition) || shown[1].FromEdition != nil {
		t.Errorf("the marks are %v and %v", shown[0].Marks, shown[1].Marks)
	}
	// Worked out in another way, or never asked: no comparison, and the reason.
	for name, change := range map[string]func(kept *keptAnswers){
		"another calculation": func(kept *keptAnswers) { kept.CalculationVersion++ },
		"another question":    func(kept *keptAnswers) { kept.Answers = map[string]*devices.PeriodReading{} },
	} {
		_, content = issuedDesk(t, made(), []string{lineOne, lineTwo}, change)
		one := pageOf(t, content, "one").Figures[0]
		if one.Value == nil || one.ComparedValue != nil || said(one.ComparedText) != "Not compared with October" || !strings.Contains(noted(content), "another reading, limit, time zone or calculation") {
			t.Errorf("with %s the total is %+v", name, one)
		}
	}
}

// What an edition keeps is about its own period, and without the points of its lines.
func TestAnEditionKeepsWhatItsFiguresWereMadeFrom(t *testing.T) {
	d := newDesk(t, figuresOn(energyOf("total", nil)), map[string]any{"id": "days", "component": "trend", "measure": "energy"})
	d.answer = steadyMeters(t)
	c, _ := d.write()
	kept := c.kept()
	if kept.CalculationVersion != calculationVersion || len(kept.Answers) == 0 {
		t.Fatalf("it keeps %+v", kept)
	}
	for key, answer := range kept.Answers {
		if !answer.From.Equal(c.at.from) || len(answer.Points) > 0 || len(answer.Spans) > 0 {
			t.Errorf("it keeps %s", key)
		}
	}
	if raw, _ := json.Marshal(kept); len(raw) > 20_000 {
		t.Errorf("two meters need %d bytes", len(raw))
	}
}
