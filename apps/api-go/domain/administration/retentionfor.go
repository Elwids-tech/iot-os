package administration

import (
	"context"

	"app/domain/organizations"
)

// EffectiveRetention is RetentionService::effective for an organization: the retention
// in effect and where it comes from, without the inspection's cleanup history. A
// device's page shows it.
type EffectiveRetention struct {
	Days             int               `json:"days"`
	Source           string            `json:"source"`
	OverrideDays     *int              `json:"override_days"`
	Revision         int               `json:"revision"`
	PlatformDays     int               `json:"platform_days"`
	DefaultDays      int               `json:"default_days"`
	BillingDays      *int              `json:"billing_days"`
	PendingReduction *PendingReduction `json:"pending_reduction"`
	Cutoff           string            `json:"cutoff"`
	CleanupDays      int               `json:"cleanup_days"`
}

// EffectiveRetentionOf is RetentionService::effective($organization) for the
// organization with this id.
func EffectiveRetentionOf(ctx context.Context, organization int64) (EffectiveRetention, error) {
	found, err := organizations.ByID(ctx, organization)
	if err != nil {
		return EffectiveRetention{}, err
	}
	in, err := effectiveRetention(ctx, found)
	if err != nil {
		return EffectiveRetention{}, err
	}

	return EffectiveRetention{
		Days: in.Days, Source: in.Source, OverrideDays: in.OverrideDays, Revision: in.Revision, PlatformDays: in.PlatformDays,
		DefaultDays: in.DefaultDays, BillingDays: in.BillingDays, PendingReduction: in.PendingReduction, Cutoff: in.Cutoff, CleanupDays: in.CleanupDays,
	}, nil
}
