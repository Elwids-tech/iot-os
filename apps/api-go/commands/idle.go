package commands

import (
	"context"

	"go.laravel.com/console"
)

// Idle stands in for a long-running command of the PHP application that is not ported
// yet, so the stack's service for it runs in a Go build: it checks the claim like any
// other process (through the application's ticks) and does no work.
type Idle struct {
	name        string
	description string
}

func (i *Idle) Name() string        { return i.name }
func (i *Idle) Description() string { return i.description }
func (*Idle) LongRunning() bool     { return true }
func (*Idle) WithTicks() bool       { return true }

func (i *Idle) Run(ctx context.Context, c *console.Console) error {
	c.Warn(i.name + " is not ported to this build of the API yet; nothing to do")
	<-ctx.Done()

	return nil
}
