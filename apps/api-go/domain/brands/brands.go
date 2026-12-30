// Package brands serves a billing account's brand to its owners and to platform staff
// (spec 036), on top of the branding domain.
package brands

import (
	"context"
	"encoding/json"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/branding"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// A billing account's brand (spec 036, ADR-050), as the PHP application's
// OwnedBrandController and PlatformBrandController keep it: its owners change it while
// the account's `branding` allowance is on; platform staff who manage organizations
// change any account's, allowance or not, and it takes effect only once the allowance
// is on.

// accountClass is the PHP model a missing `{billingAccount}` is named by.
const accountClass = `App\Domain\Billing\Models\BillingAccount`

// brandRow is a row of `brands`; a brand never saved is empty at revision 0.
type brandRow struct {
	ID               *int64  `db:"id"`
	ProductName      *string `db:"product_name"`
	ShortName        *string `db:"short_name"`
	SupportURL       *string `db:"support_url"`
	LogoAssetID      *int64  `db:"logo_asset_id"`
	LogoDarkAssetID  *int64  `db:"logo_dark_asset_id"`
	IconAssetID      *int64  `db:"icon_asset_id"`
	Revision         int64   `db:"revision"`
	BillingAccountID int64   `db:"billing_account_id"`
}

const brandColumns = `id, product_name, short_name, support_url, logo_asset_id, logo_dark_asset_id, icon_asset_id, revision, billing_account_id`

// brandOf is Brands::for: the account's brand, or an unsaved empty one.
func brandOf(ctx context.Context, account int64, lock bool) (*brandRow, error) {
	query := `select ` + brandColumns + ` from public.brands where billing_account_id = ?`
	if lock {
		query += ` for update`
	}
	found, err := db.Select[brandRow](ctx, query, account)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return &brandRow{BillingAccountID: account}, nil
	}

	return &found[0], nil
}

// account is a billing account a path names.
type account struct {
	ID   int64
	UUID string
	Name string
}

// BrandView is BrandResource.
type BrandView struct {
	ProductName *string         `json:"product_name"`
	ShortName   *string         `json:"short_name"`
	SupportURL  *string         `json:"support_url"`
	Logo        *branding.Image `json:"logo"`
	LogoDark    *branding.Image `json:"logo_dark"`
	Icon        *branding.Image `json:"icon"`
	InEffect    bool            `json:"in_effect"`
	Revision    int64           `json:"revision"`
}

func brandView(ctx context.Context, root string, brand *brandRow) (*BrandView, error) {
	images, err := branding.Images(ctx, root, appendIDs(nil, brand.LogoAssetID, brand.LogoDarkAssetID, brand.IconAssetID))
	if err != nil {
		return nil, err
	}
	image := func(id *int64) *branding.Image {
		if id == nil {
			return nil
		}

		return images[*id]
	}
	branded, err := branding.Allows(ctx, brand.BillingAccountID, "branding")
	if err != nil {
		return nil, err
	}

	return &BrandView{
		ProductName: brand.ProductName, ShortName: brand.ShortName, SupportURL: brand.SupportURL,
		Logo: image(brand.LogoAssetID), LogoDark: image(brand.LogoDarkAssetID), Icon: image(brand.IconAssetID),
		InEffect: brand.ProductName != nil && branded, Revision: brand.Revision,
	}, nil
}

func appendIDs(ids []int64, more ...*int64) []int64 {
	for _, id := range more {
		if id != nil {
			ids = append(ids, *id)
		}
	}

	return ids
}

// OwnedBranding answers `GET /v1/billing-accounts/{billingAccount}/branding`
// (`v1.billing-accounts.branding.show`): everything the branding page reads, for an
// owner. Reading needs no allowance, so the page can say branding is not in the plan.
func OwnedBranding(r *web.Request) *web.Response {
	found, refused := owned(r, false)
	if refused != nil {
		return refused
	}

	return brandingAnswer(r, found)
}

