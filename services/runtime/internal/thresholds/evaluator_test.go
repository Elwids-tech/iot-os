package thresholds_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/contracts/contractstest"
	"github.com/Elwids-tech/iot-os/services/runtime/internal/thresholds"
)

type caseThresholds struct {
	Kind       string                `json:"kind"`
	Definition thresholds.Definition `json:"definition"`
}

func (c *caseThresholds) rule(t *testing.T) thresholds.Rule {
	t.Helper()
	if c == nil {
		return thresholds.Rule{}
	}
	rule, err := thresholds.Compile(thresholds.Parameter{Kind: c.Kind, Definition: c.Definition})
	if err != nil {
		t.Fatal(err)
	}
	return rule
}

type caseStep struct {
	At         int             `json:"at"`
	Value      any             `json:"value"`
	Quality    string          `json:"quality"`
	Historical bool            `json:"historical"`
	Tick       bool            `json:"tick"`
	Thresholds json.RawMessage `json:"thresholds"` // set when thresholds are saved, null when removed
}

type caseChange struct {
	At         int    `json:"at"`
	Condition  string `json:"condition"`
	Transition string `json:"transition"`
	Level      string `json:"level"`
	Episode    int64  `json:"episode"`
	Sequence   int    `json:"sequence"`
	Value      any    `json:"value"`
	Reason     string `json:"reason,omitempty"`
}

// The cases of contracts/thresholds/v1 are how readings are judged, live and in the
// preview (spec 048, contracts/evaluation.md).
func TestSharedCases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(contractstest.Root(t), "thresholds", "v1", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Description string          `json:"description"`
		Window      int             `json:"window_seconds"`
		Thresholds  *caseThresholds `json:"thresholds"`
		Steps       []caseStep      `json:"steps"`
		Transitions []caseChange    `json:"transitions"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("no cases")
	}
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	for _, one := range cases {
		t.Run(one.Description, func(t *testing.T) {
			window := time.Duration(one.Window) * time.Second
			rule := one.Thresholds.rule(t)
			tracks := map[string]*thresholds.Track{}
			track := func(rule thresholds.Rule) {
				for _, condition := range rule.Conditions() {
					if tracks[condition] == nil {
						tracks[condition] = &thresholds.Track{Condition: condition}
					}
				}
			}
			track(rule)
			got := []caseChange{}
			for _, step := range one.Steps {
				at := start.Add(time.Duration(step.At) * time.Second)
				var saved *thresholds.Rule
				if step.Thresholds != nil {
					var next *caseThresholds
					if err := json.Unmarshal(step.Thresholds, &next); err != nil {
						t.Fatal(err)
					}
					compiled := next.rule(t)
					saved = &compiled
				}
				changed := saved != nil && !reflect.DeepEqual(rule, *saved)
				if changed {
					rule = *saved
					track(rule)
				}
				for _, condition := range []string{thresholds.Above, thresholds.Below, thresholds.Value} {
					state := tracks[condition]
					if state == nil {
						continue
					}
					var changes []thresholds.Transition
					switch {
					case changed:
						changes = state.Change(rule, at, window)
					case saved != nil:
					case step.Tick:
						changes = state.Advance(rule, at, window)
					default:
						quality := step.Quality
						if quality == "" {
							quality = "good"
						}
						changes = state.Read(rule, thresholds.Reading{Value: step.Value, At: at, Quality: quality, Historical: step.Historical}, window)
					}
					for _, change := range changes {
						got = append(got, caseChange{At: int(change.At.Sub(start) / time.Second), Condition: change.Condition, Transition: change.Type,
							Level: change.Level.String(), Episode: change.Episode, Sequence: change.Sequence, Value: change.Value, Reason: change.Reason})
					}
				}
			}
			if !reflect.DeepEqual(got, one.Transitions) && (len(got) > 0 || len(one.Transitions) > 0) {
				have, _ := json.Marshal(got)
				want, _ := json.Marshal(one.Transitions)
				t.Errorf("transitions\n have %s\n want %s", have, want)
			}
		})
	}
}

// A timer that is running says when it will complete, and only while the reading that
// started it is still current.
func TestDue(t *testing.T) {
	five := 5.0
	rule, err := thresholds.Compile(thresholds.Parameter{Kind: thresholds.KindNumeric, Definition: thresholds.Definition{HoldSeconds: 60, Ranges: []thresholds.Range{
		{Key: "r1", Level: thresholds.Normal}, {Key: "r2", From: &five, Level: thresholds.Warning, Alert: true},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	track := thresholds.Track{Condition: thresholds.Above}
	track.Read(rule, thresholds.Reading{Value: 6.0, At: now, Quality: "good"}, 2*time.Minute)
	if due := track.Due(rule, 2*time.Minute); !due.Equal(now.Add(time.Minute)) {
		t.Errorf("due %s", due)
	}
	if due := track.Due(rule, 30*time.Second); !due.IsZero() {
		t.Errorf("due %s though the reading is only current for 30 seconds", due)
	}
	track.Advance(rule, now.Add(time.Minute), 2*time.Minute)
	if due := track.Due(rule, 2*time.Minute); !due.IsZero() {
		t.Errorf("due %s with nothing left to complete", due)
	}
}

func TestCompileRefuses(t *testing.T) {
	five := 5.0
	for name, parameter := range map[string]thresholds.Parameter{
		"no normal range": {Kind: thresholds.KindNumeric, Definition: thresholds.Definition{Ranges: []thresholds.Range{{Level: thresholds.Warning, Alert: true}, {From: &five, Level: thresholds.Critical, Alert: true}}}},
		"out of order":    {Kind: thresholds.KindNumeric, Definition: thresholds.Definition{Ranges: []thresholds.Range{{From: &five}, {}}}},
		"a counter":       {Kind: "counter"},
	} {
		if _, err := thresholds.Compile(parameter); err == nil {
			t.Errorf("%s compiled", name)
		}
	}
}
