package firmware

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authentication"
	"app/domain/branding"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
	"app/support/settings"
)

// The permissions these routes check (DeviceProfilePermission, DevicePermission).
const (
	permissionProfilesViewAny = "DeviceProfile.view-any"
	permissionProfilesView    = "DeviceProfile.view"
	permissionConnections     = "Device.manage-connections"
)

const gatewayClass = `App\Domain\Devices\Models\SparkplugGateway`

func registryOf(r *web.Request) registry {
	return registry{root: strings.TrimRight(settings.From(r).FirmwarePath, "/")}
}

// Targets answers `GET .../firmware/targets` (FirmwareTargetController::index): the
// targets a starter can be built for.
func Targets(r *web.Request) *web.Response {
	if refused := access.Authorize(r.Context(), permissionProfilesViewAny); refused != nil {
		return refused
	}
	available, err := registryOf(r).available()
	if err != nil {
		return web.Fail(err)
	}
	views := php.List{}
	for _, t := range available {
		views = append(views, t.view())
	}
	out := php.NewObject()
	out.Set("data", views)

	return answer(out)
}

func answer(value php.Value) *web.Response {
	return web.Text(string(php.Encode(value))).WithHeader("Content-Type", "application/json")
}

// Starter answers `POST .../firmware/starters` (FirmwareStarterController::store): a
// starter zipped, and for a gateway the selection saved.
func Starter(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	targets := registryOf(r)
	ids, err := targets.ids()
	if err != nil {
		return web.Fail(err)
	}
	fields := input.JSON(r)
	if invalid := starterInvalid(fields, ids, targets); invalid != nil {
		return invalid
	}
	role, _ := fields.Values["role"].(string)
	user := authentication.Current(r)

	var gateway *gatewayRow
	if uuid, _ := fields.Values["gateway_uuid"].(string); uuid != "" {
		found, err := db.Select[gatewayRow](ctx, `select gateway.id, gateway.uuid::text as uuid, adapter.name as adapter_name
			from public.sparkplug_gateways gateway
			left join lateral (select name from public.device_adapters where sparkplug_gateway_id = gateway.id order by id limit 1) adapter on true
			where gateway.uuid = ? and gateway.organization_id = ? limit 1`, uuid, in.OrganizationID)
		if err != nil {
			return web.Fail(err)
		}
		if len(found) == 0 {
			return api.Message(http.StatusNotFound, "No query results for model ["+gatewayClass+"].")
		}
		if refused := access.Authorize(ctx, permissionConnections); refused != nil {
			return refused
		}
		if found[0].AdapterName != nil {
			return api.Refused("gateway_uuid", `This gateway publishes for the device adapter "`+*found[0].AdapterName+`". It has no firmware.`)
		}
		gateway = &found[0]
	}
	if refused := access.Authorize(ctx, permissionProfilesView); refused != nil {
		return refused
	}
	var node *profileInput
	if uuid, _ := fields.Values["node_artifact_uuid"].(string); uuid != "" {
		loaded, refused, err := artifact(ctx, uuid, in.OrganizationID)
		if refused != nil || err != nil {
			return failed(refused, err)
		}
		node = loaded
	}
	var types []profileInput
	for _, item := range items(fields.Values["device_type_artifact_uuids"]) {
		loaded, refused, err := artifact(ctx, text(item), in.OrganizationID)
		if refused != nil || err != nil {
			return failed(refused, err)
		}
		types = append(types, *loaded)
	}
	target, err := targets.find(text(fields.Values["target"]))
	if err != nil {
		return web.Fail(err)
	}
	brand, err := brandName(ctx, in.OrganizationID)
	if err != nil {
		return web.Fail(err)
	}
	now := date.Now(ctx)
	made := builder{registry: targets, contracts: strings.TrimRight(settings.From(r).ContractsPath, "/"), brand: brand, now: now}
	built, err := made.build(*target, role, node, types)
	var refusal *refusal
	if errors.As(err, &refusal) {
		return api.Refused(refusal.field, refusal.message)
	}
	if err != nil {
		return web.Fail(err)
	}
	if gateway != nil {
		if err := saveSelection(ctx, gateway.ID, target.ID(), node, types, user.ID, now); err != nil {
			return web.Fail(err)
		}
	}
	rooted := make([]file, len(built.files))
	for i, f := range built.files {
		rooted[i] = file{built.root + "/" + f.path, f.contents}
	}

	return download(built.root+".zip", built.manifest, rooted, now)
}

