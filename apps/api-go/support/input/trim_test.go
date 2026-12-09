package input

import "testing"

// TrimStrings trims what Laravel's Str::trim trims: Unicode space and the invisible
// characters around text, never inside it, and nothing of text that is not UTF-8 but
// PHP's trim() characters.
func TestTrimmedIsLaravelsTrimStrings(t *testing.T) {
	for given, want := range map[string]any{
		"\u2003ab":                  "ab",
		"\u00a0x\u200b\xef\xbb\xbf": "x",
		"a\u2003b":                  "a\u2003b",
		"\u3000\t\n":                nil,
		"\x00y\x0b":                 "y",
		" \xff ":                    "\xff",
	} {
		if got := Trimmed(given); got != want {
			t.Errorf("Trimmed(%q) = %#v, want %#v", given, got, want)
		}
	}
}
