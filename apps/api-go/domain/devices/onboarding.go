package devices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/domain/broker"
	"app/domain/firmware"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// Device onboarding (OnboardingController): a setup that makes a device with the
// connection it publishes through, either its own Edge Node (direct) or a source behind
// an existing gateway; then the direct connection's broker access and its kit.

// stopped is an answer a request ends with, as `abort(...)` does inside a transaction.
type stopped struct{ response *web.Response }

func (s *stopped) Error() string { return "stopped" }

func stop(status int, message string) error {
	return &stopped{api.Message(status, message)}
}

const (
	artifactMissing   = `No query results for model [App\Domain\DeviceProfiles\Models\DeviceProfileArtifact].`
	gatewayMissing    = `No query results for model [App\Domain\Devices\Models\SparkplugGateway].`
	onboardingMissing = `No query results for model [App\Domain\Devices\Models\DeviceOnboarding].`
	provisionFailed   = "Connection setup could not reach the broker. Retry, or ask an administrator to check broker provisioning."
)

// onboardingRow is a DeviceOnboarding.
type onboardingRow struct {
	ID                 int64
	UUID               string
	OrganizationID     int64
	DeviceID           int64
	SparkplugGatewayID int64
	ArtifactID         int64
	Mode               string
	SourceDeviceID     string
	RequestHash        string
	ProvisionedAt      *time.Time
	Diagnostic         *string
}

const onboardingColumns = `id, uuid::text as uuid, organization_id, device_id, sparkplug_gateway_id, device_profile_artifact_id as artifact_id,
	mode, coalesce(source_device_id, '') as source_device_id, request_hash, provisioned_at, diagnostic`

func onboardingWhere(ctx context.Context, condition string, args ...any) (*onboardingRow, error) {
	return onboardingQuery(ctx, `select `+onboardingColumns+` from public.device_onboardings where `+condition+` order by id limit 1`, args...)
}

