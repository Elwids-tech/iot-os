package devices

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"app/support/php"
)

// Figures by place, against numbers worked out by hand (spec 046 story 8).

// A plant of three levels: two lines with machines, a cold store, and the offices of another site.
//
//	Riverside            type site
//	  Line 1             type line
//	    Oven             type machine
//	    Press            type machine
//	  Line 2             type line
//	  Cold store         type area
//	Harbour              type site
//	Critical             type group, with Line 2 and Harbour as members
type sample struct {
	*plant
	t      *testing.T
	named  map[string]*place
	energy map[*plantDevice]*placedReading
	items  []*placedReading
}

func newSample(t *testing.T) *sample {
	t.Helper()
	s := &sample{plant: newPlant(), t: t, named: map[string]*place{}, energy: map[*plantDevice]*placedReading{}}
	for i, one := range [][3]string{{"Riverside", "site", ""}, {"Line 1", "line", "Riverside"}, {"Oven", "machine", "Line 1"}, {"Press", "machine", "Line 1"},
		{"Line 2", "line", "Riverside"}, {"Cold store", "area", "Riverside"}, {"Harbour", "site", ""}, {"Critical", "group", ""}} {
		s.stand(int64(i+1), one[0], one[1], one[2])
	}
	s.members[s.named["Critical"].ID] = []int64{s.named["Line 2"].ID, s.named["Harbour"].ID}

	return s
}

func (s *sample) stand(id int64, name, kind, in string) {
	at := &place{ID: id, UUID: "place-" + name, Name: name, Path: strings.ReplaceAll(name, " ", ""), TypeUUID: kind, TypeName: kind}
	if above := s.named[in]; above != nil {
		at.ParentID, at.Path, at.Depth = &above.ID, above.Path+"/"+at.Path, above.Depth+1
	}
	s.named[name] = at
	s.addPlace(at)
}

// device is one at a place, or without.
func (s *sample) device(name, at string, tags ...string) *plantDevice {
	device := &plantDevice{ID: int64(len(s.devices) + 1), UUID: "device-" + name, Name: name, Tags: tags, ProfileUUID: "profile-1", ProfileName: "Meter A", ArtifactID: new(int64(1))}
	if at != "" {
		device.EntityID = &s.named[at].ID
	}
	s.devices = append(s.devices, device)

	return device
}

func used(unit string, kwh float64) *PeriodReading {
	part := &PeriodReading{Kind: kindCounter, Covered: 100, OwnTimezone: "UTC", Unit: &unit, Numbers: &readingSummary{summaryPart: summaryPart{Count: 100, HeldMS: 30 * 86400000}}}
	part.Buckets = []counterBucket{{At: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Increase: kwh}}

	return part
}

func silent() *PeriodReading {
	return &PeriodReading{Kind: kindCounter, OwnTimezone: "UTC", Numbers: &readingSummary{}}
}

// meter is a device with an energy counter that used this much, and before it that much.
func (s *sample) meter(name, at string, now, before *PeriodReading) *placedReading {
	device := s.device(name, at)
	item := &placedReading{device: device, reading: plantReading{UUID: "energy", Name: "Energy", Kind: kindCounter}, at: s.at(device, "energy"), now: now, before: before}
	s.items = append(s.items, item)

	return item
}

func november(by, level string) *groupQuestion {
	from, to := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	return &groupQuestion{by: by, level: level, figure: "total", from: from, to: to, until: to, zone: time.UTC}
}

func (q *groupQuestion) againstOctober() *groupQuestion {
	q.before, q.follows = &struct{ from, to time.Time }{q.from.AddDate(0, -1, 0), q.from}, true

	return q
}

// about is a question about these places and devices, or about everything.
func (s *sample) about(names ...string) *within {
	about := &within{plant: s.plant, covered: map[int64]bool{}}
	for _, name := range names {
		if at := s.named[name]; at != nil {
			about.places = append(about.places, at)
			for id := range s.covers(at.ID) {
				about.covered[id] = true
			}

			continue
		}
		at := slices.IndexFunc(s.devices, func(device *plantDevice) bool { return device.Name == name })
		about.devices = append(about.devices, s.devices[at])
	}

	return about
}

