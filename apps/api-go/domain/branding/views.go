package branding

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/support/settings"
)

// How long a name is held after it is given up or its allowance goes, how long a
// domain may wait for its record, and how early a certificate's expiry is warned of
// (`branding.hold_days`, `branding.claim_days`, `branding.certificate_warning_days`).
const (
	holdDays           = 30
	claimDays          = 7
	certificateWarning = 14
)

// Address is a row of `portal_addresses`, as far as the ported operations read it.
type Address struct {
	ID                   int64      `db:"id"`
	UUID                 string     `db:"uuid"`
	BillingAccountID     *int64     `db:"billing_account_id"`
	Kind                 string     `db:"kind"`
	Host                 string     `db:"host"`
	State                string     `db:"state"`
	ClaimToken           *string    `db:"claim_token"`
	ClaimedAt            *time.Time `db:"claimed_at"`
	ActivatedAt          *time.Time `db:"activated_at"`
	LastCheckedAt        *time.Time `db:"last_checked_at"`
	UnreachableSince     *time.Time `db:"unreachable_since"`
	SuspendedAt          *time.Time `db:"suspended_at"`
	ReleasedAt           *time.Time `db:"released_at"`
	AllowanceOffSince    *time.Time `db:"allowance_off_since"`
	CertificateExpiresAt *time.Time `db:"certificate_expires_at"`
	SuspendedBy          *int64     `db:"suspended_by"`
	FailedChecks         int64      `db:"failed_checks"`
}

// AddressColumns are the columns an Address is read from.
const AddressColumns = `id, uuid::text as uuid, billing_account_id, kind, host, state, claim_token, claimed_at, activated_at,
	last_checked_at, unreachable_since, suspended_at, released_at, allowance_off_since, certificate_expires_at, suspended_by, failed_checks`

// Live: still held by its account (PortalAddressState::isLive).
func (a *Address) Live() bool { return a.State != "released" && a.State != "lapsed" }

// Serving: the state lets the portal answer (PortalAddressState::serves).
func (a *Address) Serving() bool { return a.State == "active" || a.State == "unreachable" }

// AddressView is PortalAddressResource: an address as its owners and staff see it.
type AddressView struct {
	UUID                 string  `json:"uuid"`
	Kind                 string  `json:"kind"`
	Host                 string  `json:"host"`
	URL                  string  `json:"url"`
	State                string  `json:"state"`
	Main                 bool    `json:"main"`
	ClaimedAt            *string `json:"claimed_at"`
	ActivatedAt          *string `json:"activated_at"`
	LastCheckedAt        *string `json:"last_checked_at"`
	UnreachableSince     *string `json:"unreachable_since"`
	SuspendedAt          *string `json:"suspended_at"`
	Record               *Record `json:"record"`
	LapsesAt             *string `json:"lapses_at"`
	LapsedAt             *string `json:"lapsed_at"`
	ReleasesAt           *string `json:"releases_at"`
	CertificateExpiresAt *string `json:"certificate_expires_at"`
	CertificateExpiring  bool    `json:"certificate_expiring"`
}

// Record is the DNS record that proves control of a custom domain and points it here.
type Record struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

// AccountAddresses are an account's live addresses, the name first
// (PortalAddresses::for).
func AccountAddresses(ctx context.Context, account int64) ([]Address, error) {
	return db.Select[Address](ctx, `select `+AddressColumns+` from public.portal_addresses
		where billing_account_id = ? and state not in ('released', 'lapsed')
		order by case kind when 'name' then 0 else 1 end`, account)
}

