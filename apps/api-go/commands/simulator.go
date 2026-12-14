package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.laravel.com/console"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/str"

	"app/domain/authentication"
	"app/domain/devices"
	"app/domain/profiles"
	"app/support/php"
	"app/support/settings"
)

// PrepareSimulator is `devices:prepare-simulator`: the simulator's profiles (or, with
// --gps, the GPS use-case fixture) made in an organization once, its Sparkplug
// connection and gateway made and given their broker access, and the gateway's
// credentials written to a private file for the simulator to read.
type PrepareSimulator struct {
	organization, output, broker, ca string
	rgbControls, gps                 bool
}

func (*PrepareSimulator) Name() string { return "devices:prepare-simulator" }
func (*PrepareSimulator) Description() string {
	return "Create additive local simulator profiles and write private gateway credentials to a file."
}

func (p *PrepareSimulator) Flags(flags *flag.FlagSet) {
	flags.StringVar(&p.organization, "organization", "acme-manufacturing", "The organization's slug")
	flags.StringVar(&p.output, "output", "", "The private configuration file to write")
	flags.StringVar(&p.broker, "broker", "ssl://localhost:8883", "The broker address the simulator connects to")
	flags.StringVar(&p.ca, "ca", "", "The CA file the simulator trusts")
	flags.BoolVar(&p.rgbControls, "rgb-controls", false, "Prepare a separate RGB v2 profile and gateway")
	flags.BoolVar(&p.gps, "gps", false, "Prepare the GPS use-case fixture and gateway")
}

// simulatorFixtures are the profiles each kind of simulator needs, by the contract
// definition each is made from.
func (p *PrepareSimulator) fixtures() []string {
	switch {
	case p.gps:
		return nil
	case p.rgbControls:
		return []string{"rgb-light-v2"}
	}

	return []string{"three-phase-energy-meter", "rgb-light"}
}

func (p *PrepareSimulator) Run(ctx context.Context, c *console.Console) error {
	if !demoAllowed(ctx) {
		return refuse(c, "Simulator setup is restricted to local/testing or explicitly enabled staging environments.")
	}
	if p.output == "" || p.ca == "" {
		return refuse(c, "Provide --output and --ca absolute file paths.")
	}
	if p.gps && p.rgbControls {
		return refuse(c, "--gps cannot be combined with --rgb-controls.")
	}
	organization, err := organizationBySlug(ctx, p.organization)
	if err != nil {
		return err
	}
	actor, err := superAdministrator(ctx)
	if err != nil {
		return err
	}
	if p.gps {
		if err := commandError(gpsFixture(ctx, organization, actor)); err != nil {
			return err
		}
	}
	for _, fixture := range p.fixtures() {
		code := "simulator-" + fixture
		exists, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.device_profiles where organization_id = ? and code = ? and deleted_at is null)`,
			organization.ID, code)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		file := fixture + ".v1"
		if fixture == "rgb-light-v2" {
			file = "rgb-light.v2"
		}
		definition, err := profileDefinition(ctx, file)
		if err != nil {
			return err
		}
		described, _ := php.ObjectOf(definition.Values["profile"])
		name, _ := described.Values["name"].(string)
		err = db.Transaction(ctx, func(ctx context.Context) error {
			_, err := profiles.CreateFromDefinition(ctx, organization.ID, actor, code, name+" (simulator)", nil, definition)

			return err
		})
		if err := commandError(err); err != nil {
			return err
		}
	}
	connection, err := simulatorConnection(ctx, organization)
	if err != nil {
		return err
	}
	if err := devices.ProvisionConnection(ctx, connection.ID); err != nil {
		return err
	}
	edge, name, username := "simulator-edge", "Simulator gateway", "sim-edge-"
	switch {
	case p.gps:
		edge, name, username = "simulator-gps-edge", "GPS simulator gateway", "sim-gps-edge-"
	case p.rgbControls:
		edge, name, username = "simulator-rgb-edge", "RGB simulator gateway", "sim-rgb-edge-"
	}
	gateway, err := simulatorGateway(ctx, organization, connection.ID, edge, name, username+organization.UUID)
	if err != nil {
		return err
	}
	if err := devices.ProvisionGateway(ctx, gateway.ID); err != nil {
		return err
	}
	path := p.output
	if !strings.HasPrefix(path, "/") || !strings.HasPrefix(p.ca, "/") {
		return refuse(c, "Use absolute output and CA paths.")
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || !info.IsDir() {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
	}
	data, err := phpJSON(struct {
		BrokerURL  string `json:"broker_url"`
		GroupID    string `json:"group_id"`
		HostID     string `json:"host_id"`
		EdgeNodeID string `json:"edge_node_id"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		CAFile     string `json:"ca_file"`
	}{p.broker, connection.GroupID, connection.HostID, gateway.EdgeNodeID, gateway.Username, gateway.Password, p.ca}, true)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	kind := "Simulator profiles"
	if p.gps {
		kind = "GPS use-case fixture"
	}
	c.Line(kind + " ready. Private configuration written to " + path)

	return nil
}

