// Package branding reads the brands and logos a billing account and its organizations
// show (spec 036, ADR-050), as far as the ported operations need them.
package branding

import (
	"context"

	"go.laravel.com/db"
)

// Image is what clients get for a picture: where it is and its size.
type Image struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// Brand is a billing account's brand while it is in effect.
type Brand struct {
	BillingAccountID int64
	ProductName      string
	LogoAssetID      *int64
	LogoDarkAssetID  *int64
}

// InEffect reads the brands of billing accounts that are in effect: the brand has a
// product name and the account's `branding` allowance is on. The allowance is the
// account's override, else its open plan's, else off.
func InEffect(ctx context.Context, accounts []int64) (map[int64]Brand, error) {
	brands := map[int64]Brand{}
	if len(accounts) == 0 {
		return brands, nil
	}
	rows, err := db.Select[Brand](ctx, `
		select brand.billing_account_id, brand.product_name, brand.logo_asset_id, brand.logo_dark_asset_id
		  from public.brands brand
		  join public.billing_accounts account on account.id = brand.billing_account_id and account.deleted_at is null
		 where brand.billing_account_id in (?) and brand.product_name is not null
		   and 1 = case
		     when exists (select 1 from public.billing_allowance_overrides override
		                   where override.billing_account_id = account.id and override.kind = 'branding')
		       then (select override.value from public.billing_allowance_overrides override
		              where override.billing_account_id = account.id and override.kind = 'branding' limit 1)
		     else coalesce((select allowance.value from public.billing_plan_allowances allowance
		                     where allowance.kind = 'branding' and allowance.billing_plan_id = (
		                       select assignment.billing_plan_id from public.billing_plan_assignments assignment
		                        where assignment.billing_account_id = account.id and assignment.ended_at is null
		                        order by assignment.id limit 1)), 0)
		   end`, db.In(accounts))
	if err != nil {
		return nil, err
	}
	for _, brand := range rows {
		brands[brand.BillingAccountID] = brand
	}

	return brands, nil
}

// hashLength is how much of an asset's content hash its public key carries, so a
// replaced picture gets a new address.
const hashLength = 12

// Images reads assets as clients see them, by id. root is the address the request
// came to (`https://api.example.test`), which the picture's address starts with.
func Images(ctx context.Context, root string, ids []int64) (map[int64]*Image, error) {
	images := map[int64]*Image{}
	if len(ids) == 0 {
		return images, nil
	}
	rows, err := db.Select[struct {
		ID          int64
		UUID        string
		ContentHash string
		Role        string
		Variants    db.JSON[map[string]struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		}]
	}](ctx, `select id, uuid::text as uuid, content_hash::text as content_hash, role, variants
	           from public.brand_assets where id in (?)`, db.In(ids))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		variant := "logo"
		if row.Role == "icon" {
			variant = "512"
		}
		stored := row.Variants.V[variant]
		images[row.ID] = &Image{
			URL:    root + "/api/v1/brand-assets/" + row.UUID + row.ContentHash[:hashLength] + "/" + variant,
			Width:  stored.Width,
			Height: stored.Height,
		}
	}

	return images, nil
}

// Allows reports whether a billing account has an allowance: the account's override,
// else its open plan's, else not (the PHP application's Allowances::allows for an
// on-or-off kind).
func Allows(ctx context.Context, account int64, kind string) (bool, error) {
	found, err := db.Select[int](ctx, `
		select 1 from public.billing_accounts account
		 where account.id = ? and account.deleted_at is null
		   and 1 = case
		     when exists (select 1 from public.billing_allowance_overrides override
		                   where override.billing_account_id = account.id and override.kind = ?)
		       then (select override.value from public.billing_allowance_overrides override
		              where override.billing_account_id = account.id and override.kind = ? limit 1)
		     else coalesce((select allowance.value from public.billing_plan_allowances allowance
		                     where allowance.kind = ? and allowance.billing_plan_id = (
		                       select assignment.billing_plan_id from public.billing_plan_assignments assignment
		                        where assignment.billing_account_id = account.id and assignment.ended_at is null
		                        order by assignment.id limit 1)), 0)
		   end`, account, kind, kind, kind)

	return len(found) > 0, err
}