// ask answers a question for the sample's items that are in what is asked about.
func (s *sample) ask(q *groupQuestion, names ...string) *php.Object {
	about := s.about(names...)
	var items []*placedReading
	for _, item := range s.items {
		if about.has(item.device, item.at) {
			copied := *item
			items = append(items, &copied)
		}
	}

	return about.answer(q, items, nil, nil)
}

// groupsIn writes an answer's groups as `Line 1 250, Line 2 100`.
func groupsIn(data *php.Object) string {
	var said []string
	for _, one := range itemsOf(data.Values["groups"]) {
		view := one.(*php.Object)
		name := "others"
		if value, isName := view.Values[view.Keys[0]].(string); isName {
			name = value
		} else if about, isObject := view.Values[view.Keys[0]].(*php.Object); isObject {
			name = about.Values["name"].(string)
		}
		said = append(said, name+" "+php.EncodeFlags(view.Values["value"], false, false))
	}

	return strings.Join(said, ", ")
}

func written(data *php.Object, path ...string) string {
	var value php.Value = data
	for _, key := range path {
		if list, isList := value.(php.List); isList {
			at, _ := strconv.Atoi(key)
			if at >= len(list) {
				return "nothing"
			}
			value = list[at]

			continue
		}
		value = field(value, key)
	}

	return php.EncodeFlags(value, true, true)
}

func is(t *testing.T, what, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s is %s, not %s", what, got, want)
	}
}

func codesIn(data *php.Object) string {
	var codes []string
	for _, note := range itemsOf(data.Values["notes"]) {
		codes = append(codes, note.(*php.Object).Values["code"].(string))
	}

	return strings.Join(codes, " ")
}

// metered is the sample with a meter at each machine and place that is no line.
func meteredSample(t *testing.T) *sample {
	s := newSample(t)
	s.meter("Oven meter", "Oven", used("kWh", 200), used("kWh", 150))
	s.meter("Press meter", "Press", used("kWh", 50), used("kWh", 50))
	s.meter("Line 2 meter", "Line 2", used("kWh", 100), used("kWh", 90))
	s.meter("Store meter", "Cold store", used("kWh", 30), used("kWh", 60))
	s.meter("Harbour meter", "Harbour", used("kWh", 20), used("kWh", 20))

	return s
}

func TestGroupsByPlace(t *testing.T) {
	s := meteredSample(t)
	below := s.ask(november(byPlaces, "").againstOctober(), "Riverside")
	is(t, "the places directly below", groupsIn(below), "Line 1 250, Line 2 100, Cold store 30")
	is(t, "together", written(below, "together", "value")+" of "+written(below, "together", "devices"), "380 of 4")
	is(t, "Line 1's share", written(below, "groups", "0", "share_percent"), "65.8")
	is(t, "Line 1's devices", written(below, "groups", "0", "devices"), "2")
	is(t, "Line 1's difference", written(below, "groups", "0", "difference_in_words"), `"Line 1 used 50 kWh (25%) more than in the period before"`)
	is(t, "the cold store's difference", written(below, "groups", "2", "difference_in_words"), `"Cold store used 30 kWh (50%) less than in the period before"`)
	is(t, "Line 1's part of the change", written(below, "groups", "0", "part_of_change_percent"), "166.7")

	is(t, "a named level", groupsIn(s.ask(november(byPlaces, "machine"), "Riverside")), "Oven 200, Press 50")
	is(t, "what is on no machine", written(s.ask(november(byPlaces, "machine"), "Riverside"), "directly_here", "value"), "130")
	is(t, "the top", groupsIn(s.ask(november(byPlaces, ""))), "Riverside 380, Critical 120, Harbour 20")
	is(t, "the machines of all sites", groupsIn(s.ask(november(byPlaces, "machine"))), "Oven 200, Press 50")
	// The members of a group are what is directly below it.
	is(t, "a group's members", groupsIn(s.ask(november(byPlaces, ""), "Critical")), "Line 2 100, Harbour 20")
	is(t, "two places with each other", groupsIn(s.ask(november(byNamed, ""), "Line 1", "Harbour")), "Line 1 250, Harbour 20")
	is(t, "a place and a device", groupsIn(s.ask(november(byNamed, ""), "Line 1", "Store meter")), "Line 1 250, Store meter 30")
}

