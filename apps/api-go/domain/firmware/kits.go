package firmware

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authentication"
	"app/domain/broker"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// Firmware kits and connection settings (FirmwareKitController,
// ConnectionSettingsController): a starter with the device's or gateway's settings in
// config/, or the settings alone. A device's settings also hold its connection kit
// (DeviceConnectionKit); a gateway's are given broker access first (BrokerProvisioner).

func init() {
	access.Bind(access.Binding{Parameter: "gateway", After: "gateways", Table: "sparkplug_gateways", Class: gatewayClass, Organization: "organization_id"})
}

// refused is an answer the request ends with, as `abort(...)` does.
type refused struct{ response *web.Response }

func (r *refused) Error() string { return "refused" }

func abort(status int, message string) error {
	return &refused{api.Message(status, message)}
}

// answered turns an error into its answer: an abort's own, a builder's refusal as a
// 422, else a server error.
func answered(err error) *web.Response {
	var stop *refused
	if errors.As(err, &stop) {
		return stop.response
	}
	var unavailable *broker.Unavailable
	if errors.As(err, &unavailable) {
		return api.Message(http.StatusServiceUnavailable, unavailable.Message)
	}
	var refusal *refusal
	if errors.As(err, &refusal) {
		return api.Refused(refusal.field, refusal.message)
	}

	return web.Fail(err)
}

// kitGateway is a gateway with its connection, as the settings use it.
type kitGateway struct {
	ID                int64
	UUID              string
	Name              string
	EdgeNodeID        string
	Username          *string
	Password          *string
	FirmwareSelection *string
	AdapterName       *string
	GroupID           *string
	HostID            *string
	ConnectionStatus  *string
}

const kitGatewayQuery = `select gateway.id, gateway.uuid::text as uuid, gateway.name, gateway.edge_node_id, gateway.username, gateway.password,
		gateway.firmware_selection::text as firmware_selection, adapter.name as adapter_name,
		connection.group_id, connection.host_id, connection.status as connection_status
	from public.sparkplug_gateways gateway
	left join public.sparkplug_connections connection on connection.id = gateway.sparkplug_connection_id
	left join lateral (select name from public.device_adapters where sparkplug_gateway_id = gateway.id order by id limit 1) adapter on true
	where gateway.id = ?`