// PlatformBranding answers `GET /v1/admin/billing-accounts/{billingAccount}/branding`
// (`v1.admin.billing-accounts.branding.show`).
func PlatformBranding(r *web.Request) *web.Response {
	found, refused := platformAccount(r)
	if refused != nil {
		return refused
	}

	return brandingAnswer(r, found)
}

// OwnedUpdate answers `PUT /v1/billing-accounts/{billingAccount}/brand`
// (`v1.billing-accounts.brand.update`).
func OwnedUpdate(r *web.Request) *web.Response {
	fields := input.JSON(r)
	if invalid := brandInvalid(fields); invalid.Any() {
		return invalid.Response()
	}
	found, refused := owned(r, true)
	if refused != nil {
		return refused
	}

	return updateBrand(r, found, fields)
}

// PlatformUpdate answers `PUT /v1/admin/billing-accounts/{billingAccount}/brand`
// (`v1.admin.billing-accounts.brand.update`).
func PlatformUpdate(r *web.Request) *web.Response {
	found, refused := platformAccount(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := brandInvalid(fields); invalid.Any() {
		return invalid.Response()
	}

	return updateBrand(r, found, fields)
}

// OwnedStoreImage answers `POST /v1/billing-accounts/{billingAccount}/brand/images/{role}`
// (`v1.billing-accounts.brand.images.store`): the logo, dark logo or icon from a
// multipart `image`.
func OwnedStoreImage(r *web.Request) *web.Response {
	found, refused := owned(r, true)
	if refused != nil {
		return refused
	}

	return storeBrandImage(r, found)
}

// PlatformStoreImage answers `POST /v1/admin/billing-accounts/{billingAccount}/brand/images/{role}`
// (`v1.admin.billing-accounts.brand.images.store`).
func PlatformStoreImage(r *web.Request) *web.Response {
	found, refused := platformAccount(r)
	if refused != nil {
		return refused
	}

	return storeBrandImage(r, found)
}

// OwnedDestroyImage answers `DELETE /v1/billing-accounts/{billingAccount}/brand/images/{role}`
// (`v1.billing-accounts.brand.images.destroy`).
func OwnedDestroyImage(r *web.Request) *web.Response {
	found, refused := owned(r, true)
	if refused != nil {
		return refused
	}

	return swapBrandImage(r, found, r.PathValue("role"), nil)
}

// PlatformDestroyImage answers `DELETE /v1/admin/billing-accounts/{billingAccount}/brand/images/{role}`
// (`v1.admin.billing-accounts.brand.images.destroy`).
func PlatformDestroyImage(r *web.Request) *web.Response {
	found, refused := platformAccount(r)
	if refused != nil {
		return refused
	}

	return swapBrandImage(r, found, r.PathValue("role"), nil)
}

// owned is an account the signed-in person owns and can reach at the request's address;
// another answers 404. A change needs the account's `branding` allowance.
func owned(r *web.Request, changing bool) (*account, *web.Response) {
	user := authentication.Current(r)
	found, err := db.Select[account](r, `select account.id, account.uuid::text as uuid, account.name from public.billing_accounts account
		join public.billing_account_owners owner on owner.billing_account_id = account.id
		where owner.user_id = ? and account.uuid::text = ? and account.deleted_at is null limit 1`, user.ID, r.PathValue("billingAccount"))
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(found) == 0 || !branding.Reaches(r, &found[0].ID) {
		return nil, api.Message(http.StatusNotFound, "")
	}
	if changing {
		allowed, err := branding.Allows(r, found[0].ID, "branding")
		if err != nil {
			return nil, web.Fail(err)
		}
		if !allowed {
			return nil, branding.Refusal(http.StatusForbidden, "branding_not_allowed", "Branding is not part of this billing account's plan.", "")
		}
	}

	return &found[0], nil
}

// platformAccount is the account the path names, for platform staff who manage
// organizations: the permission is checked before the path is bound, so anyone else
// is refused whether the account exists or not.
func platformAccount(r *web.Request) (*account, *web.Response) {
	return platformAccountOf(r, true)
}

// platformAccountOf refuses anyone but platform staff who manage organizations, then
// binds the path's account when bind is set.
func platformAccountOf(r *web.Request, bind bool) (*account, *web.Response) {
	user := authentication.Current(r)
	if !user.IsSuperAdmin {
		platform, err := authorization.Platform(r, user.ID)
		if err != nil {
			return nil, web.Fail(err)
		}
		if !platform[authorization.PlatformManageOrganizations] {
			return nil, api.Message(http.StatusForbidden, "This action is unauthorized.")
		}
	}
	if !bind {
		return nil, nil
	}
	named := r.PathValue("billingAccount")
	found, err := db.Select[account](r, `select id, uuid::text as uuid, name from public.billing_accounts
		where uuid = ?::uuid and deleted_at is null`, named)
	if err != nil {
		return nil, web.Fail(err)
	}
	if len(found) == 0 {
		// The path is bound before the no-store middleware runs.
		return nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+accountClass+"] "+named))
	}

	return &found[0], nil
}

