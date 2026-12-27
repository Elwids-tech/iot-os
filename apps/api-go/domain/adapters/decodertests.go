package adapters

import (
	"context"
	"errors"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authorization"
	"app/support/api"
	"app/support/input"
	"app/support/manager"
	"app/support/php"
	"app/support/rules"
)

// A draft's decoder run against its samples (spec 041, Part 13i): AdapterController::test
// with AdapterService::test. The adapter manager runs the code; the result is kept on
// the revision it tested, which a deployment then requires to have passed.

var errTestNotWhole = errors.New("AdapterService::test(): Argument #2 ($expected) must be of type int")

var errRevisionGone = errors.New("Attempt to read property \"content_hash\" on null")

// Allowed is the adapter controllers' `authorize` for another domain's handler on a
// data source's route: nil means go on.
func Allowed(r *web.Request, permissions ...string) *web.Response {
	return allowed(r, "adapter", permissions...)
}

// TestAdapter answers POST .../device-adapters/{adapter}/test: the latest draft's
// decoder run against its samples, the result kept on that revision.
func TestAdapter(r *web.Request) *web.Response {
	if refused := allowed(r, "adapter", authorization.DeviceManage); refused != nil {
		return refused
	}
	adapter, err := pathAdapter(r)
	if err != nil {
		return failed(err)
	}
	fields := input.All(r)
	if invalid := rules.Validate(fields, [][2]string{{"draft_revision", "required|integer|min:1"}}); invalid.Any() {
		return invalid.Response()
	}
	expected, whole := fields.Values["draft_revision"].(php.Int)
	if !whole {
		return web.Fail(errTestNotWhole)
	}
	if adapter.DraftRevision != int64(expected) {
		return api.Message(http.StatusConflict, "Save and test the latest draft.")
	}
	ctx := r.Context()
	revision, err := currentRevision(ctx, adapter.ID)
	if err != nil {
		return web.Fail(err)
	}
	if revision == nil {
		return api.Message(http.StatusNotFound, "No query results for model ["+php.AdapterRevision+"].")
	}
	definition := stored(&revision.Definition)
	source := asObject(get(definition, "source"))
	var result php.Value
	if text(get(source, "type")) == "opcua" {
		// An OPC UA source is tested by its review check: every point found and read once.
		profile, err := artifactDefinition(ctx, adapter.ArtifactID)
		if err != nil {
			return failed(err)
		}
		checked, refused, err := checkPointMap(ctx, adapter.OrganizationID, adapter.ID, profile, source)
		if refused != nil || err != nil {
			return answered(refused, err)
		}
		result = checked
	} else {
		tested, refused, err := decoderRun(ctx, adapter.ArtifactID, definition)
		if refused != nil || err != nil {
			return answered(refused, err)
		}
		result = tested
	}

	var conflict bool
	err = db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.Select[int64](ctx, `select draft_revision from public.device_adapters where id = ? limit 1 for update`, adapter.ID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return &answer{status: http.StatusNotFound, message: "No query results for model [" + php.DeviceAdapter + "]."}
		}
		hash, err := db.Select[string](ctx, `select content_hash from public.device_adapter_revisions where id = ?`, revision.ID)
		if err != nil {
			return err
		}
		if len(hash) == 0 {
			return errRevisionGone
		}
		if locked[0] != int64(expected) || hash[0] != revision.ContentHash {
			conflict = true

			return nil
		}
		now := wall(nowIn(ctx))
		_, err = db.Exec(ctx, `update public.device_adapter_revisions set test_result = ?, tested_at = ?, updated_at = ? where id = ?`,
			php.EncodeStored(result, false), now, now, revision.ID)

		return err
	})
	if err != nil {
		return failed(err)
	}
	if conflict {
		return api.Message(http.StatusConflict, "The draft changed while tests ran.")
	}

	return data(result)
}

// artifactDefinition is the definition of a published device type revision, or nil.
func artifactDefinition(ctx context.Context, id int64) (php.Value, error) {
	profile, err := db.Select[string](ctx, `select definition::text from public.device_profile_artifacts where id = ?`, id)
	if err != nil || len(profile) == 0 {
		return nil, err
	}

	return decoded(&profile[0]), nil
}

// decoderRun is the adapter manager's run of a revision's decoder against its samples,
// with the device type it publishes.
func decoderRun(ctx context.Context, artifactID int64, definition *php.Object) (php.Value, *web.Response, error) {
	artifact, err := artifactDefinition(ctx, artifactID)
	if err != nil {
		return nil, nil, err
	}
	samples, _ := definition.Get("fixtures")
	body := php.NewObject()
	body.Set("code", get(definition, "code"))
	body.Set("fixtures", fixtureList(samples))
	body.Set("profile", artifact)

	return manager.Post(ctx, "/test", body)
}
