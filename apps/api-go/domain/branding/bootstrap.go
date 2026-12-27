package branding

import (
	"context"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/settings"
)

// What a host that is not the platform's own portal is given before the app starts
// (spec 036, contracts/portal-bootstrap.md): `runtime-config.js`, the web app manifest
// and the icons. Public. The PHP application's PortalBootstrap and its controller.
//
// PHP remembers an address it looked up for 30 seconds; this build looks it up on
// every request, so a suspended or released address stops at once instead of within
// a minute.

// Icons are the fixed icon paths the manifest, the page and notifications name, and
// the icon size behind each (PortalBootstrap::ICONS).
var Icons = map[string]string{
	"pwa-64x64.png":                "64",
	"pwa-192x192.png":              "192",
	"pwa-512x512.png":              "512",
	"maskable-icon-512x512.png":    "maskable",
	"apple-touch-icon-180x180.png": "180",
}

// platformFiles is where the portal's proxy keeps the build's own files, for an icon
// a brand does not have (deploy/docker/portal/nginx.conf).
const platformFiles = "/platform-files/"

// manifestIcon is one of the build's manifest icons.
type manifestIcon struct{ src, sizes, purpose string }

// The web app manifest the portal's build writes (apps/portal/vite.config.ts), the
// PHP application's `branding.manifest`.
var manifestIcons = []manifestIcon{
	{"pwa-64x64.png", "64x64", ""},
	{"pwa-192x192.png", "192x192", ""},
	{"pwa-512x512.png", "512x512", ""},
	{"maskable-icon-512x512.png", "512x512", "maskable"},
}

func manifestOf(name, shortName string) *php.Object {
	manifest := php.NewObject()
	for _, field := range [][2]string{
		{"name", name}, {"short_name", shortName}, {"description", "Monitor devices, dashboards and alerts."},
		{"id", "/"}, {"start_url", "/"}, {"scope", "/"}, {"display", "standalone"},
		{"background_color", "#f3f4f6"}, {"theme_color", "#f3f4f6"}, {"lang", "en"},
	} {
		manifest.Set(field[0], field[1])
	}
	icons := php.List{}
	for _, icon := range manifestIcons {
		entry := php.NewObject()
		entry.Set("src", icon.src)
		entry.Set("sizes", icon.sizes)
		entry.Set("type", "image/png")
		if icon.purpose != "" {
			entry.Set("purpose", icon.purpose)
		}
		icons = append(icons, entry)
	}
	manifest.Set("icons", icons)

	return manifest
}

// bootBrand is an address's brand as the bootstrap reads it.
type bootBrand struct {
	ProductName *string `db:"product_name"`
	ShortName   *string `db:"short_name"`
	SupportURL  *string `db:"support_url"`
	Logo        *int64  `db:"logo_asset_id"`
	LogoDark    *int64  `db:"logo_dark_asset_id"`
	Icon        *int64  `db:"icon_asset_id"`
}

// bootAsset is a brand image as the bootstrap names and serves it.
type bootAsset struct {
	ID          int64  `db:"id"`
	UUID        string `db:"uuid"`
	ContentHash string `db:"content_hash"`
	Role        string `db:"role"`
	Variants    string `db:"variants"`
}

// key is the asset's public name: its UUID, then the start of its content hash.
func (a *bootAsset) key() string {
	return a.UUID + a.ContentHash[:min(hashLength, len(a.ContentHash))]
}

// served is the address that serves the portal on a host, or nil
// (PortalAddresses::resolve): one whose state serves and whose account's plan allows
// it. Nil while portal addresses are off.
func served(ctx context.Context, deployment *settings.Settings, host string) (*Address, error) {
	if !deployment.AddressesEnabled {
		return nil, nil
	}
	host = Host(host)
	if host == "" || len(host) > 253 {
		return nil, nil
	}
	found, err := db.Select[Address](ctx, `select `+AddressColumns+` from public.portal_addresses where host = ? limit 1`, host)
	if err != nil || len(found) == 0 || !found[0].Serving() {
		return nil, err
	}
	allowed, err := AllowsAddress(ctx, &found[0])
	if err != nil || !allowed {
		return nil, err
	}

	return &found[0], nil
}

// movedTo is where a renamed name sends its visitors for 30 days after the rename, or
// nil (PortalAddresses::redirectFor).
func movedTo(ctx context.Context, deployment *settings.Settings, host string) (*Address, error) {
	if !deployment.AddressesEnabled {
		return nil, nil
	}
	found, err := db.Select[Address](ctx, `select `+qualifiedColumns("target")+`
		  from public.portal_addresses old
		  join public.portal_addresses target on target.id = old.redirect_to_id
		 where old.host = ? and old.state = 'released' and old.redirect_to_id is not null and old.released_at > ?
		 limit 1`, Host(host), date.Now(ctx).AddDate(0, 0, -holdDays))
	if err != nil || len(found) == 0 || !found[0].Serving() {
		return nil, err
	}
	allowed, err := AllowsAddress(ctx, &found[0])
	if err != nil || !allowed {
		return nil, err
	}

	return &found[0], nil
}

