package commands

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/devices"
	"app/services"
	"app/support/platformsettings"
	"app/support/settings"
)

// Probe is `deployment:probe`: what tooling/release/ship.py asks a release about itself,
// before it is shipped and after: routes, tables, columns, settings, row counts and the
// runtime's state. It only reads, and it prints whether a setting has the value expected,
// never the value. The answer is one marked line, in the order the questions came.
type Probe struct{ request string }

// ProbePrefix marks the answer among whatever else a container prints.
const ProbePrefix = "IOT-RELEASE-PROBE "

func (*Probe) Name() string { return "deployment:probe" }
func (*Probe) Description() string {
	return "Answer the release tooling's checks of routes, schema, settings and row counts; reads only"
}

func (p *Probe) Flags(flags *flag.FlagSet) {
	flags.StringVar(&p.request, "request", "", "The checks, as base64 of JSON")
}

// probeRequest is what ship.py sends; probeAnswer has one entry for each of its entries.
type probeRequest struct {
	Routes  [][2]string `json:"routes"`
	Tables  []string    `json:"tables"`
	Columns [][2]string `json:"columns"`
	Config  [][2]any    `json:"config"`
	Counts  []struct {
		Table string         `json:"table"`
		Where map[string]any `json:"where"`
	} `json:"counts"`
	Runtime bool `json:"runtime"`
}

type probeAnswer struct {
	Routes  []bool `json:"routes"`
	Tables  []bool `json:"tables"`
	Columns []bool `json:"columns"`
	// Config says whether each setting has its expected value; null for one this build
	// does not know.
	Config []*bool `json:"config"`
	// Counts are null for a table or a column that is not there.
	Counts  []*int64 `json:"counts"`
	Runtime *string  `json:"runtime"`
}

// plainName is what may stand in a query as a table or column: the names come from a file.
var plainName = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// routeParameter is a parameter of a route, whose name does not matter to a check.
var routeParameter = regexp.MustCompile(`\{[^}]*\}`)

func routeShape(uri string) string {
	return routeParameter.ReplaceAllString(strings.Trim(uri, "/"), "{}")
}

func (p *Probe) Run(ctx context.Context, c *console.Console) error {
	raw, err := base64.StdEncoding.DecodeString(p.request)
	if err != nil || len(raw) == 0 {
		return refuse(c, "Give the checks as --request, base64 of JSON.")
	}
	var asked probeRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&asked); err != nil {
		return refuse(c, "The checks are not valid JSON.")
	}
	answer := probeAnswer{Routes: []bool{}, Tables: []bool{}, Columns: []bool{}, Config: []*bool{}, Counts: []*int64{}}

	served := map[string]bool{}
	for _, route := range services.From(ctx).Routes() {
		for _, method := range route.Methods {
			served[method+" "+routeShape(route.URI)] = true
		}
	}
	for _, route := range asked.Routes {
		answer.Routes = append(answer.Routes, served[route[0]+" "+routeShape(route[1])])
	}

	for _, table := range asked.Tables {
		found, err := db.SelectOne[bool](ctx, `select exists (select 1 from information_schema.tables where table_schema = 'public' and table_name = ?)`, table)
		if err != nil {
			return err
		}
		answer.Tables = append(answer.Tables, found)
	}
	hasColumn := func(table, column string) (bool, error) {
		return db.SelectOne[bool](ctx, `select exists (select 1 from information_schema.columns where table_schema = 'public' and table_name = ? and column_name = ?)`, table, column)
	}
	for _, column := range asked.Columns {
		found, err := hasColumn(column[0], column[1])
		if err != nil {
			return err
		}
		answer.Columns = append(answer.Columns, found)
	}

	known, err := probeSettings(ctx)
	if err != nil {
		return err
	}
	for _, setting := range asked.Config {
		key, _ := setting[0].(string)
		value, ok := known[key]
		if !ok {
			answer.Config = append(answer.Config, nil)

			continue
		}
		matches := value == probeText(setting[1])
		answer.Config = append(answer.Config, &matches)
	}

	for _, count := range asked.Counts {
		rows, err := countRows(ctx, count.Table, count.Where, hasColumn)
		if err != nil {
			return err
		}
		answer.Counts = append(answer.Counts, rows)
	}

	if asked.Runtime {
		state := devices.CurrentRuntimeState(ctx)
		answer.Runtime = &state
	}
	line, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	c.NewLine()
	c.Line(ProbePrefix + string(line))

	return nil
}

