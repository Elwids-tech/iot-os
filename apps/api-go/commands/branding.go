package commands

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"strconv"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"

	"app/domain/branding"
	"app/domain/brands"
	"app/support/settings"
)

// CheckPortalAddresses is the PHP application's `branding:check-addresses`.
type CheckPortalAddresses struct{}

func (*CheckPortalAddresses) Name() string { return "branding:check-addresses" }
func (*CheckPortalAddresses) Description() string {
	return "Check the DNS records of custom portal domains"
}

func (*CheckPortalAddresses) Run(ctx context.Context, c *console.Console) error {
	checked, changed, released, err := brands.CheckDue(ctx)
	if err != nil || !addressesOn(ctx) {
		return err
	}
	c.Info(fmt.Sprintf("Checked %d custom domains; %d changed state; %d released without their allowance.", checked, changed, released))

	return nil
}

func checkPortalAddresses(ctx context.Context) error {
	_, _, _, err := brands.CheckDue(ctx)

	return err
}

// PruneBrandAssets is the PHP application's `branding:prune-assets`.
type PruneBrandAssets struct{ now string }

func (*PruneBrandAssets) Name() string { return "branding:prune-assets" }
func (*PruneBrandAssets) Description() string {
	return "Delete brand images replaced more than a day ago"
}

func (p *PruneBrandAssets) Flags(flags *flag.FlagSet) {
	flags.StringVar(&p.now, "now", "", "Prune as of this `time` instead of now")
}

func (p *PruneBrandAssets) Run(ctx context.Context, c *console.Console) error {
	at, err := asOf(ctx, p.now)
	if err != nil {
		return err
	}
	deleted, err := branding.PruneImages(ctx, at.Add(-branding.ImagesKeep))
	if err != nil {
		return err
	}
	c.Info("Deleted " + strconv.Itoa(deleted) + " replaced or orphaned brand images.")

	return nil
}

func pruneBrandAssets(ctx context.Context) error {
	_, err := branding.PruneImages(ctx, date.Now(ctx).Add(-branding.ImagesKeep))

	return err
}

// ServingName is the PHP application's `branding:serving-name`, for the release check.
type ServingName struct{}

func (*ServingName) Name() string { return "branding:serving-name" }
func (*ServingName) Description() string {
	return "Print a claimed portal name that serves, and its certificate, for the release check"
}

func (*ServingName) Run(ctx context.Context, c *console.Console) error {
	found, err := brands.ServingName(ctx)
	if err != nil || found == nil {
		return err
	}
	var expires *string
	if found.ExpiresAt != nil {
		text := found.ExpiresAt.UTC().Format("2006-01-02T15:04:05-07:00")
		expires = &text
	}
	// json_encode's order and escaping: a host has no characters PHP escapes otherwise.
	line, err := json.Marshal(struct {
		Host     string  `json:"host"`
		Read     bool    `json:"certificate_read"`
		ExpireAt *string `json:"certificate_expires_at"`
	}{found.Host, found.CertificateRead, expires})
	if err != nil {
		return err
	}
	c.Line(string(line))

	return nil
}

// asOf is a command's `--now`, as Carbon reads the common forms, or the application's
// clock when it is empty.
func asOf(ctx context.Context, given string) (time.Time, error) {
	if given == "" {
		return date.Now(ctx), nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if at, err := time.ParseInLocation(layout, given, time.UTC); err == nil {
			return at, nil
		}
	}

	return time.Time{}, fmt.Errorf("--now: %q is not a time this command reads", given)
}

func addressesOn(ctx context.Context) bool { return settings.From(ctx).AddressesEnabled }
