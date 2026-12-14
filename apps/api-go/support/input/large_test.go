package input

import (
	"net/http/httptest"
	"testing"

	"go.laravel.com/web"
)

// A route marked LargeJSON takes any number of fields, and still no larger a body.
func TestLargeJSONLiftsTheFieldLimitAndKeepsTheBodyLimit(t *testing.T) {
	for _, marked := range []bool{true, false} {
		r := web.NewRequest(httptest.NewRequest("POST", "/", nil))
		before := r.Limits()
		if marked {
			r.SetRoute(web.Route{Middleware: []string{largeMark}})
		}
		var seen web.Limits
		UnreadUploads{}.Handle(r, func(r *web.Request) *web.Response {
			seen = r.Limits()

			return web.Text("")
		})
		if seen.Body != before.Body {
			t.Errorf("marked %v: the body limit became %d, not %d", marked, seen.Body, before.Body)
		}
		if wantFields := before.Fields; marked && seen.Fields >= 0 || !marked && seen.Fields != wantFields {
			t.Errorf("marked %v: the field limit is %d", marked, seen.Fields)
		}
	}
}