// LapsedAddress is the account's last domain request that lapsed, shown until it asks
// again (PortalAddresses::lapsedFor).
func LapsedAddress(ctx context.Context, account int64) (*Address, error) {
	found, err := db.Select[Address](ctx, `select `+AddressColumns+` from public.portal_addresses
		where billing_account_id = ? and kind = 'domain' and state = 'lapsed' order by released_at desc limit 1`, account)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// allowance is what an account's plan turns on for its addresses.
type allowance struct{ branding, domains bool }

func allowancesOf(ctx context.Context, account int64) (allowance, error) {
	branded, err := Allows(ctx, account, "branding")
	if err != nil {
		return allowance{}, err
	}
	domains, err := Allows(ctx, account, "custom_domain")

	return allowance{branded, domains}, err
}

// allowed: the account's plan allows the address (PortalAddress::allowed).
func (a allowance) allowed(address *Address) bool {
	return a.branding && (address.Kind != "domain" || a.domains)
}

// AddressViews writes an account's addresses as clients see them: which one is main
// takes the account's other live addresses into account.
func AddressViews(ctx context.Context, account int64, list []Address) ([]AddressView, error) {
	allowed, err := allowancesOf(ctx, account)
	if err != nil {
		return nil, err
	}
	live, err := AccountAddresses(ctx, account)
	if err != nil {
		return nil, err
	}
	deployment := settings.From(ctx)
	// The main address (PortalAddresses::mainFor): its custom domain while that serves,
	// else its name while that serves.
	main := int64(0)
	if deployment.AddressesEnabled {
		for _, kind := range []string{"domain", "name"} {
			for i := range live {
				if main == 0 && live[i].Kind == kind && live[i].State == "active" && allowed.allowed(&live[i]) {
					main = live[i].ID
				}
			}
		}
	}
	now := date.Now(ctx)
	views := make([]AddressView, 0, len(list))
	for i := range list {
		address := &list[i]
		view := AddressView{
			UUID: address.UUID, Kind: address.Kind, Host: address.Host, URL: PortalURL(deployment, address.Host), State: address.State,
			Main: address.ID == main, ClaimedAt: iso(address.ClaimedAt), ActivatedAt: iso(address.ActivatedAt),
			LastCheckedAt: iso(address.LastCheckedAt), UnreachableSince: iso(address.UnreachableSince), SuspendedAt: iso(address.SuspendedAt),
			Record: recordOf(deployment, address), CertificateExpiresAt: iso(address.CertificateExpiresAt),
		}
		if address.State == "waiting_dns" && address.ClaimedAt != nil {
			view.LapsesAt = iso(new(address.ClaimedAt.UTC().AddDate(0, 0, claimDays)))
		}
		if address.State == "lapsed" {
			view.LapsedAt = iso(address.ReleasedAt)
		}
		if address.Live() && address.AllowanceOffSince != nil && !allowed.allowed(address) {
			view.ReleasesAt = iso(new(address.AllowanceOffSince.UTC().AddDate(0, 0, holdDays)))
		}
		view.CertificateExpiring = address.Kind == "domain" && (address.State == "active" || address.State == "unreachable") &&
			address.CertificateExpiresAt != nil && !address.CertificateExpiresAt.After(now.UTC().AddDate(0, 0, certificateWarning))
		views = append(views, view)
	}

	return views, nil
}

// recordOf is PortalAddresses::record: the CNAME a custom domain must have, or nil.
func recordOf(deployment *settings.Settings, address *Address) *Record {
	if address.Kind != "domain" || address.ClaimToken == nil || deployment.AddressesDomain == "" {
		return nil
	}

	return &Record{Type: "CNAME", Name: address.Host, Value: claimPrefix + *address.ClaimToken + "." + deployment.AddressesDomain}
}

// PortalURL is the portal's URL on a host: the platform's portal URL with the host
// swapped, so a development port and the scheme carry over (PortalAddresses::url).
func PortalURL(deployment *settings.Settings, host string) string {
	portal, _ := url.Parse(deployment.Portal)
	scheme, port := "https", ""
	if portal != nil && portal.Scheme != "" {
		scheme = portal.Scheme
	}
	if portal != nil && portal.Port() != "" {
		port = ":" + portal.Port()
	}

	return scheme + "://" + host + port
}

// iso is Carbon's toIso8601String, in the application's time zone (UTC).
func iso(at *time.Time) *string {
	if at == nil {
		return nil
	}
	text := at.UTC().Format("2006-01-02T15:04:05-07:00")

	return &text
}

// AllowsAddress is PortalAddress::allowed: the account's plan allows the address,
// `branding`, and `custom_domain` as well for a domain. False without an account.
func AllowsAddress(ctx context.Context, address *Address) (bool, error) {
	if address.BillingAccountID == nil {
		return false, nil
	}
	allowed, err := allowancesOf(ctx, *address.BillingAccountID)

	return allowed.allowed(address), err
}

// RecordOf is PortalAddresses::record: the CNAME a custom domain must have, or nil.
func RecordOf(ctx context.Context, address *Address) *Record {
	return recordOf(settings.From(ctx), address)
}

// Reserved is a name nobody may claim: the platform's own, or one shaped like a
// domain's claim (PortalAddresses::reserved).
func Reserved(name string) bool {
	return slices.Contains(reservedNames, name) || strings.HasPrefix(name, claimPrefix)
}

// The states the checks and the views tell apart (`branding.hold_days`,
// `branding.claim_days`).
const (
	HoldDays  = holdDays
	ClaimDays = claimDays
)