// qualifiedColumns are AddressColumns read from the named table.
func qualifiedColumns(table string) string {
	columns := strings.Split(AddressColumns, ",")
	for i, column := range columns {
		column = strings.TrimSpace(column)
		if name, cast, isCast := strings.Cut(column, "::"); isCast {
			columns[i] = table + "." + name + "::" + cast
		} else {
			columns[i] = table + "." + column
		}
	}

	return strings.Join(columns, ", ")
}

// brandOf is the address's account's brand while it is in effect: it has a product
// name and the account's plan allows branding (Brands::inEffect). Nil otherwise.
func brandOf(ctx context.Context, address *Address) (*bootBrand, error) {
	if address.BillingAccountID == nil {
		return nil, nil
	}
	found, err := db.Select[bootBrand](ctx, `select product_name, short_name, support_url, logo_asset_id, logo_dark_asset_id, icon_asset_id
		from public.brands where billing_account_id = ? limit 1`, *address.BillingAccountID)
	if err != nil || len(found) == 0 || found[0].ProductName == nil {
		return nil, err
	}
	allowed, err := Allows(ctx, *address.BillingAccountID, "branding")
	if err != nil || !allowed {
		return nil, err
	}

	return &found[0], nil
}

// shortNameOf is the brand's short name, else its product name cut to 12 columns.
func shortNameOf(brand *bootBrand) string {
	if brand.ShortName != nil {
		return *brand.ShortName
	}

	return php.Limit(*brand.ProductName, 12)
}

// assetsOf reads brand images by id.
func assetsOf(ctx context.Context, ids ...*int64) (map[int64]*bootAsset, error) {
	wanted := []int64{}
	for _, id := range ids {
		if id != nil {
			wanted = append(wanted, *id)
		}
	}
	assets := map[int64]*bootAsset{}
	if len(wanted) == 0 {
		return assets, nil
	}
	rows, err := db.Select[bootAsset](ctx, `select id, uuid::text as uuid, content_hash, role, variants::text as variants
		from public.brand_assets where id in (?)`, db.In(wanted))
	for i := range rows {
		assets[rows[i].ID] = &rows[i]
	}

	return assets, err
}

// RuntimeConfig answers `GET /v1/portal/runtime-config.js` (`v1.portal.runtime-config`):
// the one statement the portal's first script reads its host's settings and brand
// from. Never cached: it is how a suspended or released address stops.
func RuntimeConfig(r *web.Request) *web.Response {
	config, err := runtimeConfigOf(r)
	if err != nil {
		return web.Fail(err)
	}

	return web.Text("window.__IOT_CONFIG__ = "+scriptJSON(config)+";\n").
		WithHeader("Content-Type", "application/javascript; charset=utf-8").
		WithHeader("Cache-Control", "no-store, private").
		WithHeader("X-Content-Type-Options", "nosniff")
}

func runtimeConfigOf(r *web.Request) (*php.Object, error) {
	deployment := settings.From(r)
	config := php.NewObject()
	address, err := served(r, deployment, r.Host)
	if err != nil {
		return nil, err
	}
	if address == nil {
		moved, err := movedTo(r, deployment, r.Host)
		if err != nil {
			return nil, err
		}
		// Nothing about the deployment is told to a host that is not in use.
		for _, key := range []string{"VITE_API_URL", "VITE_PORTAL_URL", "VITE_ADMIN_URL", "VITE_MAP_STYLE_URL"} {
			config.Set(key, "")
		}
		config.Set("environment", deployment.Environment)
		state := php.NewObject()
		if moved == nil {
			state.Set("state", "not_in_use")
		} else {
			state.Set("state", "moved")
			state.Set("to", PortalURL(deployment, moved.Host))
		}
		config.Set("address", state)
		config.Set("sign_up", false)

		return config, nil
	}

	// A custom domain serves the API on its own host; a name calls the platform's.
	root := ""
	if address.Kind != "domain" && !deployment.SameOriginNames {
		root = strings.TrimRight(deployment.AppURL, "/")
	}
	config.Set("VITE_API_URL", root)
	config.Set("VITE_PORTAL_URL", PortalURL(deployment, address.Host))
	// The admin app stays on the platform's domain and is never named on an address.
	config.Set("VITE_ADMIN_URL", "")
	platform := platformsettings.Effective(r)
	config.Set("VITE_MAP_STYLE_URL", platform.MapStyleURL)
	config.Set("environment", deployment.Environment)
	shown := php.NewObject()
	shown.Set("kind", address.Kind)
	shown.Set("host", address.Host)
	shown.Set("state", address.State)
	config.Set("address", shown)

	brand, err := brandOf(r, address)
	if err != nil {
		return nil, err
	}
	if brand == nil {
		config.Set("brand", nil)
	} else {
		assets, err := assetsOf(r, brand.Logo, brand.LogoDark, brand.Icon)
		if err != nil {
			return nil, err
		}
		image := func(id *int64, variant string) php.Value {
			if id == nil || assets[*id] == nil {
				return nil
			}
			asset := assets[*id]
			if variant == "" {
				variant = "logo"
				if asset.Role == "icon" {
					variant = "512"
				}
			}

			return root + "/api/v1/brand-assets/" + asset.key() + "/" + variant
		}
		hidden, err := Allows(r, *address.BillingAccountID, "hide_powered_by")
		if err != nil {
			return nil, err
		}
		shownBrand := php.NewObject()
		shownBrand.Set("product_name", *brand.ProductName)
		shownBrand.Set("short_name", shortNameOf(brand))
		shownBrand.Set("support_url", textOrNull(brand.SupportURL))
		shownBrand.Set("logo", image(brand.Logo, ""))
		shownBrand.Set("logo_dark", image(brand.LogoDark, ""))
		shownBrand.Set("icon", image(brand.Icon, "192"))
		shownBrand.Set("touch_icon", image(brand.Icon, "180"))
		switch {
		case hidden:
			shownBrand.Set("powered_by", nil)
			shownBrand.Set("powered_by_url", nil)
		case platform.PlatformSite == "":
			shownBrand.Set("powered_by", platform.PlatformName)
			shownBrand.Set("powered_by_url", nil)
		default:
			shownBrand.Set("powered_by", platform.PlatformName)
			shownBrand.Set("powered_by_url", platform.PlatformSite)
		}
		config.Set("brand", shownBrand)
	}
	// The platform's wordmark stands in for an account with no brand in effect.
	config.Set("platform_name", platform.PlatformName)
	config.Set("sign_up", false)

	return config, nil
}

