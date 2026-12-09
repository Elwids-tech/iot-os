package administration

import (
	"context"

	"app/domain/organizations"
)

// RetentionDays is the telemetry retention in effect for an organization now
// (RetentionService::effective's days), for a billing change that may shorten it.
func RetentionDays(ctx context.Context, organization *organizations.Organization) (int, error) {
	effective, err := effectiveRetention(ctx, organization)

	return effective.Days, err
}
