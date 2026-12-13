package branding

import (
	"crypto/subtle"
	"net/http"

	"go.laravel.com/web"

	"app/support/api"
	"app/support/settings"
)

// Ask answers `GET /internal/portal-addresses/ask` (PortalAddressAskController): the
// proxy asks, with the shared token, whether a host serves the portal or sends its
// visitors on, before it gets the host a certificate. 200 when it does, 404 when it
// does not, 401 without the token (a token shorter than 32 bytes is no token).
func Ask(r *web.Request) *web.Response {
	deployment := settings.From(r)
	query := api.Query(r)
	sent, _ := query["token"].(string)
	token := deployment.AddressesAskToken
	if len(token) < 32 || subtle.ConstantTimeCompare([]byte(token), []byte(sent)) != 1 {
		return api.Message(http.StatusUnauthorized, "")
	}
	host, _ := query["domain"].(string)
	if host == "" {
		return api.Message(http.StatusNotFound, "")
	}
	address, err := served(r, deployment, host)
	if err != nil {
		return web.Fail(err)
	}
	if address == nil {
		moved, err := movedTo(r, deployment, host)
		if err != nil {
			return web.Fail(err)
		}
		if moved == nil {
			return api.Message(http.StatusNotFound, "")
		}
	}

	// response('', 200): an empty page, typed as HTML.
	return web.Text("").WithHeader("Content-Type", "text/html; charset=utf-8")
}