// organizationBySlug is `Organization::where('slug', ...)->firstOrFail()`.
func organizationBySlug(ctx context.Context, slug string) (stagingOrganization, error) {
	found, err := db.Select[stagingOrganization](ctx, `select id, uuid::text as uuid from public.organizations where slug = ? and deleted_at is null order by id limit 1`, slug)
	if err != nil {
		return stagingOrganization{}, err
	}
	if len(found) == 0 {
		return stagingOrganization{}, errors.New("No query results for model [" + php.Organization + "].")
	}

	return found[0], nil
}

// profileDefinition reads contracts/definitions/device-profiles/<file>.json.
func profileDefinition(ctx context.Context, file string) (*php.Object, error) {
	raw, err := os.ReadFile(filepath.Join(settings.From(ctx).ContractsPath, "definitions", "device-profiles", file+".json"))
	if err != nil {
		return nil, err
	}
	decoded, ok := php.Decode(raw)
	definition, isArray := php.ObjectOf(decoded)
	if !ok || !isArray {
		return nil, errors.New("Syntax error")
	}

	return definition, nil
}

type simulatedConnection struct {
	ID      int64  `db:"id"`
	UUID    string `db:"uuid"`
	GroupID string `db:"group_id"`
	HostID  string `db:"host_id"`
}

// simulatorConnection is the organization's simulator connection, made the first time:
// `SparkplugConnection::firstOrCreate` by its group.
func simulatorConnection(ctx context.Context, organization stagingOrganization) (simulatedConnection, error) {
	group := "simulator-" + organization.UUID
	found, err := db.Select[simulatedConnection](ctx, `select id, uuid::text as uuid, group_id, host_id from public.sparkplug_connections where group_id = ? order by id limit 1`, group)
	if err != nil || len(found) > 0 {
		if err != nil {
			return simulatedConnection{}, err
		}

		return found[0], nil
	}
	password, err := authentication.RandomString(48)
	if err != nil {
		return simulatedConnection{}, err
	}
	sealed, err := crypt.EncryptString(ctx, password)
	if err != nil {
		return simulatedConnection{}, err
	}
	stamp := madeAt(ctx)

	return db.SelectOne[simulatedConnection](ctx, `insert into public.sparkplug_connections (uuid, organization_id, name, group_id, host_id, username, password, created_at, updated_at)
		values (?, ?, 'Local simulator', ?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid, group_id, host_id`,
		str.UUID(), organization.ID, group, "iot-host-"+organization.UUID, "sim-host-"+organization.UUID, sealed, stamp, stamp)
}

type simulatedGateway struct {
	ID         int64  `db:"id"`
	EdgeNodeID string `db:"edge_node_id"`
	Username   string
	Password   string
}

// simulatorGateway is the connection's gateway with the Edge Node id, made the first
// time (`SparkplugGateway::firstOrCreate`), with its password in the clear.
func simulatorGateway(ctx context.Context, organization stagingOrganization, connection int64, edge, name, username string) (simulatedGateway, error) {
	found, err := db.Select[struct {
		ID         int64   `db:"id"`
		EdgeNodeID string  `db:"edge_node_id"`
		Username   *string `db:"username"`
		Password   *string `db:"password"`
	}](ctx, `select id, edge_node_id, username, password from public.sparkplug_gateways where sparkplug_connection_id = ? and edge_node_id = ? order by id limit 1`,
		connection, edge)
	if err != nil {
		return simulatedGateway{}, err
	}
	if len(found) > 0 {
		gateway := simulatedGateway{ID: found[0].ID, EdgeNodeID: found[0].EdgeNodeID}
		if found[0].Username != nil {
			gateway.Username = *found[0].Username
		}
		if found[0].Password != nil {
			if gateway.Password, err = crypt.DecryptString(ctx, *found[0].Password); err != nil {
				return simulatedGateway{}, err
			}
		}

		return gateway, nil
	}
	password, err := authentication.RandomString(48)
	if err != nil {
		return simulatedGateway{}, err
	}
	sealed, err := crypt.EncryptString(ctx, password)
	if err != nil {
		return simulatedGateway{}, err
	}
	stamp := madeAt(ctx)
	id, err := db.SelectOne[int64](ctx, `insert into public.sparkplug_gateways (uuid, organization_id, sparkplug_connection_id, name, edge_node_id, username, password, created_at, updated_at)
		values (?, ?, ?, ?, ?, ?, ?, ?, ?) returning id`, str.UUID(), organization.ID, connection, name, edge, username, sealed, stamp, stamp)

	return simulatedGateway{ID: id, EdgeNodeID: edge, Username: username, Password: password}, err
}

// exampleProfile is one of the demo profiles made without a device or credentials.
type exampleProfile struct {
	name, description, code, profileName, category, profileDescription, line string
	staleAfter                                                               int64
	// parameters: key, label, kind, unit, and the precision shown.
	parameters [][5]any
}

