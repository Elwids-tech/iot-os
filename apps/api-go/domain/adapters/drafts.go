package adapters

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/php"
)

// Draft is what the onboarding assistant's proposals read of a data source
// (OnboardingProposals::decide and ::renew).
type Draft struct {
	ID, OrganizationID, DraftRevision int64
	Name, Code, ArtifactUUID          string
	// Fixtures are `$adapter->fixtures` as the FixtureList cast reads them, Source
	// `$adapter->source` as the `array` cast does.
	Fixtures php.List
	Source   php.Value
}

// DraftOf reads a data source for a proposal, or nil when there is none.
func DraftOf(ctx context.Context, id int64) (*Draft, error) {
	a, err := adapterByID(ctx, id)
	if err != nil || a == nil {
		return nil, err
	}
	artifact, err := db.Select[string](ctx, `select uuid::text from public.device_profile_artifacts where id = ?`, a.ArtifactID)
	if err != nil {
		return nil, err
	}
	d := &Draft{ID: a.ID, OrganizationID: a.OrganizationID, DraftRevision: a.DraftRevision, Name: a.Name, Code: a.Code, Fixtures: php.List{}}
	if len(artifact) > 0 {
		d.ArtifactUUID = artifact[0]
	}
	if fixtures, ok := php.Decode([]byte(a.Fixtures)); ok {
		d.Fixtures = fixtureList(fixtures)
	}
	if source, ok := php.Decode([]byte(a.Source)); ok {
		d.Source = source
	}

	return d, nil
}

// SaveDraft is AdapterService::save for a proposal: a new data source when adapter is
// 0, else the draft saved again for the revision the proposal was made against. Its
// refusal is the answer PHP's abort gives; the caller rolls back with it.
func SaveDraft(ctx context.Context, organization int64, fields *php.Object, actor, adapter int64, expected php.Value) (int64, *web.Response, error) {
	var existing *adapterRow
	if adapter != 0 {
		found, err := adapterByID(ctx, adapter)
		if err != nil {
			return 0, nil, err
		}
		existing = found
	}

	return saveSource(ctx, organization, fields, actor, existing, expected)
}

// SyncSaved is the save's WebhookRoutes::syncLater, once the caller's transaction is
// committed.
func SyncSaved(ctx context.Context, id int64) error { return syncLater(ctx, id) }

// View is AdapterService::view.
func View(ctx context.Context, id int64) (*php.Object, error) {
	a, err := adapterByID(ctx, id)
	if err != nil || a == nil {
		return nil, err
	}

	return adapterView(ctx, a, nowIn(ctx))
}