func failed(refused *web.Response, err error) *web.Response {
	if refused != nil {
		return refused
	}

	return web.Fail(err)
}

type gatewayRow struct {
	ID          int64
	UUID        string
	AdapterName *string
}

// starterInvalid is FirmwareStarterRequest: its rules, its messages and its after hook,
// which runs whether the rules passed or not.
func starterInvalid(fields *php.Object, ids []string, targets registry) *web.Response {
	invalid := rules.Validate(fields, [][2]string{
		{"target", "required|string|in:" + strings.Join(ids, ",")},
		{"role", "required|in:direct,gateway"},
		{"node_artifact_uuid", "required_if:role,direct|nullable|uuid"},
		{"device_type_artifact_uuids", "prohibited_if:role,direct|required_if:role,gateway|array|min:1|max:" + strconv.Itoa(maxTypes)},
		{"device_type_artifact_uuids.*", "uuid|distinct"},
		{"gateway_uuid", "prohibited_if:role,direct|nullable|uuid"},
	})
	worded := &api.Invalid{}
	invalid.EachMessage(func(field, message string) {
		switch {
		case field == "target" && message == "The selected target is invalid.":
			message = "Choose one of the available firmware targets."
		case field == "device_type_artifact_uuids" && strings.HasSuffix(message, " must not have more than "+strconv.Itoa(maxTypes)+" items."):
			message = "A gateway starter holds at most " + strconv.Itoa(maxTypes) + " device types (IOTOS_MAX_DEVICE_TYPES)."
		case strings.HasPrefix(field, "device_type_artifact_uuids.") && strings.HasSuffix(message, " has a duplicate value."):
			message = "Each device type can appear only once."
		}
		worded.Add(field, message)
	})
	if id, isText := fields.Values["target"].(string); isText && id != "" {
		found, err := targets.find(id)
		if err != nil {
			return web.Fail(err)
		}
		role := fields.Values["role"]
		if found != nil {
			supported := false
			for _, allowed := range found.roles() {
				supported = supported || role == allowed
			}
			if !supported {
				worded.Add("role", found.Name()+" does not support the "+text(role)+" role.")
			}
		}
	}
	if worded.Any() {
		return worded.Response()
	}

	return nil
}

// artifact is StarterProfiles::artifact: a published revision of this organization's
// profile with every revision up to it. Another organization's or an unknown one is a
// 404.
func artifact(ctx context.Context, uuid string, organization int64) (*profileInput, *web.Response, error) {
	found, err := db.Select[struct {
		UUID           string
		ProfileID      int64
		ProfileUUID    string
		OrganizationID *int64
		Revision       int64
	}](ctx, `select artifact.uuid::text as uuid, profile.id as profile_id, profile.uuid::text as profile_uuid, profile.organization_id, artifact.revision
		from public.device_profile_artifacts artifact
		join public.device_profiles profile on profile.id = artifact.device_profile_id and profile.deleted_at is null
		where artifact.uuid = ? limit 1`, uuid)
	if err != nil {
		return nil, nil, err
	}
	if len(found) == 0 || found[0].OrganizationID == nil || *found[0].OrganizationID != organization {
		return nil, api.Message(http.StatusNotFound, ""), nil
	}
	if refused := access.Authorize(ctx, permissionProfilesView); refused != nil {
		return nil, refused, nil
	}
	loaded, err := revisionsOf(ctx, found[0].UUID, found[0].ProfileUUID, found[0].ProfileID, found[0].Revision)

	return loaded, nil, err
}

