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
	account := *found[0].BillingAccountID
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
	main, err := MainAddress(ctx, &account)
	if err != nil {
		return nil, err
	}

	deployment := settings.From(ctx)
	mailed := &mailmessage.Brand{Name: brand.ProductName, Home: strings.TrimRight(deployment.Portal, "/")}
	if main != nil {
		mailed.Home = main.URL
	}
	if len(support) > 0 && support[0] != nil {
		mailed.SupportURL = *support[0]
	}
	logo := brand.LogoAssetID
	if found[0].LogoAssetID != nil {
		logo = found[0].LogoAssetID
	}
	if logo != nil {
		// PortalLinks::apiBase: a custom domain serves the API on its own host, and so
		// does a name where names call it on themselves; else the platform's API host.
		root := strings.TrimRight(deployment.AppURL, "/")
		if main != nil && (main.Kind == "domain" || deployment.SameOriginNames) {
			root = main.URL
		}
		images, err := Images(ctx, root, []int64{*logo})
		if err != nil {
			return nil, err
		}
		if image := images[*logo]; image != nil {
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