func TestAreasInsideAreasAreCountedOnce(t *testing.T) {
	s := meteredSample(t)
	s.stand(20, "Freezer", "area", "Cold store")
	s.meter("Freezer meter 1", "Freezer", used("kWh", 5), nil)
	data := s.ask(november(byPlaces, "area"), "Riverside")
	// The store's own meter stands above the freezer's: only the lower one is in the sum.
	is(t, "the areas", groupsIn(data), "Cold store 5")
	is(t, "the notes", codesIn(data), "inside_another")
}

func TestAReadingsOwnPlaceCountsFirst(t *testing.T) {
	s := newSample(t)
	device := s.device("Six channels", "Cold store")
	s.placeReading(device.ID, "channel-1", s.named["Line 1"].ID)
	for i, reading := range []string{"channel-1", "channel-2"} {
		s.items = append(s.items, &placedReading{device: device, reading: plantReading{UUID: reading, Name: reading, Kind: kindCounter}, at: s.at(device, reading), now: used("kWh", float64(10*(i+1)))})
	}
	is(t, "each channel at its place", groupsIn(s.ask(november(byPlaces, ""), "Riverside")), "Cold store 20, Line 1 10")
	is(t, "the one place", groupsIn(s.ask(november(byDevices, ""), "Line 1")), "Six channels 10")
}

func TestADeviceInTwoGroupsIsNamedAndNotSummed(t *testing.T) {
	s := meteredSample(t)
	data := s.ask(november(byNamed, ""), "Riverside", "Line 1")
	is(t, "the groups", groupsIn(data), "Riverside 380, Line 1 250")
	is(t, "together", written(data, "together"), "null")
	is(t, "the devices in both", written(data, "in_two_groups", "names"), `["Oven meter","Press meter"]`)
	is(t, "the share", written(data, "groups", "0", "share_percent"), "null")
	is(t, "the notes", codesIn(data), "in_two_groups")
}

func TestGroupsByProfileTagAndDevice(t *testing.T) {
	s := meteredSample(t)
	s.devices[1].ProfileUUID, s.devices[1].ProfileName = "profile-2", "Meter B"
	s.devices[0].Tags, s.devices[1].Tags, s.devices[2].Tags = []string{"production"}, []string{"production", "night"}, []string{"night"}
	is(t, "by profile", groupsIn(s.ask(november(byProfiles, ""), "Riverside")), "Meter A 330, Meter B 50")
	is(t, "by device", groupsIn(s.ask(november(byDevices, ""), "Riverside")), "Oven meter 200, Line 2 meter 100, Press meter 50, Store meter 30")
	tagged := s.ask(november(byTags, ""), "Riverside")
	is(t, "by tag", groupsIn(tagged), "production 250, night 150")
	is(t, "without a tag", written(tagged, "without_a_tag", "value"), "30")
	is(t, "with two tags", written(tagged, "in_two_groups", "names"), `["Press meter"]`)
}

func TestMoreThanThirtyGroups(t *testing.T) {
	s := newSample(t)
	for i := range 35 {
		s.meter("M"+strconv.Itoa(i+1), "Line 1", used("kWh", float64(i+1)), nil)
	}
	data := s.ask(november(byDevices, ""), "Line 1")
	groups := itemsOf(data.Values["groups"])
	if len(groups) != maxGroupsShown+1 {
		t.Fatalf("%d groups", len(groups))
	}
	is(t, "the first", written(data, "groups", "0", "value"), "35")
	// 1 + 2 + 3 + 4 + 5.
	is(t, "the rest", written(data, "groups", "30", "others")+" with "+written(data, "groups", "30", "value"), "5 with 15")
	is(t, "together", written(data, "together", "value"), "630")
}