// brandingAnswer is BrandingResource: the brand, the account's portal addresses, what
// its plan allows and the image limits.
func brandingAnswer(r *web.Request, found *account) *web.Response {
	brand, err := brandOf(r, found.ID, false)
	if err != nil {
		return web.Fail(err)
	}
	view, err := brandView(r, r.Root(), brand)
	if err != nil {
		return web.Fail(err)
	}
	list, err := branding.AccountAddresses(r, found.ID)
	if err != nil {
		return web.Fail(err)
	}
	hasDomain := false
	for _, address := range list {
		hasDomain = hasDomain || address.Kind == "domain"
	}
	if !hasDomain {
		lapsed, err := branding.LapsedAddress(r, found.ID)
		if err != nil {
			return web.Fail(err)
		}
		if lapsed != nil {
			list = append(list, *lapsed)
		}
	}
	addresses, err := branding.AddressViews(r, found.ID, list)
	if err != nil {
		return web.Fail(err)
	}
	allowances := struct {
		Branding      bool `json:"branding"`
		CustomDomain  bool `json:"custom_domain"`
		HidePoweredBy bool `json:"hide_powered_by"`
	}{}
	for kind, into := range map[string]*bool{"branding": &allowances.Branding, "custom_domain": &allowances.CustomDomain, "hide_powered_by": &allowances.HidePoweredBy} {
		if *into, err = branding.Allows(r, found.ID, kind); err != nil {
			return web.Fail(err)
		}
	}
	deployment := settings.From(r)
	var suffix *string
	if deployment.AddressesDomain != "" {
		suffix = new("." + deployment.AddressesDomain)
	}
	type limits struct {
		ImageBytes int      `json:"image_bytes"`
		Types      []string `json:"types"`
		IconMin    int      `json:"icon_min"`
	}
	type page struct {
		Brand              *BrandView             `json:"brand"`
		Addresses          []branding.AddressView `json:"addresses"`
		Allowances         any                    `json:"allowances"`
		AddressesAvailable bool                   `json:"addresses_available"`
		NameSuffix         *string                `json:"name_suffix"`
		Limits             limits                 `json:"limits"`
	}

	return web.JSON(map[string]page{"data": {view, addresses, allowances, deployment.AddressesEnabled, suffix,
		limits{branding.MaxImageBytes, branding.ImageTypes, branding.IconMin}}})
}

// brandInvalid is UpdateBrandRequest: the name, short name and support link are saved
// together, one left out or empty is cleared, and the revision the editor read comes
// back with them.
func brandInvalid(fields *php.Object) *api.Invalid {
	invalid := rules.ValidateLabelled(fields, [][2]string{
		{"product_name", "present|nullable|string|max:40"},
		{"short_name", "present|nullable|string|max:12"},
		{"support_url", "present|nullable|string|max:2048"},
	}, map[string]string{"support_url": "support link"})
	if value, given := fields.Values["support_url"]; given && value != nil && !supportLink(rules.String(value)) {
		invalid.Add("support_url", "Enter an https:// address or a mailto: link.")
	}
	revision := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:0"}})
	for _, field := range revision.Fields() {
		for _, message := range revision.Messages(field) {
			invalid.Add(field, message)
		}
	}

	return invalid
}