var waterMeterExample = exampleProfile{
	name:               "devices:prepare-water-meter-profile",
	description:        "Add a published water-meter example profile without creating a device or MQTT credentials.",
	code:               "water-meter-onboarding-example",
	profileName:        "Water meter (simulator)",
	category:           "water-metering",
	profileDescription: "Example water meter: instantaneous flow rate in L/min and cumulative total volume in L. No physical meter is connected.",
	line:               "Water-meter profile: %s. Existing profiles are left unchanged. Add the device through the portal.",
	staleAfter:         15,
	parameters: [][5]any{
		{"flow_rate", "Flow rate", "measurement", "L/min", 3},
		{"total_volume", "Total volume", "counter", "L", 3},
	},
}

// The parameters match tooling/simulators/vendor_env_sensor.py after decoding.
var environmentSensorExample = exampleProfile{
	name:               "devices:prepare-environment-sensor-profile",
	description:        "Add a published vendor temperature/humidity sensor profile for adapter demos, without creating a device or credentials.",
	code:               "vendor-environment-sensor-example",
	profileName:        "Environmental sensor (vendor JSON)",
	category:           "environmental-sensors",
	profileDescription: "Example off-the-shelf MQTT sensor reporting temperature and humidity with radio and battery diagnostics in its own JSON format.",
	line:               "Environmental sensor profile: %s. Existing profiles are left unchanged. Connect the device through Device adapters.",
	staleAfter:         120,
	parameters: [][5]any{
		{"temperature", "Temperature", "measurement", "°C", 1},
		{"humidity", "Relative humidity", "measurement", "%", 1},
		{"rssi", "Signal strength", "measurement", "dBm", 0},
		{"snr", "Signal-to-noise ratio", "measurement", "dB", 1},
		{"battery_voltage", "Battery voltage", "measurement", "V", 2},
		{"uptime", "Uptime", "counter", "s", 0},
	},
}

// PrepareExampleProfile is `devices:prepare-water-meter-profile` and
// `devices:prepare-environment-sensor-profile`: a published example profile in the
// organization, made once; a profile with its code, deleted or not, is left alone.
type PrepareExampleProfile struct {
	example      exampleProfile
	organization string
}

// NewPrepareWaterMeterProfile and NewPrepareEnvironmentSensorProfile are the two
// example-profile commands.
func NewPrepareWaterMeterProfile() *PrepareExampleProfile {
	return &PrepareExampleProfile{example: waterMeterExample}
}

func NewPrepareEnvironmentSensorProfile() *PrepareExampleProfile {
	return &PrepareExampleProfile{example: environmentSensorExample}
}

func (p *PrepareExampleProfile) Name() string        { return p.example.name }
func (p *PrepareExampleProfile) Description() string { return p.example.description }

func (p *PrepareExampleProfile) Flags(flags *flag.FlagSet) {
	flags.StringVar(&p.organization, "organization", "acme-manufacturing", "The organization's slug")
}

func (p *PrepareExampleProfile) Run(ctx context.Context, c *console.Console) error {
	if !demoAllowed(ctx) {
		return refuse(c, "This example is restricted to local/testing or explicitly enabled demo environments.")
	}
	organization, err := organizationBySlug(ctx, p.organization)
	if err != nil {
		return err
	}
	actor, err := superAdministrator(ctx)
	if err != nil {
		return err
	}
	var uuid string
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.organizations where id = ? and deleted_at is null for update`, organization.ID); err != nil {
			return err
		}
		existing, err := db.Select[string](ctx, `select uuid::text from public.device_profiles where organization_id = ? and code = ? order by id limit 1`,
			organization.ID, p.example.code)
		if err != nil || len(existing) > 0 {
			if err == nil {
				uuid = existing[0]
			}

			return err
		}
		parameters := php.List{}
		for _, parameter := range p.example.parameters {
			var counter php.Value
			if parameter[2] == "counter" {
				counter = object("monotonic", true, "reset_behavior", "diagnose")
			}
			parameters = append(parameters, object("uuid", parameter[0], "key", parameter[0], "label", parameter[1], "kind", parameter[2],
				"data_type", "number", "format", nil, "unit", parameter[3], "reports_state", true, "accepts_command", false, "validation", nil,
				"display", object("precision", php.Int(parameter[4].(int))), "reporting", object("stale_after_seconds", php.Int(p.example.staleAfter)),
				"counter", counter))
		}
		definition := object("profile", object("category", p.example.category), "parameters", parameters, "calculations", php.List{})
		description := p.example.profileDescription
		made, err := profiles.CreateFromDefinition(ctx, organization.ID, actor, p.example.code, p.example.profileName, &description, definition)
		if err != nil {
			return err
		}
		uuid, err = db.SelectOne[string](ctx, `select uuid::text from public.device_profiles where id = ?`, made)

		return err
	})
	if err := commandError(err); err != nil {
		return err
	}
	c.Line(fmt.Sprintf(p.example.line, uuid))

	return nil
}