func gatewayByID(ctx context.Context, id int64) (*kitGateway, error) {
	found, err := db.Select[kitGateway](ctx, kitGatewayQuery, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	g := &found[0]
	// The password is cast `encrypted`.
	if g.Password != nil {
		plain, err := crypt.DecryptString(ctx, *g.Password)
		if err != nil {
			return nil, err
		}
		g.Password = &plain
	}

	return g, nil
}

func orEmpty(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// boundGateway is the path's gateway in the request's organization, else a 404, then
// the connections permission (DeviceAuthorization::authorize).
func boundGateway(r *web.Request) (*kitGateway, *web.Response) {
	in := access.In(r.Context())
	bound := in.BoundAt("gateway")
	if bound == nil || bound.OrganizationID != in.OrganizationID {
		return nil, api.Message(http.StatusNotFound, "")
	}
	if refused := access.Authorize(r.Context(), permissionConnections); refused != nil {
		return nil, refused
	}
	gateway, err := gatewayByID(r.Context(), bound.ID)
	if err != nil || gateway == nil {
		return nil, web.Fail(err)
	}

	return gateway, nil
}

// kitDevice is the path's device as the kits use it.
type kitDevice struct {
	ID                       int64
	UUID                     string
	Code                     string
	Name                     string
	Lifecycle                string
	AppliedConfigurationUUID *string
}

// boundDevice is the path's device in the request's organization, else a 404, then the
// connections permission.
func boundDevice(r *web.Request) (*kitDevice, *web.Response) {
	in := access.In(r.Context())
	if refused := in.InThisOrganization(); refused != nil {
		return nil, refused
	}
	if refused := access.Authorize(r.Context(), permissionConnections); refused != nil {
		return nil, refused
	}
	found, err := db.Select[kitDevice](r.Context(), `select id, uuid::text as uuid, code, name, lifecycle, applied_configuration_uuid::text as applied_configuration_uuid
		from public.devices where id = ?`, in.Device.ID)
	if err != nil || len(found) == 0 {
		return nil, web.Fail(err)
	}

	return &found[0], nil
}

// onboarding is a device's DeviceOnboarding.
type onboarding struct {
	Mode          string
	ProvisionedAt *time.Time
	GatewayID     int64
	ArtifactID    int64
}

func onboardingOf(ctx context.Context, device int64) (*onboarding, error) {
	found, err := db.Select[onboarding](ctx, `select mode, provisioned_at, sparkplug_gateway_id as gateway_id, device_profile_artifact_id as artifact_id
		from public.device_onboardings where device_id = ? order by id limit 1`, device)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// endpoint is DeviceConnectionKit::endpoint: the public MQTT TLS endpoint and its CA,
// or a 503 naming what an administrator must configure.
type brokerEndpoint struct {
	url, host, ca string
	port          int
}

func endpointOf(ctx context.Context) (*brokerEndpoint, error) {
	deployment := settings.From(ctx)
	parsed, err := url.Parse(deployment.BrokerPublicURL)
	if err != nil || parsed.Scheme != "ssl" || parsed.Hostname() == "" {
		return nil, abort(http.StatusServiceUnavailable, "Configure the public MQTT TLS endpoint first.")
	}
	read, err := os.ReadFile(deployment.CAFile)
	if deployment.CAFile == "" || err != nil {
		return nil, abort(http.StatusServiceUnavailable, "The MQTT CA certificate is not available. Ask an administrator to configure it.")
	}
	ca := string(read)
	block, _ := pem.Decode(read)
	valid := block != nil && block.Type == "CERTIFICATE"
	if valid {
		_, err := x509.ParseCertificate(block.Bytes)
		valid = err == nil
	}
	if !valid || strings.Contains(ca, "PRIVATE KEY") {
		return nil, abort(http.StatusServiceUnavailable, "The configured MQTT CA certificate is invalid.")
	}
	port := 8883
	if written, err := strconv.Atoi(parsed.Port()); err == nil && written != 0 {
		port = written
	}

	return &brokerEndpoint{url: deployment.BrokerPublicURL, host: parsed.Hostname(), port: port, ca: ca}, nil
}

// connectionKitFiles is DeviceConnectionKit::files: device-config.json, ca.crt and
// quickstart.md for a provisioned direct device.
func connectionKitFiles(ctx context.Context, device *kitDevice, setup *onboarding, gateway *kitGateway) ([]file, *php.Object, string, error) {
	if setup.Mode != "direct" || setup.ProvisionedAt == nil {
		return nil, nil, "", abort(http.StatusUnprocessableEntity, "Provision this direct connection before downloading its kit.")
	}
	if device.Lifecycle == "archived" {
		return nil, nil, "", abort(http.StatusUnprocessableEntity, "Archived devices cannot download connection kits.")
	}
	endpoint, err := endpointOf(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	definitions, err := db.Select[string](ctx, `select definition::text from public.device_profile_artifacts where id = ?`, setup.ArtifactID)
	if err != nil || len(definitions) == 0 {
		return nil, nil, "", errors.Join(err, errors.New("the onboarding's artifact is missing"))
	}
	definition, _ := php.Decode([]byte(definitions[0]))
	var parameters []*php.Object
	for _, item := range items(lookup(definition, "parameters")) {
		parameter, isObject := item.(*php.Object)
		if !isObject {
			return nil, nil, "", errors.New("a parameter is not an object")
		}
		reports, hasReports := parameter.Get("reports_state")
		kind, hasKind := parameter.Get("kind")
		if !hasReports || !hasKind {
			return nil, nil, "", errors.New("a parameter has no reports_state or kind")
		}
		if truthy(reports) && kind != "derived" {
			parameters = append(parameters, parameter)
		}
	}
	username := textOrNil(gateway.Username)
	config := php.NewObject()
	config.Set("broker_url", endpoint.url)
	config.Set("client_id", username)
	config.Set("username", username)
	config.Set("password", textOrNil(gateway.Password))
	config.Set("ca_file", "ca.crt")
	config.Set("group_id", textOrNil(gateway.GroupID))
	config.Set("host_id", textOrNil(gateway.HostID))
	config.Set("edge_node_id", gateway.EdgeNodeID)
	config.Set("device_id", "")
	metrics := php.List{}
	var rows []string
	for _, parameter := range parameters {
		label, hasLabel := parameter.Get("label")
		if !hasLabel {
			return nil, nil, "", errors.New("Undefined array key \"label\"")
		}
		unit := parameter.Values["unit"]
		metric := php.NewObject()
		metric.Set("name", parameter.Values["key"])
		metric.Set("label", label)
		metric.Set("data_type", parameter.Values["data_type"])
		metric.Set("unit", unit)
		metrics = append(metrics, metric)
		unitText := "no unit"
		if unit != nil {
			unitText = text(unit)
		}
		rows = append(rows, "- "+text(parameter.Values["key"])+" ("+text(parameter.Values["data_type"])+", "+unitText+")")
	}
	config.Set("metrics", metrics)
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(php.EncodeFlags(config, true, false)), "", "    "); err != nil {
		return nil, nil, "", err
	}
	group, edge := orEmpty(gateway.GroupID), gateway.EdgeNodeID
	readme := "# Connect " + device.Name + "\n\n" +
		"1. Install device-config.json and ca.crt on your device. Resolve ca_file relative to the configuration file.\n" +
		"2. Use an MQTT 3.1.1 Sparkplug B publisher with TLS hostname and CA verification enabled.\n" +
		"3. Apply the username, password and unique client_id in the configuration.\n" +
		"4. Publish NBIRTH (including bdSeq and typed metrics) at spBv1.0/" + group + "/NBIRTH/" + edge + ". This device is its own Edge Node.\n" +
		"5. Publish NDATA for changing measurements; configure NDEATH as the MQTT last will, maintain sequence numbers, and handle Node Control/Rebirth on NCMD. Use a Sparkplug B library; publishing plain JSON is not compatible.\n" +
		"6. Return to onboarding to match measurements, review, and activate.\n\n" +
		"Expected metrics from the selected published profile:\n" + strings.Join(rows, "\n") + "\n\n" +
		"Keep this bundle private. It authenticates only this Edge Node namespace; do not share it across devices. The CA certificate verifies the broker; it is not a client certificate.\n\n" +
		"Broker: " + endpoint.url + "\n" +
		"Use a hostname reachable from the hardware and present in the broker certificate. localhost works only on the machine hosting the broker. Ask the administrator to configure the public endpoint for other hardware.\n"

	return []file{{"device-config.json", pretty.String()}, {"ca.crt", endpoint.ca}, {"quickstart.md", readme}}, config, endpoint.ca, nil
}

// settingsValues are what the settings files are rendered from.
type settingsValues struct {
	subject, host, groupID, edgeNodeID, hostID, username, password, ca string
	port                                                               int
	gateway                                                            bool
}

var pemLines = regexp.MustCompile(`\r?\n`)

// renderSettings is ConnectionSettings::render: config/README.md, iotos_settings.c and
// iotos_settings.h.
func renderSettings(made builder, values settingsValues) ([]file, error) {
	w := &cWriter{}
	var ca []string
	for _, line := range pemLines.Split(strings.Trim(values.ca, " \t\n\r\x00\x0B"), -1) {
		literal := w.str(line)
		ca = append(ca, "    "+literal[:len(literal)-1]+`\n"`)
	}
	product := comment(made.brand)
	role, gatewayLine := "device", "#define IOTOS_KIT_GATEWAY 0 /* 1 for a gateway */"
	if values.gateway {
		role, gatewayLine = "gateway", "#define IOTOS_KIT_GATEWAY 1 /* 0 for a direct device */"
	}
	header := strings.Join([]string{
		"/* Generated by " + product + " for " + comment(values.subject) + ". Keep it private: it lets this one",
		" * " + role + " connect as itself. See config/README.md. */",
		"#ifndef IOTOS_KIT_SETTINGS_H",
		"#define IOTOS_KIT_SETTINGS_H",
		"",
		`#include "iotos/iotos.h"`,
		"",
		"#define IOTOS_KIT_SETTINGS_FORMAT 1 /* starters refuse other formats */",
		"#define IOTOS_KIT_BROKER_HOST " + w.str(values.host),
		"#define IOTOS_KIT_BROKER_PORT " + strconv.Itoa(values.port),
		"#define IOTOS_KIT_GROUP_ID " + w.str(values.groupID),
		"#define IOTOS_KIT_EDGE_NODE_ID " + w.str(values.edgeNodeID),
		"#define IOTOS_KIT_HOST_ID " + w.str(values.hostID),
		"#define IOTOS_KIT_USERNAME " + w.str(values.username) + " /* also the MQTT client ID */",
		"#define IOTOS_KIT_PASSWORD " + w.str(values.password),
		`#define IOTOS_KIT_CA_PEM \`,
		strings.Join(ca, " \\\n"),
		gatewayLine,
		"",
		"/* node_type is NULL: the program copies these settings and sets it from generated/. */",
		"extern const iotos_settings iotos_kit_settings;",
		"extern const int iotos_kit_settings_present;",
		"",
		"#endif",
	}, "\n") + "\n"
	source := strings.Join([]string{
		"/* Generated by " + product + ". Keep it private. */",
		`#include "iotos_settings.h"`,
		"",
		"const iotos_settings iotos_kit_settings = {",
		"    IOTOS_KIT_BROKER_HOST, IOTOS_KIT_BROKER_PORT, IOTOS_KIT_GROUP_ID, IOTOS_KIT_EDGE_NODE_ID,",
		"    IOTOS_KIT_HOST_ID,     IOTOS_KIT_USERNAME,    IOTOS_KIT_PASSWORD, IOTOS_KIT_CA_PEM,",
		"    NULL,",
		"};",
		"const int iotos_kit_settings_present = 1;",
	}, "\n") + "\n"
	readme, err := made.configReadme()
	if err != nil {
		return nil, err
	}
	if w.err != nil {
		return nil, w.err
	}

	return []file{{"config/README.md", readme}, {"config/iotos_settings.c", source}, {"config/iotos_settings.h", header}}, nil
}

// deviceSettings is ConnectionSettings::device.
func deviceSettings(ctx context.Context, made builder, device *kitDevice) ([]file, error) {
	setup, err := onboardingOf(ctx, device.ID)
	if err != nil {
		return nil, err
	}
	if setup == nil || setup.Mode != "direct" {
		return nil, abort(http.StatusUnprocessableEntity, "Only a device that connects directly has its own connection settings. A device behind a gateway uses the gateway's.")
	}
	gateway, err := gatewayByID(ctx, setup.GatewayID)
	if err != nil || gateway == nil {
		return nil, errors.Join(err, errors.New("the onboarding's gateway is missing"))
	}
	kit, _, _, err := connectionKitFiles(ctx, device, setup, gateway)
	if err != nil {
		return nil, err
	}
	endpoint, err := endpointOf(ctx)
	if err != nil {
		return nil, err
	}
	if gateway.Username == nil || gateway.Password == nil || gateway.GroupID == nil || gateway.HostID == nil {
		return nil, errors.New("the gateway's credentials or connection are missing")
	}
	rendered, err := renderSettings(made, settingsValues{subject: `device "` + device.Name + `"`, host: endpoint.host, port: endpoint.port,
		groupID: *gateway.GroupID, edgeNodeID: gateway.EdgeNodeID, hostID: *gateway.HostID, username: *gateway.Username, password: *gateway.Password,
		ca: endpoint.ca})
	if err != nil {
		return nil, err
	}

	return append(rendered, kit...), nil
}

// gatewaySettings is ConnectionSettings::gateway: the gateway given its broker access,
// then its settings.
func gatewaySettings(ctx context.Context, made builder, gateway *kitGateway) ([]file, error) {
	if orEmpty(gateway.Username) == "" || orEmpty(gateway.Password) == "" {
		return nil, abort(http.StatusUnprocessableEntity, "This gateway has no platform-issued credentials.")
	}
	if gateway.AdapterName != nil {
		return nil, abort(http.StatusUnprocessableEntity, adapterMessage(*gateway.AdapterName))
	}
	if orEmpty(gateway.ConnectionStatus) != "ready" {
		return nil, abort(http.StatusUnprocessableEntity, "Provision this gateway's connection first.")
	}
	endpoint, err := endpointOf(ctx)
	if err != nil {
		return nil, err
	}
	if err := provisionGateway(ctx, gateway); err != nil {
		return nil, err
	}

	return renderSettings(made, settingsValues{subject: `gateway "` + gateway.Name + `"`, host: endpoint.host, port: endpoint.port,
		groupID: orEmpty(gateway.GroupID), edgeNodeID: gateway.EdgeNodeID, hostID: orEmpty(gateway.HostID), username: *gateway.Username,
		password: *gateway.Password, ca: endpoint.ca, gateway: true})
}

func adapterMessage(name string) string {
	return `This gateway publishes for the device adapter "` + name + `". It has no firmware, and its credentials stay with the adapter.`
}

// provisionGateway is BrokerProvisioner::gateway: broker-admin replaces the gateway's
// password and rules with what it may publish and subscribe to.
func provisionGateway(ctx context.Context, gateway *kitGateway) error {
	return broker.Gateway(ctx, *gateway.Username, *gateway.Password, orEmpty(gateway.GroupID), gateway.EdgeNodeID, orEmpty(gateway.HostID))
}

// recordDownload is FirmwareKitController::record: what the kit was built from, never
// its settings.
func recordDownload(r *web.Request, action, subject string, manifest *php.Object) error {
	in := access.In(r.Context())
	profiles := []any{}
	if node, _ := manifest.Values["node"].(*php.Object); node != nil && node.Values["default_health"] != true {
		profiles = append(profiles, map[string]any{"code": node.Values["code"], "revision": node.Values["revision"]})
	}
	for _, typ := range items(manifest.Values["device_types"]) {
		shown, _ := typ.(*php.Object)
		profiles = append(profiles, map[string]any{"code": shown.Values["code"], "revision": shown.Values["revision"]})
	}
	target, _ := manifest.Values["target"].(*php.Object)
	actor := authentication.Current(r).ID
	organization := in.OrganizationID

	return audit.Record(r.Context(), audit.Entry{Action: action, Organization: &organization, Actor: &actor, SubjectUUID: subject,
		Details: map[string]any{"target": target.Values["id"], "sdk_version": manifest.Values["sdk_version"], "profiles": profiles}})
}

// recordSettings is the audit of a settings download.
func recordSettings(r *web.Request, action, subject string) error {
	in := access.In(r.Context())
	actor := authentication.Current(r).ID
	organization := in.OrganizationID

	return audit.Record(r.Context(), audit.Entry{Action: action, Organization: &organization, Actor: &actor, SubjectUUID: subject})
}

func builderFor(r *web.Request) (builder, error) {
	ctx := r.Context()
	brand, err := brandName(ctx, access.In(ctx).OrganizationID)

	return builder{registry: registryOf(r), contracts: strings.TrimRight(settings.From(r).ContractsPath, "/"), brand: brand, now: date.Now(ctx)}, err
}

// merged is `[...$files, ...$more]`: a later file of the same name replaces the earlier
// in its place, new ones follow.
func merged(files []file, more []file) []file {
	out := append([]file(nil), files...)
	at := map[string]int{}
	for i, f := range out {
		at[f.path] = i
	}
	for _, f := range more {
		if i, seen := at[f.path]; seen {
			out[i] = f

			continue
		}
		at[f.path] = len(out)
		out = append(out, f)
	}

	return out
}

func under(root string, files []file) []file {
	out := make([]file, len(files))
	for i, f := range files {
		out[i] = file{root + "/" + f.path, f.contents}
	}

	return out
}

// DeviceSettings answers `POST .../devices/{device}/connection-settings`.
func DeviceSettings(r *web.Request) *web.Response {
	device, refused := boundDevice(r)
	if refused != nil {
		return refused
	}
	made, err := builderFor(r)
	if err != nil {
		return web.Fail(err)
	}
	files, err := deviceSettings(r.Context(), made, device)
	if err != nil {
		return answered(err)
	}
	if err := recordSettings(r, "device.connection-settings.downloaded", device.UUID); err != nil {
		return web.Fail(err)
	}

	return download(device.Code+"-connection-settings.zip", nil, files, made.now)
}

// GatewaySettings answers `POST .../gateways/{gateway}/connection-settings`.
func GatewaySettings(r *web.Request) *web.Response {
	gateway, refused := boundGateway(r)
	if refused != nil {
		return refused
	}
	made, err := builderFor(r)
	if err != nil {
		return web.Fail(err)
	}
	files, err := gatewaySettings(r.Context(), made, gateway)
	if err != nil {
		return answered(err)
	}
	if err := recordSettings(r, "gateway.connection-settings.downloaded", gateway.UUID); err != nil {
		return web.Fail(err)
	}

	return download(gateway.EdgeNodeID+"-gateway-connection-settings.zip", nil, files, made.now)
}

// DeviceKit answers `POST .../devices/{device}/firmware-kit`: a direct device's starter
// built from its profile revision, with its settings and connection kit.
func DeviceKit(r *web.Request) *web.Response {
	ctx := r.Context()
	device, refused := boundDevice(r)
	if refused != nil {
		return refused
	}
	made, err := builderFor(r)
	if err != nil {
		return web.Fail(err)
	}
	ids, err := made.registry.ids()
	if err != nil {
		return web.Fail(err)
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"target", "required|string|in:" + strings.Join(ids, ",")}}); invalid.Any() {
		return invalid.Response()
	}
	setup, err := onboardingOf(ctx, device.ID)
	if err != nil {
		return web.Fail(err)
	}
	if setup == nil || setup.Mode != "direct" {
		return api.Message(http.StatusUnprocessableEntity, "Only a device that connects directly has a firmware kit. A device behind a gateway is part of its gateway's.")
	}
	// The applied configuration's artifact, else the onboarding's.
	artifacts, err := db.Select[struct {
		ID             int64
		UUID           string
		ProfileID      int64
		ProfileUUID    *string
		OrganizationID *int64
		Revision       int64
	}](ctx, `select artifact.id, artifact.uuid::text as uuid, artifact.device_profile_id as profile_id, profile.uuid::text as profile_uuid,
			profile.organization_id, artifact.revision
		from public.device_profile_artifacts artifact
		left join public.device_profiles profile on profile.id = artifact.device_profile_id and profile.deleted_at is null
		where artifact.id = coalesce((select device_profile_artifact_id from public.device_configurations where uuid = ?::uuid), ?)`,
		device.AppliedConfigurationUUID, setup.ArtifactID)
	if err != nil {
		return web.Fail(err)
	}
	if len(artifacts) == 0 || artifacts[0].OrganizationID == nil || *artifacts[0].OrganizationID != access.In(ctx).OrganizationID {
		return api.Message(http.StatusUnprocessableEntity, "This device has no published profile revision.")
	}
	found := artifacts[0]
	node, err := revisionsOf(ctx, found.UUID, *found.ProfileUUID, found.ProfileID, found.Revision)
	if err != nil {
		return web.Fail(err)
	}
	target, err := made.registry.find(text(fields.Values["target"]))
	if err != nil {
		return web.Fail(err)
	}
	built, err := made.build(*target, "direct", node, nil)
	if err != nil {
		return answered(err)
	}
	settingsFiles, err := deviceSettings(ctx, made, device)
	if err != nil {
		return answered(err)
	}
	if err := recordDownload(r, "device.firmware-kit.downloaded", device.UUID, built.manifest); err != nil {
		return web.Fail(err)
	}

	return download(device.Code+"-"+target.ID()+"-firmware-kit.zip", built.manifest, under(built.root, merged(built.files, settingsFiles)), made.now)
}

// GatewayKit answers `POST .../gateways/{gateway}/firmware-kit`: a gateway's starter
// with its settings. What the request leaves out comes from the gateway's saved
// selection, each profile at its newest revision.
func GatewayKit(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	gateway, refused := boundGateway(r)
	if refused != nil {
		return refused
	}
	if gateway.AdapterName != nil {
		return api.Message(http.StatusUnprocessableEntity, adapterMessage(*gateway.AdapterName))
	}
	made, err := builderFor(r)
	if err != nil {
		return web.Fail(err)
	}
	ids, err := made.registry.ids()
	if err != nil {
		return web.Fail(err)
	}
	fields := input.JSON(r)
	invalid := rules.Validate(fields, [][2]string{
		{"target", "sometimes|string|in:" + strings.Join(ids, ",")},
		{"node_artifact_uuid", "sometimes|nullable|uuid"},
		{"device_type_artifact_uuids", "sometimes|array|min:1|max:" + strconv.Itoa(maxTypes)},
		{"device_type_artifact_uuids.*", "uuid|distinct"},
	})
	if invalid.Any() {
		worded := &api.Invalid{}
		invalid.EachMessage(func(field, message string) {
			if field == "device_type_artifact_uuids" && strings.HasSuffix(message, " must not have more than "+strconv.Itoa(maxTypes)+" items.") {
				message = "A gateway kit holds at most " + strconv.Itoa(maxTypes) + " device types (IOTOS_MAX_DEVICE_TYPES)."
			}
			worded.Add(field, message)
		})

		return worded.Response()
	}
	var saved php.Value
	if gateway.FirmwareSelection != nil {
		saved, _ = php.Decode([]byte(*gateway.FirmwareSelection))
	}
	targetID := fields.Values["target"]
	if _, given := fields.Get("target"); !given || targetID == nil {
		targetID = lookup(saved, "target")
	}
	var target *target
	if id, isText := targetID.(string); isText {
		if target, err = made.registry.find(id); err != nil {
			return web.Fail(err)
		}
	}
	if target == nil {
		return api.Refused("target", "Choose a firmware target.")
	}
	if refused := access.Authorize(ctx, permissionProfilesView); refused != nil {
		return refused
	}
	var node *profileInput
	if given, present := fields.Get("node_artifact_uuid"); present {
		if given != nil {
			loaded, refused, err := artifact(ctx, text(given), in.OrganizationID)
			if refused != nil || err != nil {
				return failed(refused, err)
			}
			node = loaded
		}
	} else if uuid, isText := lookup(saved, "node_profile_uuid").(string); isText {
		if node, err = latest(ctx, uuid, in.OrganizationID); err != nil {
			return web.Fail(err)
		}
	}
	var types []profileInput
	if given, present := fields.Get("device_type_artifact_uuids"); present {
		for _, item := range items(given) {
			loaded, refused, err := artifact(ctx, text(item), in.OrganizationID)
			if refused != nil || err != nil {
				return failed(refused, err)
			}
			types = append(types, *loaded)
		}
	} else {
		for _, item := range items(lookup(saved, "device_profile_uuids")) {
			loaded, err := latest(ctx, text(item), in.OrganizationID)
			if err != nil {
				return web.Fail(err)
			}
			if loaded != nil {
				types = append(types, *loaded)
			}
		}
	}
	built, err := made.build(*target, "gateway", node, types)
	if err != nil {
		return answered(err)
	}
	settingsFiles, err := gatewaySettings(ctx, made, gateway)
	if err != nil {
		return answered(err)
	}
	if err := saveSelection(ctx, gateway.ID, target.ID(), node, types, authentication.Current(r).ID, made.now); err != nil {
		return web.Fail(err)
	}
	if err := recordDownload(r, "gateway.firmware-kit.downloaded", gateway.UUID, built.manifest); err != nil {
		return web.Fail(err)
	}

	return download(gateway.EdgeNodeID+"-"+target.ID()+"-firmware-kit.zip", built.manifest, under(built.root, merged(built.files, settingsFiles)), made.now)
}

// latest is StarterProfiles::latest: the profile's newest published revision, or nil
// when it has none or is not this organization's. The caller checked the view
// permission.
func latest(ctx context.Context, profileUUID string, organization int64) (*profileInput, error) {
	found, err := db.Select[struct {
		ID       int64
		UUID     string
		Artifact *string
		Revision *int64
	}](ctx, `select profile.id, profile.uuid::text as uuid, artifact.uuid::text as artifact, artifact.revision
		from public.device_profiles profile
		left join lateral (select uuid, revision from public.device_profile_artifacts where device_profile_id = profile.id order by revision desc limit 1) artifact on true
		where profile.uuid::text = ? and profile.organization_id = ? and profile.deleted_at is null limit 1`, profileUUID, organization)
	if err != nil || len(found) == 0 || found[0].Artifact == nil {
		return nil, err
	}

	return revisionsOf(ctx, *found[0].Artifact, found[0].UUID, found[0].ID, *found[0].Revision)
}

// Kit is DeviceConnectionKit::make: a direct device's connection kit zipped, with its
// configuration and the broker's CA beside it.
type Kit struct {
	Filename, ArchiveBase64, CA string
	Config                      *php.Object
	Archive                     []byte
}

// ConnectionKit makes the kit of the device's onboarding; an error is a refusal Answer
// turns into its response, or a server error.
func ConnectionKit(ctx context.Context, deviceID int64) (*Kit, error) {
	found, err := db.Select[kitDevice](ctx, `select id, uuid::text as uuid, code, name, lifecycle, applied_configuration_uuid::text as applied_configuration_uuid
		from public.devices where id = ?`, deviceID)
	if err != nil || len(found) == 0 {
		return nil, errors.Join(err, errors.New("the device is missing"))
	}
	device := &found[0]
	setup, err := onboardingOf(ctx, device.ID)
	if err != nil || setup == nil {
		return nil, errors.Join(err, errors.New("the device has no onboarding"))
	}
	gateway, err := gatewayByID(ctx, setup.GatewayID)
	if err != nil || gateway == nil {
		return nil, errors.Join(err, errors.New("the onboarding's gateway is missing"))
	}
	files, config, ca, err := connectionKitFiles(ctx, device, setup, gateway)
	if err != nil {
		return nil, err
	}
	archive, err := zipped(files, date.Now(ctx).Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}

	return &Kit{Filename: device.Code + "-connection-kit.zip", ArchiveBase64: base64.StdEncoding.EncodeToString(archive), CA: ca, Config: config, Archive: archive}, nil
}

// Answer is the response an error from this package ends a request with.
func Answer(err error) *web.Response { return answered(err) }
