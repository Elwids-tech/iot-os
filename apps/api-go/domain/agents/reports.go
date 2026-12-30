package agents

import (
	"context"

	"app/domain/access"
	"app/domain/devices"
	"app/domain/reports"
	"app/support/php"
	"app/support/settings"
)

// The report tools (spec 046 US3, contracts/agent-tools.md): what a person's own agent reads and
// saves of the management reports. domain/reports has them.
func init() {
	toolRuns["list_reports"] = func(ctx context.Context, _ *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		return reports.AgentList(ctx, in, settings.From(ctx).Portal, arguments)
	}
	toolRuns["get_report"] = func(ctx context.Context, _ *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		return reports.AgentGet(ctx, in, settings.From(ctx).Portal, arguments)
	}
	toolRuns["save_report"] = func(ctx context.Context, _ *agentCall, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
		return reports.AgentSave(ctx, in, settings.From(ctx).Portal, arguments)
	}
}
