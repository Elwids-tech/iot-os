package analytics

import (
	"context"

	"go.laravel.com/db"

	"app/support/platformsettings"
)

// Person is who is using the portal.
type Person struct {
	ID int64
	// Super administrators are staff: what they do says nothing about customers.
	Super bool
	// Impersonated: a super administrator is acting as them.
	Impersonated bool
}

// OnDeployment reports whether this deployment records at all: the switch is on, and there is
// a project to send to and a privacy notice to send people to.
func OnDeployment(ctx context.Context) bool {
	return works(platformsettings.Effective(ctx))
}

func works(on platformsettings.Values) bool {
	return on.ProductAnalytics && on.ProductAnalyticsKey != "" && on.PrivacyNoticeURL != ""
}

// Asks reports whether this person is told about it and may choose: everybody whose activity
// could be recorded on this deployment.
func Asks(ctx context.Context, person Person) bool {
	return !person.Super && !person.Impersonated && OnDeployment(ctx)
}

// Included is an organization's own choice where it made one. Where it did not, it is
// included unless its billing account has, or ever had, a brand or an address of its own:
// its people then use a product under the customer's name, who has to tell them first.
func Included(chosen *bool, ownBrand bool) bool {
	if chosen != nil {
		return *chosen
	}

	return !ownBrand
}

// Recorded is the one place that says whether a person's activity in an organization is
// recorded. It is asked for every batch, so that a choice is in effect at once.
func Recorded(ctx context.Context, organization int64, person Person) (bool, error) {
	if !Asks(ctx, person) {
		return false, nil
	}
	found, err := db.Select[struct {
		Chosen   *bool
		OwnBrand bool
	}](ctx, `select organization.product_analytics as chosen, account.branded_at is not null as own_brand
		from public.organizations organization
		join public.organization_user member on member.organization_id = organization.id and member.user_id = ?
		join public.users person on person.id = member.user_id
		join public.billing_accounts account on account.id = organization.billing_account_id
		where organization.id = ? and organization.deleted_at is null and not person.is_super_admin
			and person.product_analytics_opted_out_at is null and person.product_analytics_notice_seen_at is not null
		limit 1`, person.ID, organization)
	if err != nil || len(found) == 0 {
		return false, err
	}

	return Included(found[0].Chosen, found[0].OwnBrand), nil
}
