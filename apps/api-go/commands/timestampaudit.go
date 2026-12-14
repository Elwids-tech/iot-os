package commands

import (
	"context"
	"strconv"

	"go.laravel.com/console"

	"app/domain/adapters"
)

// TimestampAudit is the PHP application's `adapters:timestamp-audit`, a report for the
// release notes; its table is drawn in this build's style, with PHP's columns.
type TimestampAudit struct{}

func (TimestampAudit) Name() string { return "adapters:timestamp-audit" }

func (TimestampAudit) Description() string {
	return "List deployed adapters whose location readings will become receipt-timed"
}

func (TimestampAudit) Run(ctx context.Context, out *console.Console) error {
	found, err := adapters.TimestampAudit(ctx)
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, adapter := range found {
		rows = append(rows, []string{strconv.FormatInt(adapter.OrganizationID, 10), adapter.UUID, adapter.Name, strconv.FormatInt(adapter.Bindings, 10)})
	}
	out.Table([]string{"Organization", "Adapter", "Name", "Devices with a location binding"}, rows)
	if len(rows) > 0 {
		out.Line("These adapters need a decoder that returns observedAt.")
	} else {
		out.Line("No deployed adapter is affected.")
	}

	return nil
}