// countRows counts a table's rows that have the values of where, or gives nil when the
// table or one of the columns is not there.
func countRows(ctx context.Context, table string, where map[string]any, hasColumn func(table, column string) (bool, error)) (*int64, error) {
	if !plainName.MatchString(table) {
		return nil, errors.New("not a table's name: " + table)
	}
	found, err := db.SelectOne[bool](ctx, `select to_regclass('public.' || ?) is not null`, table)
	if err != nil || !found {
		return nil, err
	}
	query, args := `select count(*) from public.`+table+` where true`, []any{}
	columns := make([]string, 0, len(where))
	for column := range where {
		columns = append(columns, column)
	}
	slices.Sort(columns)
	for _, column := range columns {
		if !plainName.MatchString(column) {
			return nil, errors.New("not a column's name: " + column)
		}
		if found, err := hasColumn(table, column); err != nil || !found {
			return nil, err
		}
		if where[column] == nil {
			query += ` and ` + column + ` is null`

			continue
		}
		query += ` and ` + column + `::text = ?`
		args = append(args, probeText(where[column]))
	}
	rows, err := db.SelectOne[int64](ctx, query, args...)
	if err != nil {
		return nil, err
	}

	return &rows, nil
}

// probeText is a value of a check as text: PostgreSQL writes a boolean as `true` or
// `false` when it is cast to text, and so does this.
func probeText(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case bool:
		return strconv.FormatBool(value)
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	default:
		return fmt.Sprint(value)
	}
}

// probeSettings are the settings a checks file may name, by the keys they have in it. The
// platform's features have the value in effect: what was saved in the admin app, else the
// environment's (spec 049, FR-020). ship.py also asks before the deploy, when the database is
// still the running release's: without the table, nothing was saved.
func probeSettings(ctx context.Context) (map[string]string, error) {
	s := settings.From(ctx)
	on, writes := platformsettings.Unsaved(ctx)
	saved, err := db.SelectOne[bool](ctx, `select to_regclass('public.platform_settings') is not null`)
	if err != nil {
		return nil, err
	}
	if saved {
		on = platformsettings.Effective(ctx)
		if writes, err = platformsettings.WritesToBuildings(ctx); err != nil {
			return nil, err
		}
	}
	api := strings.TrimRight(s.AppURL, "/")

	return map[string]string{
		"app.name":                         s.AppName,
		"app.env":                          s.AppEnv,
		"app.url":                          s.AppURL,
		"app.frontend_url":                 s.Portal,
		"app.admin_url":                    s.Admin,
		"agents.enabled":                   probeText(on.Agents),
		"agents.partners_enabled":          probeText(on.Partners),
		"sign_in_applications.enabled":     probeText(on.SignInApps),
		"agents.resource":                  api + "/mcp",
		"agents.partner_resource":          api + "/api/integration/v1",
		"agents.activity_days":             probeText(s.AgentActivityDays),
		"passkeys.relying_party_id":        s.PasskeyRelyingParty,
		"branding.addresses_enabled":       probeText(s.AddressesEnabled),
		"branding.domain":                  s.AddressesDomain,
		"branding.dns_check":               probeText(s.AddressesDNSCheck),
		"branding.certificate_probe":       s.CertificateProbe,
		"branding.platform_name":           on.PlatformName,
		"branding.platform_url":            on.PlatformSite,
		"assistant.enabled":                probeText(on.Assistant),
		"assistant.help_enabled":           probeText(on.AssistantHelp),
		"assistant.provider":               s.Assistant.Provider,
		"adapters.enabled":                 probeText(s.Adapters),
		"adapters.building_writes_enabled": probeText(writes),
		"adapters.webhook_public_url":      s.WebhookPublicURL,
		"billing.currency":                 s.Billing.Currency,
		"deployment.demo_enabled":          probeText(s.StagingDemo),
		"deployment.recovery_mode":         probeText(s.RecoveryMode),
		"deployment.ops_enabled":           probeText(s.OpsEnabled),
		"deployment.expected_simulators":   probeText(s.ExpectedSimulators),
	}, nil
}

// ReconcileNotifications is `notifications:reconcile {incident-key...}`: it closes the
// service incidents Alertmanager no longer reports, which a restart of it leaves open.
// The arguments are the incidents still reported; tooling/release/pilot/
// reconcile_notifications.py asks Alertmanager for them and calls this only with its
// answer. An incident heard of in the last two minutes is left alone.
type ReconcileNotifications struct{ keys string }

func (*ReconcileNotifications) Name() string { return "notifications:reconcile" }
func (*ReconcileNotifications) Description() string {
	return "Close service incidents that monitoring no longer reports"
}

func (r *ReconcileNotifications) Flags(flags *flag.FlagSet) {
	flags.StringVar(&r.keys, "reported", "unset", "The incident keys still reported, separated by commas; empty when there are none")
}

var incidentKey = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (r *ReconcileNotifications) Run(ctx context.Context, c *console.Console) error {
	if r.keys == "unset" {
		return refuse(c, "Give the incidents still reported as --reported.")
	}
	reported := strings.FieldsFunc(r.keys, func(r rune) bool { return r == ',' })
	for _, key := range reported {
		if !incidentKey.MatchString(key) {
			return refuse(c, "Not an incident's key.")
		}
	}
	closed, err := devices.CloseUnreportedIncidents(ctx, reported, date.Now(ctx).UTC().Truncate(time.Second))
	if err != nil {
		return err
	}
	c.Line(fmt.Sprintf(`{"reconciled":%d}`, closed))

	return nil
}
