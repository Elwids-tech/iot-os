package commands

import (
	"context"
	"flag"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/console"

	"app/domain/adapters"
	"app/domain/agents"
	"app/domain/assistant"
	"app/domain/authentication"
	"app/domain/devices"
	"app/domain/integrations"
	"app/domain/reports"
	"app/domain/signin"
	"app/domain/signup"
)

// PruneAlertNotifications is the PHP application's `alerts:prune-notifications`.
type PruneAlertNotifications struct{}

func (*PruneAlertNotifications) Name() string { return "alerts:prune-notifications" }
func (*PruneAlertNotifications) Description() string {
	return "Delete alert notifications older than 90 days"
}

func (*PruneAlertNotifications) Run(ctx context.Context, c *console.Console) error {
	notifications, summaries, err := devices.PruneAlertNotifications(ctx)
	if err != nil {
		return err
	}
	c.Info("Pruned " + strconv.FormatInt(notifications, 10) + " alert notifications.")
	if summaries > 0 {
		c.Info("Pruned " + strconv.FormatInt(summaries, 10) + " push summaries.")
	}

	return nil
}

// pruneAlertNotifications is the scheduled run.
func pruneAlertNotifications(ctx context.Context) error {
	_, _, err := devices.PruneAlertNotifications(ctx)

	return err
}

// PruneLedgers is the PHP application's `devices:prune-ledgers`.
type PruneLedgers struct{}

func (*PruneLedgers) Name() string { return "devices:prune-ledgers" }
func (*PruneLedgers) Description() string {
	return "Remove runtime outbox and inbox rows that no longer protect against redelivery"
}

func (*PruneLedgers) Run(ctx context.Context, c *console.Console) error {
	outbox, inbox, err := devices.PruneLedgerRows(ctx)
	if err != nil {
		return err
	}
	c.Info("Pruned " + count(outbox) + " published outbox events and " + count(inbox) + " inbox entries.")

	return nil
}

// RecoverAssistant is the PHP application's `assistant:recover`.
type RecoverAssistant struct{}

func (*RecoverAssistant) Name() string { return "assistant:recover" }
func (*RecoverAssistant) Description() string {
	return "Release reservations and close interrupted assistant responses"
}

func (*RecoverAssistant) Run(ctx context.Context, c *console.Console) error {
	if err := assistant.Recover(ctx); err != nil {
		return err
	}
	c.Info("Stale assistant runs recovered.")

	return nil
}

// PruneAgents is the PHP application's `agents:prune`.
type PruneAgents struct{}

func (*PruneAgents) Name() string { return "agents:prune" }
func (*PruneAgents) Description() string {
	return "Remove unused agent clients, old agent activity and old sign-ins to other applications, and expire stale proposals"
}

func (*PruneAgents) Run(ctx context.Context, c *console.Console) error {
	clients, activity, proposals, signIns, err := pruneAgents(ctx)
	if err != nil {
		return err
	}
	if signIns > 0 {
		c.Info("Removed " + count(signIns) + " old sign-ins to other applications.")
	}
	c.Info("Removed " + count(clients) + " unused agent clients and " + count(activity) + " activity records; expired " + count(proposals) + " proposals.")

	return nil
}

func pruneAgents(ctx context.Context) (clients, activity, proposals, signIns int64, err error) {
	if clients, activity, proposals, err = agents.Prune(ctx); err == nil {
		signIns, err = signin.Prune(ctx)
	}
	if err == nil {
		err = signin.PruneNotices(ctx)
	}

	return
}

// PruneAdapterRecords is the PHP application's `adapters:prune`.
type PruneAdapterRecords struct{}

func (*PruneAdapterRecords) Name() string { return "adapters:prune" }
func (*PruneAdapterRecords) Description() string {
	return "Delete adapter deliveries, poll runs and outcome counts older than their retention"
}

func (*PruneAdapterRecords) Run(ctx context.Context, c *console.Console) error {
	pruned, err := adapters.Prune(ctx)
	if err != nil {
		return err
	}
	c.Info("Pruned " + count(pruned.Deliveries) + " deliveries, " + count(pruned.Runs) + " poll runs, " + count(pruned.Counts) +
		" outcome counts and " + count(pruned.Reports) + " report ids.")

	return nil
}

// PruneStreamSessions is the PHP application's `integrations:prune-stream-sessions`.
type PruneStreamSessions struct{}

func (*PruneStreamSessions) Name() string { return "integrations:prune-stream-sessions" }
func (*PruneStreamSessions) Description() string {
	return "Remove telemetry stream session rows that no longer count against a limit or interest an operator"
}

func (*PruneStreamSessions) Run(ctx context.Context, c *console.Console) error {
	deleted, err := integrations.PruneStreamSessions(ctx)
	if err != nil {
		return err
	}
	c.Info("Pruned " + count(deleted) + " telemetry stream sessions older than " + strconv.Itoa(integrations.StreamKeepDays) + " days.")

	return nil
}

// PruneKeptSignIns is the PHP application's `auth:prune-kept-sign-ins`.
type PruneKeptSignIns struct{}

