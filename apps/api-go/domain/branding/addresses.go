package branding

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/settings"
)

// The names under the platform's domain nobody can claim, and the prefix of a custom
// domain's CNAME target (`branding.reserved_names`, `branding.claim_prefix`).
var reservedNames = []string{"app", "admin", "api", "ops", "mqtt", "www", "docs", "mail"}

const claimPrefix = "c-"

// proxied is the header the portal's proxy passes an address's host on in.
const proxied = "X-Portal-Address"

// NotAvailableHere is the code of every refusal an address gives a person or an
// organization that is not its account's (PortalAccess::CODE).
const NotAvailableHere = "not_available_here"

// SessionKey is the session key naming the custom domain a session was started on
// (PortalAccess::SESSION_KEY).
const SessionKey = "portal_address"

// platformOnly is what a custom domain never serves: the admin app, agents and
// applications stay on the platform's domain (research R6).
var platformOnly = []string{"api/v1/admin", "api/v1/admin/*", "api/v1/agent-authorizations", "api/v1/agent-authorizations/*",
	"mcp", "mcp/*", "oauth/*", ".well-known/*", "api/stripe/*"}

// came is the address a request came from, and whether the address is the request's
// own host.
type came struct {
	address *Address
	host    bool
}

type cameKey struct{}

// AddressOf is the portal address the request came from, or nil on the platform's own
// hosts (PortalAccess::address).
func AddressOf(ctx context.Context) *Address {
	found, _ := ctx.Value(cameKey{}).(came)

	return found.address
}

// OwnsSession reports whether the address is the request's own host, so its session
// belongs to that host alone. A name under the platform's domain shares the platform's
// session instead (PortalAccess::ownsSession).
func OwnsSession(ctx context.Context) bool {
	found, _ := ctx.Value(cameKey{}).(came)

	return found.address != nil && found.host
}

// SessionMark is what a session started at the request's address carries: the custom
// domain and its activation, so the session works nowhere else and ends when the domain
// is removed, suspended or claimed again (research R6). Empty on the platform's hosts
// and on a name under the platform's domain, whose session is the platform's
// (PortalAccess::sessionMark).
func SessionMark(ctx context.Context) string {
	address := AddressOf(ctx)
	if address == nil || address.Kind != "domain" {
		return ""
	}
	var activated int64
	if at := address.ActivatedAt; at != nil {
		activated = at.Unix()
	}

	return strconv.FormatInt(address.ID, 10) + ":" + strconv.FormatInt(activated, 10)
}

// Reaches reports whether an organization of the billing account can be reached at the
// request's address (PortalAccess::reaches, FR-021): anywhere on the platform's hosts,
// and at an address only its own account's.
func Reaches(ctx context.Context, account *int64) bool {
	address := AddressOf(ctx)
	if address == nil {
		return true
	}
	var of, at int64
	if account != nil {
		of = *account
	}
	if address.BillingAccountID != nil {
		at = *address.BillingAccountID
	}

	return of == at
}

// BelongsHere reports whether the person belongs to an organization of the request's
// address's account, which is what lets anyone but platform staff sign in there
// (PortalAccess::admits, FR-020).
func BelongsHere(ctx context.Context, user int64) (bool, error) {
	address := AddressOf(ctx)
	if address == nil {
		return true, nil
	}
	if address.BillingAccountID == nil {
		return false, nil
	}
	found, err := db.Select[int](ctx, `select 1
		from public.organizations organization
		join public.organization_user membership on membership.organization_id = organization.id
		where membership.user_id = ? and organization.deleted_at is null and organization.billing_account_id = ?
		limit 1`, user, *address.BillingAccountID)

	return len(found) > 0, err
}

// Refused answers a sign-in at an address the person cannot use (PortalAccess::refuse,
// FR-022: only after their credentials).
func Refused() *web.Response {
	return Refusal(http.StatusForbidden, NotAvailableHere, "This account cannot sign in at this address.", "")
}

// ApplyAddress works out which portal address a request came from, before anything
// else reads it (the PHP application's ApplyPortalAddress, spec 036, research R4):
//
//   - the request's own host, when the portal's proxy passed an address's host on: a
//     custom domain, whose portal calls the API on its own host (research R6);
//   - else the host of Origin, or of Referer, for a name under the platform's domain,
//     whose portal calls the platform's API host across origins;
//   - else none: the platform's own hosts, where nothing changes.
//
// A host under the platform's domain that is neither one of the platform's own nor an
// address that serves, and any other host the proxy passed on that is not an address
// that serves, gets `421 address_not_in_use`, so a suspended or released address stops
// working for pages already open (FR-017). With addresses off this finds none.
//
// It is also where every cookie gets its domain: the session's (SESSION_DOMAIN) on the
// platform's hosts, and none at an address that is a site of its own, whose cookies
// are the host's alone. The framework has no domain of its own to add (bootstrap).
type ApplyAddress struct{}