func onboardingQuery(ctx context.Context, query string, args ...any) (*onboardingRow, error) {
	found, err := db.Select[onboardingRow](ctx, query, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// pathDevice is the path's device, refused when it is another organization's, then the
// permission (DeviceAuthorization::authorize).
func pathDevice(r *web.Request, permission string) (*access.Device, *web.Response) {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return nil, refused
	}
	if refused := access.Authorize(r.Context(), permission); refused != nil {
		return nil, refused
	}

	return in.Device, nil
}

// onboardingShown is OnboardingController::view.
type onboardingShown struct {
	UUID           string          `json:"uuid"`
	Mode           string          `json:"mode"`
	SourceDeviceID string          `json:"source_device_id"`
	Provisioned    bool            `json:"provisioned"`
	Diagnostic     *string         `json:"diagnostic"`
	Device         json.RawMessage `json:"device"`
	Gateway        *Gateway        `json:"gateway"`
	Candidate      *Candidate      `json:"candidate"`
	Artifact       json.RawMessage `json:"artifact"`
	BrokerURL      string          `json:"broker_url"`
}

func onboardingView(ctx context.Context, in *access.Context, setup *onboardingRow) (*onboardingShown, error) {
	view := &onboardingShown{UUID: setup.UUID, Mode: setup.Mode, SourceDeviceID: setup.SourceDeviceID, Provisioned: setup.ProvisionedAt != nil,
		Diagnostic: setup.Diagnostic, BrokerURL: settings.From(ctx).BrokerPublicURL}
	device, err := deviceDetailJSON(ctx, in, setup.DeviceID)
	if err != nil {
		return nil, err
	}
	view.Device = device
	set, err := loadGateways(ctx, []int64{setup.SparkplugGatewayID})
	if err != nil {
		return nil, err
	}
	gateway, found := set.gateways[setup.SparkplugGatewayID]
	if !found {
		return nil, errors.New("the onboarding's gateway is missing")
	}
	view.Gateway = set.view(gateway, date.Now(ctx))
	sources, err := db.Select[sourceRow](ctx, `select `+sourceColumns+` from public.device_discovery_candidates source
		where source.sparkplug_gateway_id = ? and source.source_device_id = ? order by source.id limit 1`, setup.SparkplugGatewayID, setup.SourceDeviceID)
	if err != nil {
		return nil, err
	}
	if len(sources) > 0 {
		views, err := candidateViews(ctx, sources)
		if err != nil {
			return nil, err
		}
		view.Candidate = views[0]
	}
	artifacts, err := db.Select[struct {
		UUID           string
		Revision       int
		DefinitionHash string
		Definition     string
		Status         string
		CompiledAt     *time.Time
		ProfileUUID    string
	}](ctx, `select a.uuid::text as uuid, a.revision, a.definition_hash, a.definition::text as definition, a.status, a.compiled_at,
		p.uuid::text as profile_uuid
		from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id where a.id = ?`, setup.ArtifactID)
	if err != nil || len(artifacts) == 0 {
		return nil, errors.Join(err, errors.New("the onboarding's artifact is missing"))
	}
	row := artifacts[0]
	definition, _ := php.Decode([]byte(row.Definition))
	artifact := php.NewObject()
	artifact.Set("uuid", row.UUID)
	artifact.Set("revision", php.Int(row.Revision))
	artifact.Set("definition", definition)
	artifact.Set("definition_hash", row.DefinitionHash)
	artifact.Set("status", row.Status)
	artifact.Set("compiled_at", stampValue(row.CompiledAt))
	artifact.Set("profile_uuid", row.ProfileUUID)
	view.Artifact = php.Encode(artifact)

	return view, nil
}

// onboardingAnswer is `['data' => view]` at the status.
func onboardingAnswer(r *web.Request, setup *onboardingRow, status int) *web.Response {
	ctx := r.Context()
	view, err := onboardingView(ctx, access.In(ctx), setup)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(struct {
		Data *onboardingShown `json:"data"`
	}{view}).WithStatus(status)
}

// StoreOnboarding answers `POST .../device-onboardings`. A setup request is kept by its
// UUID, so a lost answer can be asked for again without another device or password.
func StoreOnboarding(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
		return refused
	}
	fields := input.JSON(r)
	sourceRule := "nullable|string|max:128|regex:/^[a-zA-Z0-9_.:-]+$/"
	if fields.Values["mode"] == "gateway" && fields.Values["source"] == nil {
		sourceRule = "required|" + sourceRule
	}
	if invalid := rules.Validate(fields, [][2]string{
		{"request_uuid", "required|uuid"},
		{"name", "required|string|max:255"},
		{"artifact_uuid", "required|uuid"},
		{"mode", "required|in:direct,gateway"},
		{"gateway_uuid", "required_if:mode,gateway|nullable|uuid"},
		{"source", "nullable|prohibited_unless:mode,gateway|prohibits:source_device_id|in:node"},
		{"source_device_id", sourceRule},
	}); invalid.Any() {
		return invalid.Response()
	}
	// The node's own metrics have no device ID; '' is how setups, candidates and
	// compiled sources name them.
	node := fields.Values["source"] == "node"
	mode, name, requestUUID, artifactUUID := text2(fields, "mode"), text2(fields, "name"), text2(fields, "request_uuid"), text2(fields, "artifact_uuid")
	if mode == "direct" {
		if refused := access.Authorize(ctx, authorization.DeviceConnections); refused != nil {
			return refused
		}
	}
	gatewayUUID := fields.Values["gateway_uuid"]
	var source php.Value = fields.Values["source_device_id"]
	if node {
		source = ""
	}
	hashed := sha256.Sum256([]byte(php.EncodeStored(php.List{name, artifactUUID, mode, gatewayUUID, source}, false)))
	hash := hex.EncodeToString(hashed[:])

	var setup *onboardingRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		// Serialize setup allocation per tenant.
		if _, err := db.Exec(ctx, `select id from public.organizations where id = ? for update`, in.OrganizationID); err != nil {
			return err
		}
		existing, err := onboardingWhere(ctx, `uuid::text = ?`, requestUUID)
		if err != nil {
			return err
		}
		if existing != nil {
			if existing.OrganizationID != in.OrganizationID {
				return stop(http.StatusNotFound, "")
			}
			if existing.RequestHash != hash {
				return stop(http.StatusConflict, "This setup request was already used. Resume that device or start a new setup.")
			}
			setup = existing

			return nil
		}
		artifacts, err := db.Select[struct {
			ID            int64
			UUID          string
			ProfileStatus string
		}](ctx, `select artifact.id, artifact.uuid::text as uuid, profile.status as profile_status from public.device_profile_artifacts artifact
			join public.device_profiles profile on profile.id = artifact.device_profile_id and profile.deleted_at is null
			where artifact.uuid::text = ? and profile.organization_id = ? order by artifact.id limit 1`, artifactUUID, in.OrganizationID)
		if err != nil {
			return err
		}
		if len(artifacts) == 0 {
			return stop(http.StatusNotFound, artifactMissing)
		}
		artifact := artifacts[0]
		if artifact.ProfileStatus == "archived" {
			return stop(http.StatusUnprocessableEntity, "This profile is archived. Restore it before using it.")
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		var gateway int64
		sourceID := ""
		if mode == "direct" {
			if gateway, err = directGateway(ctx, in, name, requestUUID, now); err != nil {
				return err
			}
		} else {
			found, err := db.Select[struct {
				ID         int64
				Status     string
				HasAdapter bool
			}](ctx, `select gateway.id, connection.status,
					exists (select 1 from public.device_adapters adapter where adapter.sparkplug_gateway_id = gateway.id) as has_adapter
				from public.sparkplug_gateways gateway join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
				where gateway.organization_id = ? and gateway.uuid::text = ? order by gateway.id limit 1`, in.OrganizationID, gatewayUUID)
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return stop(http.StatusNotFound, gatewayMissing)
			}
			if found[0].Status != "ready" {
				return stop(http.StatusUnprocessableEntity, "The selected gateway connection must be provisioned first.")
			}
			if found[0].HasAdapter {
				return stop(http.StatusUnprocessableEntity, "This gateway belongs to a device adapter. Activate its sources from the adapter.")
			}
			gateway = found[0].ID
			if !node {
				sourceID = text2(fields, "source_device_id")
			}
			taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_onboardings
				where sparkplug_gateway_id = ? and source_device_id = ? and released_at is null)`, gateway, sourceID)
			if err != nil {
				return err
			}
			if taken {
				if node {
					return stop(http.StatusConflict, "This gateway's own metrics already have a setup. Resume its existing device.")
				}

				return stop(http.StatusConflict, "This gateway device already has a setup. Resume its existing device.")
			}
			reserved, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.devices where reserved_source_uuid = (
				select uuid from public.device_discovery_candidates where sparkplug_gateway_id = ? and source_device_id = ? order by id limit 1))`, gateway, sourceID)
			if err != nil {
				return err
			}
			if reserved {
				return stop(http.StatusConflict, "This source is already assigned to another device.")
			}
		}
		draft := php.NewObject()
		draft.Set("artifact_uuid", artifact.UUID)
		draft.Set("candidate_uuid", nil)
		draft.Set("birth_revision", nil)
		draft.Set("mappings", php.List{})
		device, err := db.SelectOne[struct {
			ID   int64
			UUID string
		}](ctx, `insert into public.devices (uuid, organization_id, name, code, created_by, updated_by, draft, created_at, updated_at)
			values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid`,
			in.OrganizationID, name, "device-"+requestUUID, in.User.ID, in.User.ID, php.EncodeStored(draft, false), now, now)
		if err != nil {
			return err
		}
		var provisioned *time.Time
		if mode == "gateway" {
			provisioned = &now
		}
		if _, err := db.Exec(ctx, `insert into public.device_onboardings (uuid, organization_id, device_id, sparkplug_gateway_id,
				device_profile_artifact_id, mode, source_device_id, request_hash, provisioned_at, created_at, updated_at)
			values (?::uuid, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			requestUUID, in.OrganizationID, device.ID, gateway, artifact.ID, mode, sourceID, hash, provisioned, now, now); err != nil {
			return err
		}
		details := map[string]any{"mode": mode}
		if node {
			details["source"] = "node"
		}
		organization := in.OrganizationID
		if err := audit.Record(ctx, audit.Entry{Action: "device.onboarding.started", Organization: &organization, Actor: &in.User.ID,
			SubjectUUID: device.UUID, Details: details}); err != nil {
			return err
		}
		setup, err = onboardingWhere(ctx, `uuid::text = ?`, requestUUID)

		return err
	})
	var halt *stopped
	if errors.As(err, &halt) {
		return halt.response
	}
	if err != nil {
		return web.Fail(err)
	}

	return onboardingAnswer(r, setup, http.StatusCreated)
}

// directGateway is a direct device's own Edge Node, on the organization's shared
// connection for direct devices.
func directGateway(ctx context.Context, in *access.Context, name, requestUUID string, now time.Time) (int64, error) {
	organizationUUID, err := db.SelectOne[string](ctx, `select uuid::text from public.organizations where id = ?`, in.OrganizationID)
	if err != nil {
		return 0, err
	}
	group := "onboarding-" + organizationUUID
	connections, err := db.Select[struct {
		ID             int64
		OrganizationID int64
	}](ctx, `select id, organization_id from public.sparkplug_connections where group_id = ? order by id limit 1`, group)
	if err != nil {
		return 0, err
	}
	if len(connections) == 0 {
		password, err := crypt.EncryptString(ctx, str.Random(48))
		if err != nil {
			return 0, err
		}
		made, err := db.SelectOne[int64](ctx, `insert into public.sparkplug_connections (uuid, organization_id, name, group_id, host_id, username, password, created_at, updated_at)
			values (gen_random_uuid(), ?, 'Direct device connections', ?, ?, ?, ?, ?, ?) returning id`,
			in.OrganizationID, group, "iot-onboarding-"+organizationUUID, "host-"+str.UUID(), password, now, now)
		if err != nil {
			return 0, err
		}
		connections = append(connections, struct {
			ID             int64
			OrganizationID int64
		}{made, in.OrganizationID})
	}
	if connections[0].OrganizationID != in.OrganizationID {
		return 0, stop(http.StatusConflict, "")
	}
	password, err := crypt.EncryptString(ctx, str.Random(48))
	if err != nil {
		return 0, err
	}

	return db.SelectOne[int64](ctx, `insert into public.sparkplug_gateways (uuid, organization_id, sparkplug_connection_id, name, edge_node_id, username, password, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
		in.OrganizationID, connections[0].ID, name, "device-"+requestUUID, "edge-"+str.UUID(), password, now, now)
}

