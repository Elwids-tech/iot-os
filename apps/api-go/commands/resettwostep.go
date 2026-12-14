package commands

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"unicode/utf8"

	laravel "go.laravel.com"
	"go.laravel.com/console"
	"go.laravel.com/db"

	"app/domain/authentication"
)

// ResetTwoStep is the PHP application's `auth:reset-two-step`: the server operator
// resets a locked-out person's two-step sign-in where no administrator can sign in
// (spec 034, FR-026), recorded with no causer and the source `console`.
type ResetTwoStep struct {
	reason string
}

func (*ResetTwoStep) Name() string { return "auth:reset-two-step" }

func (*ResetTwoStep) Description() string {
	return "Reset a person's two-step sign-in: remove their authenticator, recovery codes and passkeys and end their sign-ins"
}

func (*ResetTwoStep) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "EMAIL", Description: "The email address of the person who is locked out", Required: true}}
}

func (c *ResetTwoStep) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.reason, "reason", "", "Why the reset is done, for example how their identity was checked")
}

func (c *ResetTwoStep) Run(ctx context.Context, out *console.Console) error {
	reason := strings.TrimSpace(c.reason)
	if reason == "" {
		out.Error(`Give a reason with --reason="…", for example how you checked their identity.`)

		return console.Exit(2)
	}
	if utf8.RuneCountInString(reason) > 500 {
		out.Error("The reason can be at most 500 characters.")

		return console.Exit(2)
	}
	email := strings.TrimSpace(out.Args[0])
	people, err := db.Select[string](ctx, `select id::text from public.users where lower(email) = lower(?) order by id limit 1`, email)
	if err != nil {
		return err
	}
	if len(people) == 0 {
		out.Error(fmt.Sprintf("No person has the email address %s.", email))

		return console.Exit(1)
	}
	person, err := authentication.Users{}.Find(ctx, people[0])
	if err != nil {
		return err
	}
	passkeys, err := authentication.ResetTwoStepFromConsole(ctx, person, reason)
	if err != nil {
		return err
	}
	noun := "passkeys"
	if passkeys == 1 {
		noun = "passkey"
	}
	out.Info(fmt.Sprintf("Two-step sign-in reset for %s: authenticator and recovery codes removed, %d %s removed, signed out everywhere. They have been emailed.",
		person.Email, passkeys, noun))

	return nil
}