func TestAMainMeterStandsApart(t *testing.T) {
	s := meteredSample(t)
	main := s.meter("Main incomer", "Riverside", used("kWh", 400), used("kWh", 360))
	data := s.ask(november(byPlaces, "").againstOctober(), "Riverside")
	is(t, "the groups", groupsIn(data), "Line 1 250, Line 2 100, Cold store 30")
	is(t, "together", written(data, "together", "value"), "380")
	is(t, "the main meter", written(data, "above_others"), `[{"devices":[{"uuid":"device-Main incomer","name":"Main incomer"}],"place":"Riverside","value":400,"measured_below":380,"meters_below":4,"difference":20,"compared":360}]`)
	is(t, "directly here", written(data, "directly_here"), "null")

	// The person says that it belongs to the sum.
	asked := november(byPlaces, "")
	asked.together = []string{main.device.UUID}
	data = s.ask(asked, "Riverside")
	is(t, "counted together", written(data, "together", "value"), "780")
	is(t, "directly here", written(data, "directly_here", "value"), "400")
	is(t, "apart", written(data, "above_others"), "null")

	// Two that supply the plant stand apart together.
	s.meter("Second incomer", "Riverside", used("kWh", 15), used("kWh", 0))
	data = s.ask(november(byPlaces, ""), "Riverside")
	is(t, "two of them", written(data, "above_others", "0", "value")+" "+written(data, "above_others", "0", "difference"), "415 35")

	// Named, it is a group, and nothing is added up over it.
	data = s.ask(november(byNamed, ""), "Main incomer", "Line 1")
	is(t, "named", groupsIn(data), "Main incomer 400, Line 1 250")
	is(t, "together", written(data, "together"), "null")
	is(t, "the notes", codesIn(data), "main_meter_named")
}

func TestTwoLevelsOfMeters(t *testing.T) {
	s := meteredSample(t)
	s.meter("Main incomer", "Riverside", used("kWh", 420), nil)
	s.meter("Line 1 main", "Line 1", used("kWh", 270), nil)
	data := s.ask(november(byPlaces, ""), "Riverside")
	is(t, "the groups", groupsIn(data), "Line 1 250, Line 2 100, Cold store 30")
	// The incomer against the line's main, Line 2 and the store: 270 + 100 + 30, and not the machines again.
	is(t, "the incomer", written(data, "above_others", "0", "measured_below")+" "+written(data, "above_others", "0", "difference"), "400 20")
	is(t, "the line's main", written(data, "above_others", "1", "measured_below")+" "+written(data, "above_others", "1", "difference"), "250 20")
}

// A machine at the line itself, beside cells with meters of their own, is no main meter: it
// measured less than they did. It does not hide them from the plant's meter either.
func TestAMachineAboveOtherMetersIsInTheSum(t *testing.T) {
	s := meteredSample(t)
	s.meter("Main incomer", "Riverside", used("kWh", 420), nil)
	saw := s.meter("Saw", "Line 1", used("kWh", 20), nil)
	data := s.ask(november(byPlaces, ""), "Riverside")
	is(t, "the groups", groupsIn(data), "Line 1 270, Line 2 100, Cold store 30")
	is(t, "together", written(data, "together", "value"), "400")
	is(t, "the incomer", written(data, "above_others", "0", "measured_below")+" "+written(data, "above_others", "0", "difference"), "400 20")
	is(t, "no other", written(data, "above_others", "1"), "nothing")
	is(t, "the notes", codesIn(data), "not_a_main_meter")

	// A main meter that was silent for most of the month measured little, and is still one.
	broken := used("kWh", 90)
	broken.Covered = 33
	saw.now = broken
	data = s.ask(november(byPlaces, ""), "Riverside")
	is(t, "a line's broken meter", groupsIn(data), "Line 1 250, Line 2 100, Cold store 30")
}