func text2(fields *php.Object, name string) string {
	value, _ := fields.Values[name].(string)

	return value
}

// ShowOnboarding answers `GET .../devices/{device}/onboarding`: the device's setup, or
// null.
func ShowOnboarding(r *web.Request) *web.Response {
	device, refused := pathDevice(r, authorization.DeviceView)
	if refused != nil {
		return refused
	}
	setup, err := onboardingWhere(r.Context(), `device_id = ?`, device.ID)
	if err != nil {
		return web.Fail(err)
	}
	if setup == nil {
		return web.Text(`{"data":null}`).WithHeader("Content-Type", "application/json")
	}

	return onboardingAnswer(r, setup, http.StatusOK)
}

// ProvisionOnboarding answers `POST .../devices/{device}/onboarding/provision`: a direct
// device's connection and Edge Node are given their broker access. When broker-admin
// cannot do it, the setup keeps a diagnostic and the answer is 202.
func ProvisionOnboarding(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	device, refused := pathDevice(r, authorization.DeviceConnections)
	if refused != nil {
		return refused
	}
	lifecycle, err := db.SelectOne[string](ctx, `select lifecycle from public.devices where id = ?`, device.ID)
	if err != nil {
		return web.Fail(err)
	}
	if lifecycle == "archived" {
		return api.Message(http.StatusUnprocessableEntity, "Archived devices are read-only.")
	}
	setup, err := onboardingWhere(ctx, `device_id = ?`, device.ID)
	if err != nil {
		return web.Fail(err)
	}
	if setup == nil {
		return api.Message(http.StatusNotFound, onboardingMissing)
	}
	if setup.Mode != "direct" {
		return api.Message(http.StatusUnprocessableEntity, "The existing gateway is managed separately.")
	}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := onboardingQuery(ctx, `select `+onboardingColumns+` from public.device_onboardings where id = ? for update`, setup.ID)
		if err != nil || locked == nil {
			return errors.Join(err, errors.New("the onboarding is gone"))
		}
		if locked.ProvisionedAt != nil {
			return nil
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if failure := provisionDirect(ctx, in, device.UUID, locked.SparkplugGatewayID, locked.ID, now); failure != nil {
			// The request bodies hold MQTT credentials: nothing is reported.
			_, err := db.Exec(ctx, `update public.device_onboardings set diagnostic = ?, updated_at = ? where id = ?`, provisionFailed, now, locked.ID)

			return err
		}

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	if setup, err = onboardingWhere(ctx, `id = ?`, setup.ID); err != nil {
		return web.Fail(err)
	}
	status := http.StatusAccepted
	if setup.ProvisionedAt != nil {
		status = http.StatusOK
	}

	return onboardingAnswer(r, setup, status)
}

// provisionDirect gives the connection its access when it has none yet, then the Edge
// Node; what failed is returned, after what succeeded is kept.
func provisionDirect(ctx context.Context, in *access.Context, deviceUUID string, gatewayID, setupID int64, now time.Time) error {
	gateways, err := db.Select[struct {
		ConnectionID       int64
		ConnectionUUID     string
		ConnectionStatus   string
		ConnectionUsername string
		ConnectionPassword string
		GroupID            string
		HostID             string
		EdgeNodeID         string
		Username           *string
		Password           *string
	}](ctx, `select connection.id as connection_id, connection.uuid::text as connection_uuid, connection.status as connection_status,
			connection.username as connection_username, connection.password as connection_password, connection.group_id, connection.host_id,
			gateway.edge_node_id, gateway.username, gateway.password
		from public.sparkplug_gateways gateway join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
		where gateway.id = ?`, gatewayID)
	if err != nil || len(gateways) == 0 {
		return errors.Join(err, errors.New("the onboarding's gateway is missing"))
	}
	if _, err := db.Exec(ctx, `select id from public.sparkplug_connections where id = ? for update`, gateways[0].ConnectionID); err != nil {
		return err
	}
	g := gateways[0]
	if g.ConnectionStatus != "ready" {
		password, err := crypt.DecryptString(ctx, g.ConnectionPassword)
		if err != nil {
			return err
		}
		if err := broker.Connection(ctx, g.ConnectionUsername, password, g.GroupID, g.HostID); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `update public.sparkplug_connections set status = 'ready', diagnostic = null, updated_at = ? where id = ?`, now, g.ConnectionID); err != nil {
			return err
		}
		payload := php.NewObject()
		payload.Set("connection_uuid", g.ConnectionUUID)
		if err := enqueueDeviceMessage(ctx, "connection.changed.v1", payload, now); err != nil {
			return err
		}
	}
	var username, password string
	if g.Username != nil {
		username = *g.Username
	}
	if g.Password != nil {
		if password, err = crypt.DecryptString(ctx, *g.Password); err != nil {
			return err
		}
	}
	if err := broker.Gateway(ctx, username, password, g.GroupID, g.EdgeNodeID, g.HostID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.device_onboardings set provisioned_at = ?, diagnostic = null, updated_at = ? where id = ?`, now, now, setupID); err != nil {
		return err
	}
	organization := in.OrganizationID

	return audit.Record(ctx, audit.Entry{Action: "device.onboarding.provisioned", Organization: &organization, Actor: &in.User.ID, SubjectUUID: deviceUUID})
}

// connectionKit is the device's kit made, recorded as downloaded.
func connectionKit(r *web.Request) (*firmware.Kit, *web.Response) {
	ctx := r.Context()
	in := access.In(ctx)
	device, refused := pathDevice(r, authorization.DeviceConnections)
	if refused != nil {
		return nil, refused
	}
	setup, err := onboardingWhere(ctx, `device_id = ?`, device.ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	if setup == nil {
		return nil, api.Message(http.StatusNotFound, onboardingMissing)
	}
	kit, err := firmware.ConnectionKit(ctx, device.ID)
	if err != nil {
		return nil, firmware.Answer(err)
	}
	organization := in.OrganizationID
	if err := audit.Record(ctx, audit.Entry{Action: "device.connection-kit.downloaded", Organization: &organization, Actor: &in.User.ID,
		SubjectUUID: device.UUID}); err != nil {
		return nil, web.Fail(err)
	}

	return kit, nil
}

func private(response *web.Response) *web.Response {
	return response.WithHeader("Cache-Control", "no-store, private").WithHeader("Pragma", "no-cache").WithHeader("X-Content-Type-Options", "nosniff")
}

// OnboardingKit answers `POST .../devices/{device}/connection-kit`.
func OnboardingKit(r *web.Request) *web.Response {
	kit, refused := connectionKit(r)
	if refused != nil {
		return refused
	}
	data := php.NewObject()
	data.Set("filename", kit.Filename)
	data.Set("archive_base64", kit.ArchiveBase64)
	data.Set("config", kit.Config)
	data.Set("ca_certificate", kit.CA)
	out := php.NewObject()
	out.Set("data", data)

	return private(web.Text(string(php.Encode(out))).WithHeader("Content-Type", "application/json"))
}

// OnboardingArchive answers `GET .../devices/{device}/connection-kit/archive`: the kit's
// zip itself.
func OnboardingArchive(r *web.Request) *web.Response {
	kit, refused := connectionKit(r)
	if refused != nil {
		return refused
	}

	return private(web.Text(string(kit.Archive)).WithHeader("Content-Type", "application/zip").
		WithHeader("Content-Disposition", `attachment; filename="`+kit.Filename+`"`))
}
