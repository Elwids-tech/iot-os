package php

import "testing"

func Test_limit_counts_display_width_as_Str_limit_does(t *testing.T) {
	for _, c := range []struct {
		text  string
		limit int
		want  string
	}{
		{"Pump room", 120, "Pump room"},
		{"abcdef", 3, "abc"},
		{"ab  cd", 4, "ab"},
		{"日本語です", 5, "日本"},
		{"日本語です", 10, "日本語です"},
		{"é", 1, "é"},
	} {
		if got := Limit(c.text, c.limit); got != c.want {
			t.Errorf("Limit(%q, %d) = %q, want %q", c.text, c.limit, got, c.want)
		}
	}
}