func (ApplyAddress) Handle(r *web.Request, next web.Next) *web.Response {
	deployment := settings.From(r)
	at, hostOnly, res := locate(r, deployment)
	if res == nil {
		res = next(at)
	}
	if domain := deployment.SessionDomain; domain != "" && !hostOnly {
		cookies := res.Cookies()
		for i, sent := range cookies {
			if sent.Domain == "" {
				shared := *sent
				shared.Domain = domain
				cookies[i] = &shared
			}
		}
	}

	return res
}

// locate gives the request as the rest of the application reads it, whether its
// cookies belong to its host alone, or the answer for a host that serves nothing.
func locate(r *web.Request, deployment *settings.Settings) (*web.Request, bool, *web.Response) {
	// Internal callers use service names, and the proxy's `ask` answers for itself.
	if !deployment.AddressesEnabled || r.Is("api/internal/*", "internal/*", "up") {
		return r, false, nil
	}

	bootstrap := r.Is("api/v1/portal/*")
	host := Host(r.Host)
	// The platform's API host is never an address; nearly every request stops here.
	own, _ := url.Parse(config.From(r).App.URL)
	if own == nil || host != own.Hostname() {
		address, err := served(r, deployment, host)
		if err != nil {
			return r, false, web.Fail(err)
		}
		// A name under the platform's domain, a custom domain that serves, or any other
		// host the portal's proxy passed on as an address.
		if address != nil || nameIn(host, deployment.AddressesDomain) || r.Header.Get(proxied) != "" {
			// The bootstrap answers for a host that is not in use itself.
			if bootstrap {
				return mark(r, address, true), false, nil
			}
			if address == nil {
				return r, false, notInUse()
			}
			httpHost := strings.ToLower(r.Host)
			origin := "http://" + httpHost
			if r.IsSecure() {
				origin = "https://" + httpHost
			}
			if address.Kind == "domain" {
				if r.Is(platformOnly...) {
					return r, false, api.Message(http.StatusNotFound, "")
				}
				// A custom domain is its own site (research R6): only it is a first-party
				// page, and passkeys made there belong to it (FR-026).
				here := settings.For(r.Context(), func(own *settings.Settings) {
					own.Stateful = []string{httpHost}
					own.PasskeyRelyingParty = host
					own.PasskeyOrigins = []string{origin}
				})

				return mark(r.WithContext(here), address, true), true, nil
			}
			// A name's portal calls the platform's API host. Only development serves the
			// API on the name itself, where no shared cookie exists to clash with.
			if !deployment.SameOriginNames {
				return r, false, api.Message(http.StatusNotFound, "")
			}
			here := settings.For(r.Context(), func(own *settings.Settings) {
				own.Stateful = with(own.Stateful, httpHost)
				own.PasskeyOrigins = with(own.PasskeyOrigins, origin)
			})

			return mark(r.WithContext(here), address, true), true, nil
		}
	}

	for _, header := range []string{"Origin", "Referer"} {
		page, err := url.Parse(r.Header.Get(header))
		if err != nil || page.Hostname() == "" {
			continue
		}
		if !nameIn(Host(page.Hostname()), deployment.AddressesDomain) {
			break
		}
		address, err := served(r, deployment, page.Hostname())
		if err != nil {
			return r, false, web.Fail(err)
		}
		if address == nil {
			if bootstrap {
				return r, false, nil
			}

			return r, false, notInUse()
		}
		// The name's portal is a first-party page for this request: its session is the
		// platform's (research R5), and passkeys made on the platform's domain work
		// there (FR-026). Only an address that serves gets this, never the whole domain.
		portal := PortalURL(deployment, address.Host)
		here := settings.For(r.Context(), func(own *settings.Settings) {
			own.Stateful = with(own.Stateful, strings.TrimPrefix(strings.TrimPrefix(portal, "https://"), "http://"))
			own.PasskeyOrigins = with(own.PasskeyOrigins, portal)
		})

		return mark(r.WithContext(here), address, false), false, nil
	}

	return r, false, nil
}

func mark(r *web.Request, address *Address, host bool) *web.Request {
	if address == nil {
		return r
	}

	return r.WithContext(context.WithValue(r.Context(), cameKey{}, came{address: address, host: host}))
}

// with is the list with one more value, each once.
func with(list []string, value string) []string {
	if slices.Contains(list, value) {
		return list
	}

	return append(slices.Clone(list), value)
}

func notInUse() *web.Response {
	return web.JSON(struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}{"This address is not in use.", "address_not_in_use"}).WithStatus(http.StatusMisdirectedRequest)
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
