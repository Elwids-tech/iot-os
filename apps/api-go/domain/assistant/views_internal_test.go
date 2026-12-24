package assistant

import (
	"testing"
	"time"

	"app/support/php"
)

func Test_a_difference_in_words(t *testing.T) {
	from, zone := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), time.UTC
	one := func(device, reading string, weeks int) comparedOne {
		start := from.AddDate(0, 0, 7*weeks)

		return comparedOne{device: device, deviceName: device, parameter: reading, parameterName: reading, from: start, to: start.AddDate(0, 0, 7), zone: zone}
	}
	figure := func(first, second float64, more ...php.Value) *php.Object {
		row := object("values", php.List{php.Float(first), php.Float(second)})
		for i := 0; i < len(more); i += 2 {
			row.Set(more[i].(string), more[i+1])
		}

		return row
	}
	devices := []comparedOne{one("Press 1", "Power", 0), one("Press 2", "Power", 0)}
	for _, check := range []struct {
		series []comparedOne
		figure *php.Object
		says   string
	}{
		{devices, figure(7.051, 3.534, "unit", "kW"), "Press 1 is 3.52 kW higher than Press 2, 99.5 % above it. Press 2 is 49.9 % below Press 1."},
		{devices, figure(3600, 7200, "unit", "s", "difference_text", "1 h"), "Press 2 is 1 h higher than Press 1, 100 % above it. Press 1 is 50 % below Press 2."},
		{devices, figure(0, 0.0421, "unit", "kW"), "Press 2 is 0.042 kW higher than Press 1."},
		{devices, figure(-4, -6, "unit", "°C"), "Press 1 is 2 °C higher than Press 2."},
		{devices, figure(2, 2), "Press 1 and Press 2 are the same."},
		{[]comparedOne{one("Press 1", "Power", -1), one("Press 1", "Power", 0)}, figure(5, 4), "10 Dec 2026 to 16 Dec 2026 is 1 higher than 17 Dec 2026 to 23 Dec 2026, 25 % above it. 17 Dec 2026 to 23 Dec 2026 is 20 % below 10 Dec 2026 to 16 Dec 2026."},
		{[]comparedOne{one("Press 1", "Supply", 0), one("Press 1", "Return", 0)}, figure(5, 4), "Supply is 1 higher than Return, 25 % above it. Return is 20 % below Supply."},
		{[]comparedOne{one("Press 1", "Supply", 0), one("Press 2", "Return", 0)}, figure(5, 5), "Press 1, Supply and Press 2, Return are the same."},
		{[]comparedOne{{device: "north", deviceName: "Fan 1", parameterName: "Speed"}, {device: "south", deviceName: "Fan 1", parameterName: "Speed"}}, figure(900, 1200, "unit", "rpm"), "Fan 1 (the second) is 300 rpm higher than Fan 1 (the first), 33.3 % above it. Fan 1 (the first) is 25 % below Fan 1 (the second)."},
	} {
		comparedAll{series: check.series}.word(object("figures", php.List{check.figure}))
		if says := check.figure.Values["difference_in_words"]; says != check.says {
			t.Errorf("%v says %q, not %q", check.figure.Values["values"], says, check.says)
		}
	}
	missing := object("values", php.List{nil, php.Float(1)})
	comparedAll{series: devices}.word(object("figures", php.List{missing}))
	if _, said := missing.Get("difference_in_words"); said {
		t.Error("a missing side is compared in words")
	}
}

func Test_ages_are_given_in_words(t *testing.T) {
	for seconds, want := range map[float64]string{0: "less than a minute old", 61: "1 minute old", 309: "5 minutes old", 7200: "2 hours old", 234000: "2 days old"} {
		if got := ageInWords(seconds); got != want {
			t.Errorf("%v seconds are %q, not %q", seconds, got, want)
		}
	}
	data, _ := php.Decode([]byte(`{"readings":[{"label":"Pressure","age_seconds":234000},{"label":"Level","age_seconds":null}]}`))
	if got := php.EncodeFlags(agesIn(data.(*php.Object)), true, true); got != `{"Pressure":"2 days old"}` {
		t.Errorf("the ages are %s", got)
	}
}