func TestASilentMainMeterDoesNotCountTwiceBefore(t *testing.T) {
	s := meteredSample(t)
	s.meter("Main incomer", "Riverside", silent(), used("kWh", 360))
	data := s.ask(november(byPlaces, "").againstOctober(), "Riverside")
	is(t, "together before", written(data, "together", "compared"), "350")
	is(t, "the main meter", written(data, "above_others", "0", "value"), "null")
}

func TestWhatIsNotInIt(t *testing.T) {
	s := newSample(t)
	s.meter("A", "Line 1", used("kWh", 10), used("kWh", 10))
	s.meter("B", "Line 1", used("kWh", 20), silent())
	s.meter("C", "Line 1", silent(), used("kWh", 40))
	s.meter("D", "Line 1", used("m³", 7), nil)
	gone := &PeriodReading{Kind: kindCounter, Problem: &ReadingProblem{ProblemNotKept, "The readings of E are no longer kept for this period."}}
	s.meter("E", "Line 1", gone, nil)
	s.device("F", "Line 1")
	about := s.about("Line 1")
	q := november(byPlaces, "").againstOctober()
	q.by = byNamed
	data := about.answer(q, s.items, []leftOut{{device: s.devices[5], why: whyNoFitting}}, nil)
	is(t, "the figure", written(data, "groups", "0", "value")+" of "+written(data, "groups", "0", "devices"), "30 of 2")
	// As in a report, the period before has what is silent now.
	is(t, "the figure before", written(data, "groups", "0", "compared"), "50")
	is(t, "what is covered", written(data, "groups", "0", "covered_percent"), "66.7")
	is(t, "what is not in it", written(data, "not_in_it"), `[{"why":"not_kept","devices":1,"names":["E"],"first":"The readings of E are no longer kept for this period."},`+
		`{"why":"no_readings","devices":1,"names":["C"]},`+
		`{"why":"other_unit","devices":1,"names":["D"],"first":"Energy is in m³, and the figures are in kWh."},`+
		`{"why":"no_fitting_reading","devices":1,"names":["F"]}]`)
	is(t, "the notes", codesIn(data), "silent_now silent_before")
}

func TestAMoveIsNamed(t *testing.T) {
	s := meteredSample(t)
	about, at := s.about("Riverside"), time.Date(2026, 11, 17, 9, 20, 0, 0, time.UTC)
	data := about.answer(november(byPlaces, ""), s.items[:4], nil, []placeMove{{s.devices[0].ID, new("Riverside/Line2"), at}, {99, new("Elsewhere"), at}})
	is(t, "the move", written(data, "moved"), `[{"device":{"uuid":"device-Oven meter","name":"Oven meter"},"from":"Riverside/Line2","to":"Riverside/Line1/Oven","at":"2026-11-17T09:20:00.000000Z"}]`)
}

func TestTheSizeOfEachPlace(t *testing.T) {
	s := meteredSample(t)
	sizes := s.about("Riverside").sizes(s.items)
	is(t, "the sizes", php.EncodeFlags(sizes[0].(*php.Object).Values["readings"], false, false)+" of "+strconv.Itoa(len(sizes)), "2 of 3")
}

func TestAveragesHaveNoShare(t *testing.T) {
	s := newSample(t)
	warm := func(value float64) *PeriodReading {
		return &PeriodReading{Kind: kindNumber, Covered: 100, OwnTimezone: "UTC", Unit: new("°C"), Numbers: &readingSummary{Minimum: &value, Maximum: &value,
			summaryPart: summaryPart{Count: 1, Sum: value, HeldMS: 1000, HeldSum: value * 1000}}}
	}
	s.meter("A", "Line 1", warm(-18), warm(-20))
	s.meter("B", "Line 1", warm(-20), warm(-20))
	s.meter("C", "Line 2", warm(4), warm(4))
	q := november(byPlaces, "").againstOctober()
	q.figure = "average"
	data := s.ask(q, "Riverside")
	is(t, "the averages", groupsIn(data), "Line 2 4, Line 1 -19")
	is(t, "the share", written(data, "groups", "0", "share_percent"), "null")
	// The average of the devices, each counting the same.
	is(t, "together", written(data, "together", "value"), "-11.33")
	is(t, "the difference", written(data, "groups", "1", "difference_in_words"), `"Line 1: 1 °C higher than in the period before"`)
}

