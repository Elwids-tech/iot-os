package adapters

import (
	"slices"

	"app/support/php"
	"app/support/rules"
)

// The rules a report is judged by, written as the PHP application writes them and
// judged by support/rules as Laravel's validator judges them.

// eventRules is AdapterController::event's rules. The states a report may name depend
// on its kind.
func eventRules(kind php.Value) [][2]string {
	states := "polling,retrying,stopped"
	if kind == "connection_status" {
		states = "connected,unreachable,stopped"
	}

	return [][2]string{
		{"adapter_uuid", "required|uuid"}, {"revision_uuid", "nullable|uuid"},
		{"kind", "required|in:sample,health,diagnostic,poll_run,failure,outcomes,connection_status,refused_points,server_certificate"},
		{"source_device_id", "required_if:kind,sample|string|max:128"}, {"sparkplug_device_id", "required_if:kind,sample|string|max:80"},
		{"preview", "required_if:kind,sample|array"}, {"retained", "sometimes|boolean"}, {"source_connected", "sometimes|boolean"},
		{"upstream_connected", "sometimes|boolean"}, {"source_state", "sometimes|in:polling,retrying,stopped"},
		{"run_id", "required_if:kind,poll_run|string|max:64"}, {"started_at", "required_if:kind,poll_run|date"},
		{"outcome", "required_if:kind,poll_run|in:ok,empty,partial,retrying,stopped"}, {"state", "required_if:kind,poll_run,connection_status|in:" + states},
		{"report_id", "required_if:kind,failure,outcomes|string|max:64"}, {"reason", "nullable|string|max:300"}, {"error", "nullable|string|max:300"},
		{"input", "nullable|array"}, {"source", "sometimes|in:mqtt,webhook,poll"}, {"bucket", "required_if:kind,outcomes|date"},
		{"counts", "required_if:kind,outcomes|array"},
		// An OPC UA source (spec 038): the connection it reads through, its state, the
		// points it could not collect, and a server certificate that changed.
		{"connection_uuid", "required_if:kind,connection_status,refused_points,server_certificate|uuid"},
		{"since", "required_if:kind,connection_status|date"}, {"message", "nullable|string|max:300"}, {"fix", "nullable|string|max:300"},
		{"security", "nullable|array"}, {"limits", "nullable|array"},
		{"points_read", "required_if:kind,connection_status|integer|min:0"}, {"points_bad", "required_if:kind,connection_status|integer|min:0"},
		{"values_last_minute", "required_if:kind,connection_status|integer|min:0"}, {"clock_difference_ms", "nullable|integer"},
		{"points", "present_if:kind,refused_points|array|max:1000"}, {"polled", "present_if:kind,refused_points|array|max:1000"},
		{"points.*.source_id", "required|string|max:1024"}, {"points.*.key", "required|string|max:64"}, {"points.*.reason", "required|string|max:300"},
		{"polled.*.source_id", "required|string|max:1024"}, {"polled.*.key", "required|string|max:64"}, {"polled.*.reason", "required|string|max:300"},
		{"presented", "required_if:kind,server_certificate|array"}, {"presented.fingerprint", "required_with:presented|string|regex:^[0-9a-f]{64}$"},
		{"presented.subject", "nullable|string|max:1024"}, {"presented.valid_from", "nullable|date"}, {"presented.valid_to", "nullable|date"},
		{"presented.application_uri", "nullable|string|max:1024"}, {"presented.der", "required_with:presented|string|max:16384"},
	}
}

// What the reports use of support/rules, by the names they had here.
var (
	validate  = rules.Validate
	contains  = slices.Contains[[]string, string]
	parseTime = rules.ParseTime
	whole     = rules.Whole
	truthy    = rules.Truthy
	phpString = rules.String
	numeric   = rules.Numeric
	integer   = rules.Integer
	boolean   = rules.Boolean
	isArray   = rules.IsArray
	required  = rules.Required
)
