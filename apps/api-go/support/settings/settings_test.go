package settings

import "testing"

// The platform's site is a web address or nothing, as PortalBootstrap::platformSite
// decides it: anything else would become a link on a billing account's sign-in page.
func Test_webAddress(t *testing.T) {
	for given, want := range map[string]string{
		"https://platform.example.com":        "https://platform.example.com",
		" https://platform.example.com/home ": "https://platform.example.com/home",
		"HTTP://platform.example.com":         "HTTP://platform.example.com",
		"":                                    "",
		"0":                                   "",
		"platform.example.com":                "",
		"javascript:alert(1)":                 "",
		"mailto:hello@example.com":            "",
		"https://":                            "",
		"https:///path":                       "",
		"https://platform.example.com/a b":    "",
		"https://platform.example.com\nx":     "",
	} {
		if got := webAddress(given); got != want {
			t.Errorf("webAddress(%q) = %q, want %q", given, got, want)
		}
	}
}
