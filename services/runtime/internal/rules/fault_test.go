package rules

import (
	"testing"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/devices"
)

// A suspension is permanent, so only what is wrong with the one execution may cause it,
// never what another build of the runtime would read differently.
func TestOnlyAnExecutionsOwnFaultsAreExecutionFaults(t *testing.T) {
	s := fixture(t)
	for name, test := range map[string]struct {
		change func(*Definition)
		own    bool
	}{
		"definition version": {func(d *Definition) { d.SchemaVersion = "geofence-rule.v2" }, false},
		"evaluator version":  {func(d *Definition) { d.EvaluatorVersion = "geofence.v2" }, false},
		"pipeline":           {func(d *Definition) { d.Pipeline = []string{"something.v2"} }, false},
		"binding version":    {func(d *Definition) { d.Binding.SchemaVersion = "location-binding.v2" }, false},
		"identity":           {func(d *Definition) { d.UUID = "none" }, true},
		"binding":            {func(d *Definition) { d.Binding.MaxAgeSeconds = 0 }, true},
		"policy":             {func(d *Definition) { d.Policy.MaxGapSeconds = 0 }, true},
		"geometry":           {func(d *Definition) { d.Geometry = Polygon{} }, true},
	} {
		d := s.Definition
		test.change(&d)
		if _, err := Compile(d); err == nil || IsExecutionFault(err) != test.own {
			t.Errorf("%s: own %v, got %v", name, test.own, err)
		}
	}

	c := compiled(t, s.Definition)
	at := s.Steps[0].At
	foreign := devices.CommittedTelemetry{SchemaVersion: "telemetry.committed.v2"}
	for name, test := range map[string]struct {
		change func(*State)
		event  *devices.CommittedTelemetry
		own    bool
	}{
		"definition hash": {func(s *State) { s.DefinitionHash = "another-build" }, nil, false},
		"state version":   {func(s *State) { s.SchemaVersion = "geofence-state.v2" }, nil, false},
		"telemetry":       {func(*State) {}, &foreign, false},
		"state":           {func(s *State) { s.Condition = "nowhere" }, nil, true},
	} {
		state := c.Initial()
		test.change(&state)
		if _, err := c.Step(state, test.event, at); err == nil || IsExecutionFault(err) != test.own {
			t.Errorf("%s: own %v, got %v", name, test.own, err)
		}
	}
}