// revisionsOf is StarterProfiles::load: an artifact with every revision of its profile
// up to it.
func revisionsOf(ctx context.Context, artifactUUID, profileUUID string, profileID, upTo int64) (*profileInput, error) {
	rows, err := db.Select[struct {
		Revision   int64
		Definition string
	}](ctx, `select revision, definition::text as definition from public.device_profile_artifacts
		where device_profile_id = ? and revision <= ? order by revision`, profileID, upTo)
	if err != nil {
		return nil, err
	}
	loaded := &profileInput{ArtifactUUID: artifactUUID, ProfileUUID: profileUUID}
	for _, row := range rows {
		definition, _ := php.Decode([]byte(row.Definition))
		loaded.Revisions = append(loaded.Revisions, revision{Number: row.Revision, Definition: definition})
	}

	return loaded, nil
}

// saveSelection is FirmwareSelection::save: what the gateway's firmware was last built
// from.
func saveSelection(ctx context.Context, gateway int64, target string, node *profileInput, types []profileInput, user int64, now time.Time) error {
	selection := php.NewObject()
	selection.Set("format", php.Int(1))
	selection.Set("target", target)
	if node != nil {
		selection.Set("node_profile_uuid", node.ProfileUUID)
	} else {
		selection.Set("node_profile_uuid", nil)
	}
	profiles := php.List{}
	for _, typ := range types {
		profiles = append(profiles, typ.ProfileUUID)
	}
	selection.Set("device_profile_uuids", profiles)
	selection.Set("saved_by_user_id", php.Int(user))
	selection.Set("saved_at", now.UTC().Format("2006-01-02T15:04:05Z"))
	_, err := db.Exec(ctx, `update public.sparkplug_gateways set firmware_selection = ?::jsonb, updated_at = ? where id = ?`,
		php.EncodeStored(selection, false), now, gateway)

	return err
}

// brandName is Brands::nameFor: the organization's account's brand while it is in
// effect, else the platform's name.
func brandName(ctx context.Context, organization int64) (string, error) {
	accounts, err := db.Select[struct{ BillingAccountID *int64 }](ctx, `select billing_account_id from public.organizations where id = ?`, organization)
	if err != nil {
		return "", err
	}
	if len(accounts) > 0 && accounts[0].BillingAccountID != nil {
		brands, err := branding.InEffect(ctx, []int64{*accounts[0].BillingAccountID})
		if err != nil {
			return "", err
		}
		if brand, has := brands[*accounts[0].BillingAccountID]; has {
			return brand.ProductName, nil
		}
	}

	return platformsettings.Effective(ctx).PlatformName, nil
}

// download is FirmwareDownloads::response: the name, the manifest and the zip, never
// cached.
func download(filename string, manifest php.Value, files []file, now time.Time) *web.Response {
	archive, err := zipped(files, now.Add(-24*time.Hour))
	if err != nil {
		return web.Fail(err)
	}
	body := php.NewObject()
	body.Set("filename", filename)
	body.Set("manifest", manifest)
	body.Set("archive_base64", base64.StdEncoding.EncodeToString(archive))
	out := php.NewObject()
	out.Set("data", body)

	return answer(out).
		WithHeader("Cache-Control", "no-store, private").
		WithHeader("Pragma", "no-cache").
		WithHeader("X-Content-Type-Options", "nosniff")
}

// zipped is FirmwareArchive::zip: the files deflated in order, every entry dated a day
// back so a starter unpacked west of UTC holds no files from the future.
func zipped(files []file, at time.Time) ([]byte, error) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	stamp := at.UTC()
	stamp = time.Date(stamp.Year(), stamp.Month(), stamp.Day(), stamp.Hour(), stamp.Minute(), stamp.Second(), 0, time.UTC)
	for _, f := range files {
		header := &zip.FileHeader{Name: f.path, Method: zip.Deflate, Modified: stamp}
		entry, err := writer.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if _, err := entry.Write([]byte(f.contents)); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}

	return archive.Bytes(), nil
}
