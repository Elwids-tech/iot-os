package feature_test

import (
	"net/http"
	"testing"

	"app/tests"
)

// Which pages on other origins a browser lets call the API (support/api/cors.go), as
// the PHP application's config/cors.php answers. Every other recorded example carries
// the portal's origin too, so each of them is compared for these headers as well.

func TestAPreflightFromThePortalIsAllowedWithCookies(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)

	res := browser.Replay("cors.preflight")

	if got := res.Header.Get("Access-Control-Allow-Origin"); got != tests.Origin {
		t.Errorf("the allowed origin is %q, not the portal's: a browser refuses `*` for a request with cookies", got)
	}
}

func TestAPreflightFromElsewhereIsToldNothing(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)

	browser.Replay("cors.preflight.stranger")
}

func TestAPageElsewhereCannotReadAnAnswer(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)

	browser.Replay("cors.stranger")
}

// config/cors.php names `api/*` and the CSRF cookie route, and nothing else.
func TestARouteOutsideTheAPIHasNoCrossOriginHeaders(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)

	res := browser.Send(http.MethodGet, "/health/build", nil, nil)

	for _, header := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Vary"} {
		if got := res.Header.Get(header); got != "" {
			t.Errorf("%s is %q on a route outside the API", header, got)
		}
	}
}
