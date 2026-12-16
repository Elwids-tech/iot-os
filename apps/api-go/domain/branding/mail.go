package branding

import (
	"context"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/mail"

	"app/support/mailmessage"
	"app/support/settings"
)

// MailBrand is the brand a mail about an organization carries (the PHP application's
// MailBrand::forOrganization, spec 036, research R11, FR-028 to FR-030): its billing
// account's brand while it is in effect, headed by the organization's own logo when it
// has one, else the brand's. Nil when no brand is in effect: the mail is then the
// platform's, exactly as before brands existed. It is read afresh for each mail.
func MailBrand(ctx context.Context, organization int64) (*mailmessage.Brand, error) {
	found, err := db.Select[struct {
		BillingAccountID *int64
		LogoAssetID      *int64
	}](ctx, `select billing_account_id, logo_asset_id from public.organizations where id = ?`, organization)
	if err != nil || len(found) == 0 || found[0].BillingAccountID == nil {
		return nil, err
	}
	main, err := MainAddress(ctx, found[0].BillingAccountID)
	if err != nil {
		return nil, err
	}
	deployment := settings.From(ctx)
	home, images := strings.TrimRight(deployment.Portal, "/"), strings.TrimRight(deployment.AppURL, "/")
	if main != nil {
		home = main.URL
		// PortalLinks::apiBase: a custom domain serves the API on its own host, and so
		// does a name where names call it on themselves; else the platform's API host.
		if main.Kind == "domain" || deployment.SameOriginNames {
			images = main.URL
		}
	}

	return mailBrand(ctx, *found[0].BillingAccountID, found[0].LogoAssetID, home, images)
}

// MailBrandAt is the brand a mail with no organization carries: that of the portal
// address the request that caused it came from, while it is in effect, and nil on the
// platform's own hosts (MailBrand::forHost with PortalLinks::origin, FR-029).
func MailBrandAt(ctx context.Context) (*mailmessage.Brand, error) {
	address := AddressOf(ctx)
	if address == nil || address.BillingAccountID == nil {
		return nil, nil
	}
	deployment := settings.From(ctx)
	home := PortalURL(deployment, address.Host)
	images := strings.TrimRight(deployment.AppURL, "/")
	if address.Kind == "domain" || deployment.SameOriginNames {
		images = home
	}

	return mailBrand(ctx, *address.BillingAccountID, nil, home, images)
}

// PortalAt is the portal a link opens for the request that caused it: its portal
// address, else the platform's portal (PortalLinks::forRequest).
func PortalAt(ctx context.Context) string {
	deployment := settings.From(ctx)
	if address := AddressOf(ctx); address != nil {
		return PortalURL(deployment, address.Host)
	}

	return strings.TrimRight(deployment.Portal, "/")
}

// mailBrand is the account's brand while it is in effect, headed by the logo given,
// else the brand's own; home is where its header links and images where its logo is
// read from.
func mailBrand(ctx context.Context, account int64, logo *int64, home, images string) (*mailmessage.Brand, error) {
	brands, err := InEffect(ctx, []int64{account})
	if err != nil {
		return nil, err
	}
	brand, branded := brands[account]
	if !branded {
		return nil, nil
	}
	support, err := db.Select[*string](ctx, `select support_url from public.brands where billing_account_id = ?`, account)
	if err != nil {
		return nil, err
	}

	mailed := &mailmessage.Brand{Name: brand.ProductName, Home: home}
	if len(support) > 0 && support[0] != nil {
		mailed.SupportURL = *support[0]
	}
	if logo == nil {
		logo = brand.LogoAssetID
	}
	if logo != nil {
		found, err := Images(ctx, images, []int64{*logo})
		if err != nil {
			return nil, err
		}
		if image := found[*logo]; image != nil {
			mailed.Logo = image.URL
		}
	}

	return mailed, nil
}

// MailSender is who a branded mail is from: the platform's address under the brand's
// name (MailBrand::sender). The address itself never changes.
func MailSender(ctx context.Context, brand *mailmessage.Brand) mail.Address {
	if brand == nil {
		return mail.Address{}
	}

	return mail.Address{Email: settings.From(ctx).MailFrom, Name: brand.Name}
}

// MailProduct is the brand's name, or the words the mail used before brands existed
// (MailBrand::or).
func MailProduct(brand *mailmessage.Brand, platform string) string {
	if brand == nil {
		return platform
	}

	return brand.Name
}