func (*PruneKeptSignIns) Name() string { return "auth:prune-kept-sign-ins" }
func (*PruneKeptSignIns) Description() string {
	return "Delete kept sign-ins that ended or expired more than 30 days ago"
}

func (*PruneKeptSignIns) Run(ctx context.Context, c *console.Console) error {
	deleted, err := authentication.PruneKeptSignIns(ctx)
	if err != nil {
		return err
	}
	c.Info("Pruned " + count(deleted) + " kept sign-ins.")

	return nil
}

// PruneSignUps is the PHP application's `sign-ups:prune`.
type PruneSignUps struct{}

func (*PruneSignUps) Name() string { return "sign-ups:prune" }
func (*PruneSignUps) Description() string {
	return "Delete sign-ups never confirmed within 7 days and refused ones older than 30 days"
}

func (*PruneSignUps) Run(ctx context.Context, c *console.Console) error {
	waiting, refused, err := signup.Prune(ctx)
	if err != nil {
		return err
	}
	c.Info("Pruned " + count(waiting) + " unconfirmed and " + count(refused) + " refused sign-ups.")

	return nil
}

// purgeKeep is how long `passport:purge` keeps an expired item by default (--hours=168).
const purgeKeep = 168 * time.Hour

// PurgePassport is laravel/passport's `passport:purge`, which the PHP application
// schedules.
type PurgePassport struct {
	revoked, expired bool
	hours            int
}

func (*PurgePassport) Name() string { return "passport:purge" }
func (*PurgePassport) Description() string {
	return "Purge revoked and / or expired tokens and authentication codes"
}

func (p *PurgePassport) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&p.revoked, "revoked", false, "Only purge revoked tokens and authentication codes")
	flags.BoolVar(&p.expired, "expired", false, "Only purge expired tokens and authentication codes")
	flags.IntVar(&p.hours, "hours", 168, "The number of `hours` to retain expired tokens")
}

func (p *PurgePassport) Run(ctx context.Context, c *console.Console) error {
	revoked := p.revoked || !p.expired
	var keep time.Duration
	if p.expired || !p.revoked {
		keep = time.Duration(p.hours) * time.Hour
	}
	if err := agents.Purge(ctx, revoked, keep); err != nil {
		return err
	}
	var parts []string
	if revoked {
		parts = append(parts, "revoked items")
	}
	if keep > 0 {
		parts = append(parts, "items expired for more than "+longDuration(keep))
	}
	c.Info("Purged " + strings.Join(parts, " and ") + ".")

	return nil
}

// longDuration is Carbon's longAbsoluteDiffForHumans for a whole number of hours: the
// largest unit, rounded down ("1 week" for 168 hours, "2 days" for 50).
func longDuration(d time.Duration) string {
	hours := int(d / time.Hour)
	for _, unit := range []struct {
		name  string
		hours int
	}{{"year", 365 * 24}, {"month", 30 * 24}, {"week", 7 * 24}, {"day", 24}, {"hour", 1}} {
		if n := hours / unit.hours; n > 0 || unit.hours == 1 {
			if n == 1 {
				return "1 " + unit.name
			}

			return strconv.Itoa(n) + " " + unit.name + "s"
		}
	}

	return ""
}

func count(n int64) string { return strconv.FormatInt(n, 10) }

// PrepareReports is `reports:prepare` (spec 046 US6).
type PrepareReports struct{}

func (*PrepareReports) Name() string { return "reports:prepare" }
func (*PrepareReports) Description() string {
	return "Prepare the reports whose day and time have come, and remind of drafts that wait"
}

func (*PrepareReports) Run(ctx context.Context, c *console.Console) error {
	prepared, err := reports.PrepareDue(ctx)
	if err != nil {
		return err
	}
	c.Info("Prepared " + count(int64(prepared)) + " editions of reports.")

	return nil
}

// RevealMutedAlerts is `connectivity:reveal-muted` (spec 018, D8).
type RevealMutedAlerts struct{}

func (*RevealMutedAlerts) Name() string { return "connectivity:reveal-muted" }
func (*RevealMutedAlerts) Description() string {
	return "Show the offline alerts whose mutes have ended and that are still open"
}

func (*RevealMutedAlerts) Run(ctx context.Context, c *console.Console) error {
	shown, err := devices.RevealMuted(ctx)
	if err != nil {
		return err
	}
	c.Info("Showed " + count(int64(shown)) + " offline alerts.")

	return nil
}

// PruneReports is `reports:prune` (spec 046).
type PruneReports struct{}

func (*PruneReports) Name() string { return "reports:prune" }
func (*PruneReports) Description() string {
	return "Delete the figures no report draft shows any more, and the files of deleted reports"
}

func (*PruneReports) Run(ctx context.Context, c *console.Console) error {
	calculations, folders, err := reports.Prune(ctx)
	if err != nil {
		return err
	}
	c.Info("Deleted " + count(calculations) + " calculations of reports and " + count(folders) + " folders of files.")

	return nil
}
