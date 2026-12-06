package adapters

import (
	"testing"

	"app/support/php"
)

func TestBase64LengthIsStrict(t *testing.T) {
	for text, want := range map[string]int{
		"": 0, "e30=": 2, "e30": 2, "eyJhIjox": 6, "eyJh\nIjox": 6, "not base64!": 0, "e30==": 0, "e3=0": 0, "e": 0, "e30===": 0, "YQ==": 1,
	} {
		if got := base64Length(text); got != want {
			t.Errorf("base64Length(%q) = %d, not %d", text, got, want)
		}
	}
}

func TestWholeIsPHPsIntegerCast(t *testing.T) {
	for _, c := range []struct {
		value php.Value
		want  int64
	}{
		{php.Int(7), 7}, {php.Float(1.9), 1}, {php.Float(-1.9), -1}, {"3", 3}, {" 12 ", 12}, {"1e3", 1000}, {"1.5", 1}, {"12 apples", 12},
		{"apples", 0}, {true, 1}, {false, 0}, {nil, 0},
	} {
		if got := whole(c.value); got != c.want {
			t.Errorf("whole(%v) = %d, not %d", c.value, got, c.want)
		}
	}
}

func TestATimeIsReadAsISO8601(t *testing.T) {
	for text, want := range map[string]string{
		"2026-01-10T09:00:00Z": "2026-01-10 09:00:00", "2026-01-10T09:00:00.250Z": "2026-01-10 09:00:00",
		"2026-01-10T09:00:00+05:30": "2026-01-10 09:00:00", "2026-01-10 09:00:00": "2026-01-10 09:00:00", "2026-01-10": "2026-01-10 00:00:00",
	} {
		at, valid := parseTime(text)
		if !valid || at.Format("2006-01-02 15:04:05") != want {
			t.Errorf("parseTime(%q) = %v %v", text, at, valid)
		}
	}
	for _, text := range []string{"", "soon", "7", "2026-13-01", "2026-02-30T00:00:00Z"} {
		if _, valid := parseTime(text); valid {
			t.Errorf("parseTime(%q) is read as a time", text)
		}
	}
}
