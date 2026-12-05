package branding

import (
	"net/url"
	"slices"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/conformance"
	"app/support/settings"
)

// PortalAddresses names the part of the API this build does not serve yet: a request
// that came to, or from a page at, a billing account's portal address (spec 036).
const PortalAddresses = "portal addresses"

// The names under the platform's domain nobody can claim, and the prefix of a custom
// domain's CNAME target (`branding.reserved_names`, `branding.claim_prefix`).
var reservedNames = []string{"app", "admin", "api", "ops", "mqtt", "www", "docs", "mail"}

const claimPrefix = "c-"

// proxied is the header the portal's proxy passes an address's host on in.
const proxied = "X-Portal-Address"

// RefuseAddresses answers a request for a portal address with the not-available
// response. At an address the PHP application shows only the account's organizations,
// admits only its people and keeps the session to the address; until that is ported,
// answering as if the request were for the platform's own address would show too
// much. With portal addresses off, as in development, nothing is refused.
type RefuseAddresses struct{}

func (RefuseAddresses) Handle(r *web.Request, next web.Next) *web.Response {
	deployment := settings.From(r)
	if !deployment.AddressesEnabled || r.Is("api/internal/*", "internal/*", "up", "health/*") {
		return next(r)
	}

	host := Host(r.Host)
	if own, _ := url.Parse(config.From(r).App.URL); own == nil || host != own.Hostname() {
		claimed, err := db.Select[int](r, `select 1 from public.portal_addresses where host = ? limit 1`, host)
		if err != nil {
			return web.Fail(err)
		}
		if len(claimed) > 0 || nameIn(host, deployment.AddressesDomain) || r.Header.Get(proxied) != "" {
			return conformance.Refuse(PortalAddresses, conformance.NotPorted)
		}
	}

	for _, header := range []string{"Origin", "Referer"} {
		page, err := url.Parse(r.Header.Get(header))
		if err != nil || page.Hostname() == "" {
			continue
		}
		if nameIn(Host(page.Hostname()), deployment.AddressesDomain) {
			return conformance.Refuse(PortalAddresses, conformance.NotPorted)
		}

		break
	}

	return next(r)
}

// Host is a host as an address stores it: lower case, without a port or a trailing
// dot.
func Host(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	// A bracketed IPv6 literal is never an address; leave it whole.
	if !strings.HasPrefix(host, "[") {
		host, _, _ = strings.Cut(host, ":")
	}

	return strings.TrimRight(host, ".")
}

// nameIn reports whether a host is a name someone could claim under the platform's
// domain: one label, not reserved.
func nameIn(host, domain string) bool {
	name, under := strings.CutSuffix(host, "."+domain)
	if !under || name == "" || strings.Contains(name, ".") {
		return false
	}

	return !slices.Contains(reservedNames, name) && !strings.HasPrefix(name, claimPrefix)
}
