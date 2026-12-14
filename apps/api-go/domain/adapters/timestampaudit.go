package adapters

import (
	"context"

	"go.laravel.com/db"

	"app/support/php"
)

// TimestampAudited is a deployed adapter whose readings become receipt-timed: its
// decoder's tested outputs carry no observedAt, and devices it installs have a
// location binding.
type TimestampAudited struct {
	OrganizationID int64
	UUID, Name     string
	Bindings       int64
}

// TimestampAudit is the PHP application's `adapters:timestamp-audit` (spec 020,
// FR-050): every adapter with an applied revision whose test outputs never name
// observedAt, with the location bindings of the devices its candidates install now.
func TimestampAudit(ctx context.Context) ([]TimestampAudited, error) {
	adapters, err := db.Select[struct {
		ID, OrganizationID int64
		UUID, Name         string
		TestResult         *string
	}](ctx, `select adapter.id, adapter.organization_id, adapter.uuid::text as uuid, adapter.name,
			(select revision.test_result::text from public.device_adapter_revisions revision where revision.uuid = adapter.applied_revision_uuid limit 1) as test_result
		from public.device_adapters adapter where adapter.applied_revision_uuid is not null order by adapter.id`)
	if err != nil {
		return nil, err
	}
	var found []TimestampAudited
	for _, adapter := range adapters {
		if adapter.TestResult == nil || !receiptTimed(*adapter.TestResult) {
			continue
		}
		counted, err := db.Select[int64](ctx, `select count(*) from public.device_location_bindings where device_id in (
				select installation.device_id from public.device_installations installation
				where installation.device_adapter_candidate_id in (select id from public.device_adapter_candidates where device_adapter_id = ?)
				and installation.ended_at is null)`, adapter.ID)
		if err != nil {
			return nil, err
		}
		if counted[0] > 0 {
			found = append(found, TimestampAudited{OrganizationID: adapter.OrganizationID, UUID: adapter.UUID, Name: adapter.Name, Bindings: counted[0]})
		}
	}

	return found, nil
}

// receiptTimed says a revision's test outputs are there and none sets observedAt
// (`collect($results)->pluck('output')->filter()`, then isset).
func receiptTimed(testResult string) bool {
	decoded, _ := php.Decode([]byte(testResult))
	result, _ := php.ObjectOf(decoded)
	if result == nil {
		return false
	}
	results, _ := php.ObjectOf(result.Values["results"])
	if results == nil {
		return false
	}
	outputs := 0
	for _, key := range results.Keys {
		item, _ := php.ObjectOf(results.Values[key])
		if item == nil {
			continue
		}
		output := item.Values["output"]
		if !truthy(output) {
			continue
		}
		outputs++
		if fields, isArray := php.ObjectOf(output); isArray && fields.Values["observedAt"] != nil {
			return false
		}
	}

	return outputs > 0
}
