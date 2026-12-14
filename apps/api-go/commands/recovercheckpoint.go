package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.laravel.com/cache"
	"go.laravel.com/console"
	"go.laravel.com/web"

	"app/support/php"
	"app/support/rules"
	"app/support/runtime"
)

// RecoverWorkflowCheckpoint is the PHP application's
// `devices:recover-workflow-checkpoint`: when workflow evaluation paused because its
// telemetry checkpoint lost continuity, it resumes from the newest retained telemetry,
// with a reason for the runtime's log.
type RecoverWorkflowCheckpoint struct {
	reason string
	force  bool
}

func (*RecoverWorkflowCheckpoint) Name() string { return "devices:recover-workflow-checkpoint" }

func (*RecoverWorkflowCheckpoint) Description() string {
	return "Resume paused workflow evaluation after its telemetry checkpoint lost continuity"
}

func (c *RecoverWorkflowCheckpoint) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.reason, "reason", "", "Recorded in the runtime log")
	flags.BoolVar(&c.force, "force", false, "Skip the confirmation prompt")
}

func (c *RecoverWorkflowCheckpoint) Run(ctx context.Context, out *console.Console) error {
	answer, refused, err := runtime.Get(ctx, "/internal/status", nil)
	if err := runtimeFailed(refused, err); err != nil {
		return err
	}
	status, _ := php.ObjectOf(answer)
	workflows := field(status, "workflows")
	fault := field(workflows, "fault")
	if code, _ := valueOf(fault, "code").(string); code != "checkpoint_continuity" {
		state := "unknown"
		if value := valueOf(workflows, "state"); value != nil {
			state = rules.String(value)
		}
		out.Info("Workflow evaluation is " + state + "; there is no lost checkpoint to recover.")

		return nil
	}
	out.Warn("Workflow evaluation has been paused since " + rules.String(valueOf(fault, "since")) + ": " + rules.String(valueOf(fault, "message")))
	out.Line("Recovery resumes evaluation from the newest retained telemetry. Readings between the old checkpoint and now are never evaluated, so alerts and actions they would have caused will not happen. Device data, history and commands are unaffected.")
	reason := c.reason
	if reason == "" && !c.force {
		if reason, err = out.Ask(ctx, "Reason for the incident record"); err != nil {
			return err
		}
	}
	if utf8.RuneCountInString(strings.TrimSpace(reason)) < 3 {
		out.Error("A reason of at least three characters is required.")

		return console.Exit(1)
	}
	if !c.force {
		resume, err := out.Confirm(ctx, "Skip the unevaluated telemetry and resume workflow evaluation?", false)
		if err != nil {
			return err
		}
		if !resume {
			out.Line("Nothing changed.")

			return console.Exit(1)
		}
	}
	// The status the portal shows is read afresh after this.
	if err := cache.Forget(ctx, "devices.runtime-status"); err != nil {
		return err
	}
	body := php.NewObject()
	body.Set("reason", strings.TrimSpace(reason))
	answer, refused, err = runtime.Post(ctx, "/internal/rules/checkpoint/rebaseline", body)
	if err := runtimeFailed(refused, err); err != nil {
		return err
	}
	result, _ := php.ObjectOf(answer)
	or := func(object *php.Object, key string) string {
		if value := valueOf(object, key); value != nil {
			return rules.String(value)
		}

		return "?"
	}
	out.Info(fmt.Sprintf("Workflow evaluation resumes after stream sequence %s (previous checkpoint: sequence %s on stream created %s).",
		or(field(result, "current"), "sequence"), or(field(result, "previous"), "sequence"), or(field(result, "previous"), "stream_created")))

	return nil
}

// runtimeFailed is what RuntimeClient throws when the runtime cannot answer: its
// message, ending the command.
func runtimeFailed(refused *web.Response, err error) error {
	if err != nil || refused == nil {
		return err
	}
	message := "The device runtime could not complete this request."
	if body, ok := php.Decode(refused.Body); ok {
		if object, isObject := php.ObjectOf(body); isObject {
			if text, isText := valueOf(object, "message").(string); isText {
				message = text
			}
		}
	}

	return errors.New(message)
}

func valueOf(object *php.Object, key string) php.Value {
	if object == nil {
		return nil
	}
	value, _ := object.Get(key)

	return value
}

func field(object *php.Object, key string) *php.Object {
	found, _ := php.ObjectOf(valueOf(object, key))

	return found
}
