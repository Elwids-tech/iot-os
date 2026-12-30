package reports

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A starter shows something of every device before it shows more of the ones most alike, and
// what is measured before what is set. Six air handlers and four water meters, as they stood
// in a used database, lost the meters' volume to setpoints and fault flags.
func TestAStarterLeavesNoDeviceOutForOnesMostlyAlike(t *testing.T) {
	var readings []suggested
	makes := map[string]Make{}
	has := func(device, profile, label, kind, unit string, settable bool) {
		readings = append(readings, suggested{Reading: Reading{device, device + "/" + label}, fact: fact{kind: kind, unit: unit, label: label}, settable: settable})
		makes[device] = Make{UUID: profile}
	}
	for i := range 6 {
		device := "air " + strconv.Itoa(i)
		has(device, "air", "Pressure setpoint", kindNumber, "Pa", true)
		has(device, "air", "Mode", kindState, "", true)
		has(device, "air", "Fan status", kindState, "", false)
		has(device, "air", "Fan fault", kindState, "", false)
		has(device, "air", "Supply temperature", kindNumber, "°C", false)
	}
	for i := range 4 {
		has("meter "+strconv.Itoa(i), "meter", "Flow", kindNumber, "L/min", false)
		has("meter "+strconv.Itoa(i), "meter", "Volume", kindCounter, "L", false)
	}
	names := func(starter string, limits map[Reading]limitOf) string {
		var found []string
		for _, one := range measuresFrom(starter, readings, makes, limits) {
			found = append(found, one.Name+" "+strconv.Itoa(len(one.Readings)))
		}

		return strings.Join(found, ", ")
	}
	for starter, want := range map[string]string{
		forManagement:  "Volume 4, Fan status 6, Supply temperature 6",
		forNobody:      "Volume 4, Fan status 6, Supply temperature 6",
		forMaintenance: "Fan status 6, Flow 4, Fan fault 6",
		forLimits:      "Supply temperature 6, Flow 4, Fan status 6",
	} {
		if got := names(starter, nil); got != want {
			t.Errorf("%s: %s, want %s", starter, got, want)
		}
	}
	if got := names(forLimits, map[Reading]limitOf{{"meter 0", "meter 0/Flow"}: {5, true}}); !strings.HasPrefix(got, "Flow 4, Supply temperature 6") {
		t.Errorf("a limit already set: %s", got)
	}

	// Five more makes: more than three measures, as many as a report may have.
	for _, make := range []string{"a", "b", "c", "d", "e"} {
		has("other "+make, make, "Reading "+make, kindNumber, make, false)
	}
	found := measuresFrom(forManagement, readings, makes, nil)
	if len(found) != maxMeasures || !slices.ContainsFunc(found, func(one foundMeasure) bool { return one.Name == "Volume" }) {
		t.Errorf("with five more makes: %s", names(forManagement, nil))
	}
}
