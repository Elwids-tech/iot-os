package branding

import (
	"context"
	"encoding/json"

	"go.laravel.com/db"
	"go.laravel.com/storage"
)

// LogoOf is the picture an organization shows on a light page: its own logo, else the logo of
// its billing account's brand while that is in effect, else nil (docs/features/branding.md).
func LogoOf(ctx context.Context, organization int64) (*int64, error) {
	row, err := db.SelectOne[struct {
		LogoAssetID      *int64
		BillingAccountID *int64
	}](ctx, `select logo_asset_id, billing_account_id from public.organizations where id = ?`, organization)
	if err != nil || row.LogoAssetID != nil || row.BillingAccountID == nil {
		return row.LogoAssetID, err
	}
	brands, err := InEffect(ctx, []int64{*row.BillingAccountID})
	if err != nil {
		return nil, err
	}

	return brands[*row.BillingAccountID].LogoAssetID, nil
}

// LogoFile is the PNG of a logo.
func LogoFile(ctx context.Context, asset int64) ([]byte, error) {
	stored, err := db.SelectOne[string](ctx, `select variants::text from public.brand_assets where id = ?`, asset)
	if err != nil {
		return nil, err
	}
	var variants map[string]variant
	if err := json.Unmarshal([]byte(stored), &variants); err != nil {
		return nil, err
	}

	return storage.Use(imagesDisk).Get(ctx, variants[RoleLogo].Path)
}
