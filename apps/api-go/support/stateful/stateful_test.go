package stateful

import "testing"

// Laravel Sanctum's EnsureFrontendRequestsAreStateful::fromFrontend, case by case.
func TestFromFrontend(t *testing.T) {
	hosts := []string{"localhost:5173", " portal.example.com ", "*.customers.example.com", ""}

	for _, c := range []struct {
		name            string
		referer, origin string
		want            bool
	}{
		{"a page of ours, by Referer", "http://localhost:5173/devices", "", true},
		{"a page of ours, by Origin", "", "https://portal.example.com", true},
		{"Referer is read before Origin", "https://elsewhere.example.com/", "https://portal.example.com", false},
		{"neither header", "", "", false},
		{"another port", "http://localhost:5174/", "", false},
		{"a host that only starts like ours", "https://portal.example.com.evil.test/", "", false},
		{"a host named with a star", "https://one.customers.example.com/sign-in", "", true},
		{"the star's own parent", "https://customers.example.com/", "", false},
		{"our host later in the address", "https://evil.test/portal.example.com/", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := FromFrontend(c.referer, c.origin, hosts); got != c.want {
				t.Errorf("FromFrontend(%q, %q) = %v, want %v", c.referer, c.origin, got, c.want)
			}
		})
	}
}