func TestUseForEachDay(t *testing.T) {
	zone, _ := time.LoadLocation("America/Vancouver")
	// The clocks go back on 1 November 2026: 31 days, and an hour more.
	if days := daysOf(time.Date(2026, 10, 15, 0, 0, 0, 0, zone), time.Date(2026, 11, 15, 0, 0, 0, 0, zone), zone); days != 31 {
		t.Errorf("%v days", days)
	}
	s := meteredSample(t)
	q := november(byPlaces, "").againstOctober()
	q.figure = "per_day"
	data := s.ask(q, "Line 1")
	is(t, "Oven", written(data, "groups", "0", "value"), "6.667")
	is(t, "in words", written(data, "groups", "0", "difference_in_words"), `"Oven used 1.828 kWh (37.8%) more than in the period before, for each day"`)
}

func TestWhichPlacesAreListed(t *testing.T) {
	s := meteredSample(t)
	names := func(places []*place) string {
		var said []string
		for _, one := range places {
			said = append(said, one.Name)
		}

		return strings.Join(said, ", ")
	}
	is(t, "the top", names(s.listed(nil, "", 1)), "Riverside, Harbour, Critical")
	is(t, "two levels", names(s.listed(s.named["Riverside"], "", 2)), "Line 1, Oven, Press, Line 2, Cold store")
	is(t, "a search", names(s.listed(nil, "line", 1)), "Line 1, Oven, Press, Line 2")
	is(t, "a place", php.EncodeFlags(s.described(s.named["Riverside"]), true, true),
		`{"uuid":"place-Riverside","name":"Riverside","type":{"uuid":"site","name":"site"},"path":"Riverside","places_directly_below":3,"devices":4}`)
}

func TestTheReadingsOfAPlace(t *testing.T) {
	s := newSample(t)
	parameters := func(energy string) php.Value {
		decoded, _ := php.Decode([]byte(`[{"uuid": "` + energy + `", "key": "active_energy_import", "label": "Energy in", "unit": "kWh", "data_type": "number", "kind": "counter"},
			{"uuid": "2", "key": "running", "data_type": "boolean"}, {"uuid": "3", "key": "note", "data_type": "string"}]`))

		return decoded
	}
	s.readings[1], s.readings[2] = plantReadings(parameters("1")), plantReadings(parameters("9"))
	s.device("A", "Line 1")
	s.device("B", "Line 1")
	other := s.device("C", "Line 2")
	other.ArtifactID, other.ProfileUUID, other.ProfileName = new(int64(2)), "profile-2", "Meter B"
	s.device("D", "Line 2").ArtifactID = nil
	s.device("E", "Harbour")
	data := s.about("Riverside").readings("energy")
	is(t, "the readings", written(data, "readings"), `[{"name":"Energy in","unit":"kWh","kind":"counter","devices":3,"for_each_profile":[`+
		`{"parameter_uuid":"1","profile":{"uuid":"profile-1","name":"Meter A"},"devices":2},{"parameter_uuid":"9","profile":{"uuid":"profile-2","name":"Meter B"},"devices":1}]}]`)
	is(t, "the devices", written(data, "devices"), "4")
	is(t, "those without", written(data, "devices_without_one"), `{"devices":1,"names":["D"]}`)
	is(t, "a state", written(s.about("Line 1").readings("running"), "readings", "0", "states"), `[{"value":"true","name":null},{"value":"false","name":null}]`)
}
