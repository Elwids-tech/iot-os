package branding

import (
	"context"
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
	// The bootstrap answers for a host that is not in use itself (ApplyPortalAddress).
	if !deployment.AddressesEnabled || r.Is("api/internal/*", "internal/*", "up", "health/*", "api/v1/portal/*") {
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

// MainURL is the portal's URL on a billing account's main address (spec 036, FR-033),
// where a link a person copies should open: its custom domain, else its name, among
// the active addresses its plan allows. Nil when portal addresses are off, the
// organization has no account, or the account has no such address. The scheme and
// port are the platform portal's (PortalAddresses::mainFor and url).
func MainURL(ctx context.Context, account *int64) (*string, error) {
	main, err := MainAddress(ctx, account)
	if err != nil || main == nil {
		return nil, err
	}

	return &main.URL, nil
}

// Main is a billing account's main address: its kind, its host and the portal's URL
// there.
type Main struct {
	Kind, Host, URL string
}

// MainAddress is PortalAddresses::mainFor: the account's main address, or nil (see
// MainURL).
func MainAddress(ctx context.Context, account *int64) (*Main, error) {
	deployment := settings.From(ctx)
	if !deployment.AddressesEnabled || account == nil {
		return nil, nil
	}
	addresses, err := db.Select[struct {
		Kind string
		Host string
	}](ctx, `select kind, host from public.portal_addresses
		where billing_account_id = ? and state = 'active'
		order by case kind when 'domain' then 0 else 1 end, id`, *account)
	if err != nil || len(addresses) == 0 {
		return nil, err
	}
	if branded, err := Allows(ctx, *account, "branding"); err != nil || !branded {
		return nil, err
	}
	domains, err := Allows(ctx, *account, "custom_domain")
	if err != nil {
		return nil, err
	}
	for _, address := range addresses {
		if address.Kind == "domain" && !domains {
			continue
		}

		return &Main{Kind: address.Kind, Host: address.Host, URL: PortalURL(deployment, address.Host)}, nil
	}

	return nil, nil
}
