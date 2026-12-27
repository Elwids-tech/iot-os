package brands

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/domain/billing"
	"app/domain/branding"
	"app/support/settings"
)

// recheckMinutes is how long a serving custom domain goes between scheduled checks
// (config/branding.php recheck_minutes).
const recheckMinutes = 15

// CheckDue is `branding:check-addresses`, every two minutes (spec 036): each custom
// domain still waiting and each serving one not looked at for 15 minutes is checked,
// then each live address is counted against its account's allowance. It reports how
// many were checked, how many changed state and how many were given up. One that fails
// fails the run and leaves the others checked. Nothing runs while addresses are off.
func CheckDue(ctx context.Context) (checked, changed, released int, err error) {
	if !settings.From(ctx).AddressesEnabled {
		return 0, 0, 0, nil
	}
	due, err := db.Select[branding.Address](ctx, `select `+branding.AddressColumns+` from public.portal_addresses
		where kind = 'domain' and (state = 'waiting_dns'
			or (state in ('active', 'unreachable') and (last_checked_at is null or last_checked_at <= ?)))
		order by id`, now(ctx).Add(-recheckMinutes*time.Minute))
	if err != nil {
		return 0, 0, 0, err
	}
	failed := billing.ForEach(ctx, due, addressNamed, func(address branding.Address) error {
		before := address.State
		if err := check(ctx, &address); err != nil {
			return err
		}
		checked++
		if address.State != before {
			changed++
		}

		return nil
	})
	released, err = sweepAllowances(ctx)

	return checked, changed, released, errors.Join(failed, err)
}

func addressNamed(address branding.Address) string { return "portal address " + address.Host }

// sweepAllowances is PortalAddresses::sweepAllowances: it counts how long each live
// address has been without its account's allowance and gives up one that has been for
// 30 days (FR-037); until then it is kept, unused, and serves again the moment the
// allowance is back.
func sweepAllowances(ctx context.Context) (int, error) {
	at := now(ctx)
	limit := at.AddDate(0, 0, -branding.HoldDays)
	live, err := db.Select[branding.Address](ctx, `select `+branding.AddressColumns+` from public.portal_addresses
		where state not in ('released', 'lapsed') and billing_account_id is not null order by id`)
	if err != nil {
		return 0, err
	}
	released := 0
	err = billing.ForEach(ctx, live, addressNamed, func(address branding.Address) error {
		account, err := db.Select[int](ctx, `select 1 from public.billing_accounts where id = ? and deleted_at is null`, *address.BillingAccountID)
		if err != nil || len(account) == 0 {
			return err
		}
		allowed, err := addressAllowed(ctx, &address)
		if err != nil {
			return err
		}
		switch {
		case allowed && address.AllowanceOffSince != nil:
			_, err = db.Exec(ctx, `update public.portal_addresses set allowance_off_since = null, updated_at = ? where id = ?`, at, address.ID)
		case allowed:
		case address.AllowanceOffSince == nil:
			_, err = db.Exec(ctx, `update public.portal_addresses set allowance_off_since = ?, updated_at = ? where id = ?`, at, at, address.ID)
		case !address.AllowanceOffSince.After(limit):
			// Released and told together: a released address is not looked at again, so an
			// email that could not be queued would never be sent.
			err = db.Transaction(ctx, func(ctx context.Context) error {
				if err := release(ctx, &address, nil, "allowance_withdrawn"); err != nil {
					return err
				}
				when := at
				if address.ReleasedAt != nil {
					when = *address.ReleasedAt
				}

				return tell(ctx, &address, "released", when, branding.HoldDays)
			})
			if err == nil {
				released++
			}
		}

		return err
	})

	return released, err
}

// addressAllowed is PortalAddress::allowed: the account's plan allows branding, and a
// custom domain as well for a domain.
func addressAllowed(ctx context.Context, address *branding.Address) (bool, error) {
	if address.BillingAccountID == nil {
		return false, nil
	}
	allowed, err := branding.Allows(ctx, *address.BillingAccountID, "branding")
	if err != nil || !allowed || address.Kind != "domain" {
		return allowed, err
	}

	return branding.Allows(ctx, *address.BillingAccountID, "custom_domain")
}

// Serving is what `branding:serving-name` prints for the release check: a claimed
// portal name that serves, and its certificate when the deployment has a proxy to ask.
type Serving struct {
	Host string
	// CertificateRead is false where the deployment has no proxy to ask.
	CertificateRead bool
	ExpiresAt       *time.Time
}

// ServingName finds the first active claimed name, by id, whose account still allows
// it; nil when addresses are off or none serves.
func ServingName(ctx context.Context) (*Serving, error) {
	deployment := settings.From(ctx)
	if !deployment.AddressesEnabled {
		return nil, nil
	}
	names, err := db.Select[branding.Address](ctx, `select `+branding.AddressColumns+` from public.portal_addresses
		where kind = 'name' and state = 'active' order by id`)
	if err != nil {
		return nil, err
	}
	for i := range names {
		allowed, err := addressAllowed(ctx, &names[i])
		if err != nil {
			return nil, err
		}
		if !allowed {
			continue
		}
		found := &Serving{Host: names[i].Host}
		if probe := strings.TrimSpace(deployment.CertificateProbe); probe != "" {
			found.CertificateRead = true
			found.ExpiresAt = certificateExpiry(ctx, probe, names[i].Host)
		}

		return found, nil
	}

	return nil, nil
}