func textOrNull(text *string) php.Value {
	if text == nil {
		return nil
	}

	return *text
}

// scriptJSON is `json_encode` with JSON_HEX_TAG, JSON_HEX_AMP, JSON_HEX_APOS,
// JSON_HEX_QUOT and JSON_UNESCAPED_SLASHES: nothing in a product name can close the
// script it sits in.
func scriptJSON(value php.Value) string {
	encoded := php.EncodeStored(value, true)
	var out strings.Builder
	for i := 0; i < len(encoded); i++ {
		switch c := encoded[i]; {
		case c == '\\' && i+1 < len(encoded):
			if encoded[i+1] == '"' {
				out.WriteString(`\u0022`)
			} else {
				out.WriteByte(c)
				out.WriteByte(encoded[i+1])
			}
			i++
		case c == '<':
			out.WriteString(`\u003C`)
		case c == '>':
			out.WriteString(`\u003E`)
		case c == '&':
			out.WriteString(`\u0026`)
		case c == '\'':
			out.WriteString(`\u0027`)
		default:
			out.WriteByte(c)
		}
	}

	return out.String()
}

// Manifest answers `GET /v1/portal/manifest.webmanifest` (`v1.portal.manifest`): the
// build's manifest under the brand's name, so the installed app is the brand's. 404
// for a host that is not in use.
func Manifest(r *web.Request) *web.Response {
	address, err := served(r, settings.From(r), r.Host)
	if err != nil {
		return web.Fail(err)
	}
	if address == nil {
		return api.Message(404, "")
	}
	brand, err := brandOf(r, address)
	if err != nil {
		return web.Fail(err)
	}
	name, short := "IoT OS", "IoT OS"
	if brand != nil {
		name, short = *brand.ProductName, shortNameOf(brand)
	}

	return web.Text(php.EncodeFlags(manifestOf(name, short), true, true)).
		WithHeader("Content-Type", "application/manifest+json").
		WithHeader("Cache-Control", "no-cache, private").
		WithHeader("X-Content-Type-Options", "nosniff")
}

// Icon answers `GET /v1/portal/icons/{name}` (`v1.portal.icons`): the brand's icon at
// one of the five fixed paths. A brand without one gets the platform's own file, which
// only the portal's proxy holds: it is told to send it.
func Icon(r *web.Request) *web.Response {
	name := r.PathValue("name")
	size, known := Icons[name]
	address, err := served(r, settings.From(r), r.Host)
	if err != nil {
		return web.Fail(err)
	}
	if !known || address == nil {
		return api.Message(404, "")
	}
	brand, err := brandOf(r, address)
	if err != nil {
		return web.Fail(err)
	}
	var res *web.Response
	if brand != nil && brand.Icon != nil {
		assets, err := assetsOf(r, brand.Icon)
		if err != nil {
			return web.Fail(err)
		}
		if asset := assets[*brand.Icon]; asset != nil {
			if res, err = imageResponse(r, asset.Variants, size); err != nil {
				return web.Fail(err)
			}
		}
	}
	if res == nil {
		return web.NoContent().WithHeader("X-Accel-Redirect", platformFiles+name)
	}

	// The path stays while the brand's icon changes, so this is not kept for long.
	return res.WithHeader("Cache-Control", "max-age=3600, public")
}
