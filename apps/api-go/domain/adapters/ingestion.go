package adapters

import (
	"context"
	"errors"
	"strconv"
	"time"

	"go.laravel.com/db"

	"app/support/php"
	"app/support/rules"
)

// The data source half of the PHP application's IngestionDiagnostics (spec 004 FR-022,
// spec 020 FR-074): its status, its source's connectivity and its decoder's fixture
// tests, each ok, problem or unknown with a detail. A fact it cannot establish is
// unknown, never ok.

// IngestionCheck is one check as IngestionDiagnostics::check writes it.
func IngestionCheck(check, status, detail string) *php.Object {
	out := php.NewObject()
	out.Set("check", check)
	out.Set("status", status)
	out.Set("detail", detail)

	return out
}

// Diagnosed is a data source of an organization with its checks, for the agent tool
// get_ingestion_diagnostics; nil where the organization has no such source.
type Diagnosed struct {
	UUID   string
	Name   string
	Checks php.List
}

// Diagnose is IngestionDiagnostics::adapter of the organization's data source uuid.
func Diagnose(ctx context.Context, organizationID int64, uuid string, now time.Time) (*Diagnosed, error) {
	found, err := db.Select[adapterRow](ctx, `select `+adapterColumns+` from public.device_adapters
		where organization_id = ? and uuid::text = lower(?) order by id limit 1`, organizationID, uuid)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	checks, err := ingestionChecks(ctx, &found[0], now)
	if err != nil {
		return nil, err
	}

	return &Diagnosed{UUID: found[0].UUID, Name: found[0].Name, Checks: checks}, nil
}

// IngestionChecks is IngestionDiagnostics::adapter of the data source id, the checks a
// device it feeds adds to its own.
func IngestionChecks(ctx context.Context, id int64, now time.Time) (php.List, error) {
	adapter, err := adapterByID(ctx, id)
	if err != nil || adapter == nil {
		return nil, err
	}

	return ingestionChecks(ctx, adapter, now)
}

func ingestionChecks(ctx context.Context, a *adapterRow, now time.Time) (php.List, error) {
	health := a.health()
	var applied *revisionRow
	if a.Applied != nil {
		// AdapterRevision::where('uuid', ...): whichever source's revision it is.
		found, err := db.Select[revisionRow](ctx, `select `+revisionColumns+` from public.device_adapter_revisions where uuid::text = ? order by id limit 1`, *a.Applied)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			applied = &found[0]
		}
	}

	status := "unknown"
	switch a.Status {
	case "running":
		status = "ok"
	case "failed":
		status = "problem"
	}
	detail := `Adapter "` + a.Name + `" is ` + a.Status
	if a.Diagnostic != nil && rules.Truthy(*a.Diagnostic) {
		detail += ": " + *a.Diagnostic
	} else {
		detail += "."
	}
	source, err := sourceCheck(ctx, a, health, now)
	if err != nil {
		return nil, err
	}

	return php.List{IngestionCheck("adapter_status", status, detail), source, decoderCheck(applied)}, nil
}

// decoderCheck is the fixture tests of the decoder revision the source runs.
func decoderCheck(applied *revisionRow) *php.Object {
	if applied == nil {
		return IngestionCheck("decoder_tests", "unknown", "No decoder revision is deployed.")
	}
	var test php.Value
	if applied.TestResult != nil {
		test, _ = php.Decode([]byte(*applied.TestResult))
	}
	prefix := "Decoder revision " + strconv.FormatInt(applied.Revision, 10) + " fixture tests: "
	switch test.(type) {
	case *php.Object, php.List:
	default:
		return IngestionCheck("decoder_tests", "unknown", prefix+"not run.")
	}
	valid := get(test, "valid")
	status := "problem"
	if valid == true {
		status = "ok"
	}
	if rules.Truthy(valid) {
		return IngestionCheck("decoder_tests", status, prefix+"passed.")
	}

	return IngestionCheck("decoder_tests", status, prefix+"failed.")
}

// sourceCheck is the source's connectivity, worded for MQTT brokers, webhooks or polling.
func sourceCheck(ctx context.Context, a *adapterRow, health *php.Object, now time.Time) (*php.Object, error) {
	upstream := get(health, "upstream_connected")
	lastMessage := ", no message recorded."
	if last := get(health, "last_message_at"); last != nil {
		text, err := interpolated(last)
		if err != nil {
			return nil, err
		}
		lastMessage = ", last message " + text + "."
	}

	kind := a.sourceType()
	if kind == "webhook" || kind == "poll" {
		var webhook, polling *php.Object
		var err error
		if kind == "webhook" {
			webhook, err = webhookSummary(ctx, a, now)
		} else {
			polling, err = pollingSummary(ctx, a)
		}
		if err != nil {
			return nil, err
		}
		state := sourceState(a, webhook, polling, now)
		status := "unknown"
		switch get(state, "state") {
		case "receiving", "polling":
			status = "ok"
		case "rejecting", "retrying", "stopped", "idle":
			status = "problem"
		}
		if status == "ok" && upstream == false {
			status = "problem"
		}
		named := "Polling source"
		if kind == "webhook" {
			named = "Webhook source"
		}
		label, _ := get(state, "label").(string)
		text := named + ": " + label
		if detail := get(state, "detail"); rules.Truthy(detail) {
			text += " (" + rules.String(detail) + ")"
		}

		return IngestionCheck("adapter_connectivity", status, text+"; platform "+flag(upstream)+lastMessage), nil
	}

	connected, reported := health.Get("source_connected")
	status := "problem"
	switch {
	case !reported:
		status = "unknown"
	case connected == true && (upstream == nil || upstream == true):
		status = "ok"
	}

	return IngestionCheck("adapter_connectivity", status, "Source broker "+flag(connected)+", platform "+flag(upstream)+lastMessage), nil
}

// flag is a connection flag in words; anything but true or false is unknown.
func flag(value php.Value) string {
	switch value {
	case true:
		return "connected"
	case false:
		return "disconnected"
	}

	return "unknown"
}

// interpolated is a value as PHP writes it into a string; an array there is an error.
func interpolated(value php.Value) (string, error) {
	switch value.(type) {
	case *php.Object, php.List:
		return "", errArrayToString
	}

	return rules.String(value), nil
}

// PHP warns, and the application turns the warning into an error.
var errArrayToString = errors.New("Array to string conversion")