// supportLink is UpdateBrandRequest::supportLink: a mailto: link to an email address, or
// an https:// address PHP's URL filter accepts.
func supportLink(link string) bool {
	if address, isMail := strings.CutPrefix(link, "mailto:"); isMail {
		return authentication.ValidEmail(address) && plainAddress(address)
	}
	if !strings.HasPrefix(link, "https://") {
		return false
	}
	parsed, err := url.Parse(link)

	return err == nil && parsed.Host != "" && !strings.ContainsAny(link, " \t\n")
}

// plainAddress: the address is one address with nothing around it.
func plainAddress(address string) bool {
	parsed, err := mail.ParseAddress(address)

	return err == nil && parsed.Address == address
}

// updateBrand is Brands::update: the three texts are saved under the revision the
// editor read; a brand changed since answers 409.
func updateBrand(r *web.Request, found *account, fields *php.Object) *web.Response {
	revision := rules.Whole(fields.Values["revision"])
	user := authentication.Current(r)
	var brand *brandRow
	err := db.Transaction(r, func(ctx context.Context) error {
		var err error
		if brand, err = lockedBrand(ctx, found.ID); err != nil {
			return err
		}
		if brand.Revision != revision {
			return input.Refuse(branding.Refusal(http.StatusConflict, "brand_changed", "The brand was changed since you opened it. Reload to see the latest version.", ""))
		}
		var changed []string
		changes := php.NewObject()
		for _, field := range []string{"product_name", "short_name", "support_url"} {
			var to *string
			if value := fields.Values[field]; value != nil {
				to = new(rules.String(value))
			}
			from := brand.text(field)
			if !sameText(from, to) {
				changed = append(changed, field)
				change := php.NewObject()
				change.Set("from", textValue(from))
				change.Set("to", textValue(to))
				changes.Set(field, change)
				brand.setText(field, to)
			}
		}
		if len(changed) == 0 && brand.ID != nil {
			return nil
		}
		if err := saveBrand(ctx, brand, user.ID); err != nil {
			return err
		}
		if changed == nil {
			changed = []string{}
		}

		return audit.Record(ctx, audit.Entry{
			Action:  "brand.updated",
			Actor:   &user.ID,
			Subject: &audit.Subject{Type: accountClass, ID: found.ID, UUID: found.UUID, Name: found.Name},
			Details: map[string]any{"changed": changed, "changes": json.RawMessage(php.Encode(changes))},
		})
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return brandAnswer(r, brand)
}

func (b *brandRow) text(field string) *string {
	switch field {
	case "product_name":
		return b.ProductName
	case "short_name":
		return b.ShortName
	}

	return b.SupportURL
}

func (b *brandRow) setText(field string, to *string) {
	switch field {
	case "product_name":
		b.ProductName = to
	case "short_name":
		b.ShortName = to
	default:
		b.SupportURL = to
	}
}

func sameText(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func textValue(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

// lockedBrand is Brands::locked: the account row serialises a brand's first save with
// any other.
func lockedBrand(ctx context.Context, account int64) (*brandRow, error) {
	if _, err := db.Exec(ctx, `select id from public.billing_accounts where id = ? for update`, account); err != nil {
		return nil, err
	}

	return brandOf(ctx, account, true)
}

// saveBrand is Brands::save: the revision moves on with every save.
func saveBrand(ctx context.Context, brand *brandRow, actor int64) error {
	brand.Revision++
	at := date.Now(ctx).UTC().Format("2006-01-02 15:04:05")
	if brand.ID == nil {
		found, err := db.Select[int64](ctx, `insert into public.brands (uuid, billing_account_id, product_name, short_name, support_url,
				logo_asset_id, logo_dark_asset_id, icon_asset_id, revision, updated_by, created_at, updated_at)
			values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) returning id`, uuid.NewString(), brand.BillingAccountID, brand.ProductName, brand.ShortName,
			brand.SupportURL, brand.LogoAssetID, brand.LogoDarkAssetID, brand.IconAssetID, brand.Revision, actor, at, at)
		if err != nil {
			return err
		}
		brand.ID = &found[0]

		return ownBrand(ctx, brand.BillingAccountID)
	}
	_, err := db.Exec(ctx, `update public.brands set product_name = ?, short_name = ?, support_url = ?, logo_asset_id = ?, logo_dark_asset_id = ?,
		icon_asset_id = ?, revision = ?, updated_by = ?, updated_at = ? where id = ?`, brand.ProductName, brand.ShortName, brand.SupportURL,
		brand.LogoAssetID, brand.LogoDarkAssetID, brand.IconAssetID, brand.Revision, actor, at, *brand.ID)

	return err
}

// ownBrand notes when an account first had a brand or a portal address. Its organizations are
// then left out of product analytics until they choose otherwise (spec 055), also after the
// brand or the address is gone: their people know the product under the customer's name.
func ownBrand(ctx context.Context, account int64) error {
	_, err := db.Exec(ctx, `update public.billing_accounts set branded_at = ? where id = ? and branded_at is null`,
		date.Now(ctx).UTC().Truncate(time.Second), account)

	return err
}

func storeBrandImage(r *web.Request, found *account) *web.Response {
	fields := input.Form(r)
	if invalid := rules.Validate(fields, [][2]string{{"image", "required|file"}}); invalid.Any() {
		return invalid.Response()
	}
	given, _ := fields.Get("image")
	role := r.PathValue("role")
	user := authentication.Current(r)
	var asset int64
	err := db.Transaction(r, func(ctx context.Context) error {
		var err error
		asset, err = branding.StoreImage(ctx, given.(*rules.Upload), role, branding.ImageOwner{BillingAccount: &found.ID}, &user.ID)

		return err
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return swapBrandImage(r, found, role, &asset)
}

// brandImageColumns are the brand's columns for each role (Brand::IMAGE_COLUMNS).
var brandImageColumns = map[string]string{branding.RoleLogo: "logo_asset_id", branding.RoleLogoDark: "logo_dark_asset_id", branding.RoleIcon: "icon_asset_id"}

// swapBrandImage is Brands::swapImage: the brand shows the new image, or none, and the
// one it replaces is retired. Nothing changes when there was no image and none is set.
func swapBrandImage(r *web.Request, found *account, role string, asset *int64) *web.Response {
	user := authentication.Current(r)
	var brand *brandRow
	err := db.Transaction(r, func(ctx context.Context) error {
		var err error
		if brand, err = lockedBrand(ctx, found.ID); err != nil {
			return err
		}
		var previous *int64
		switch role {
		case branding.RoleLogo:
			previous, brand.LogoAssetID = brand.LogoAssetID, asset
		case branding.RoleLogoDark:
			previous, brand.LogoDarkAssetID = brand.LogoDarkAssetID, asset
		default:
			previous, brand.IconAssetID = brand.IconAssetID, asset
		}
		if asset == nil && previous == nil {
			return nil
		}
		if err := saveBrand(ctx, brand, user.ID); err != nil {
			return err
		}
		if err := branding.RetireImage(ctx, previous); err != nil {
			return err
		}
		change := "set"
		if asset == nil {
			change = "removed"
		}

		return audit.Record(ctx, audit.Entry{
			Action:  "brand.image_changed",
			Actor:   &user.ID,
			Subject: &audit.Subject{Type: accountClass, ID: found.ID, UUID: found.UUID, Name: found.Name},
			Details: map[string]any{"image": role, "change": change},
		})
	})
	if err != nil {
		return web.Fail(err)
	}

	return brandAnswer(r, brand)
}

func brandAnswer(r *web.Request, brand *brandRow) *web.Response {
	view, err := brandView(r, r.Root(), brand)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]*BrandView{"data": view})
}
