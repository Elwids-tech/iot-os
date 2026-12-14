package commands

import (
	"context"
	"fmt"

	"go.laravel.com/console"

	"app/domain/devices"
)

// ReprovisionBroker is the PHP application's `devices:reprovision-broker`, which the
// release tooling runs after a broker is replaced.
type ReprovisionBroker struct{}

func (ReprovisionBroker) Name() string { return "devices:reprovision-broker" }

func (ReprovisionBroker) Description() string {
	return "Reapply existing managed credentials and tenant ACLs without rotating device passwords"
}

func (ReprovisionBroker) Run(ctx context.Context, out *console.Console) error {
	done, err := devices.ReprovisionBroker(ctx)
	if err != nil {
		return err
	}
	out.Info(fmt.Sprintf("Reprovisioned %d connections and %d managed gateways.", done.Connections, done.Gateways))
	if len(done.Failed) == 0 {
		return nil
	}
	out.Error("Not reprovisioned (broker-admin accepts host-, edge- and simulator usernames only; docs/ops/broker.md):")
	for _, line := range done.Failed {
		out.Line("  " + line)
	}

	return console.Exit(1)
}
