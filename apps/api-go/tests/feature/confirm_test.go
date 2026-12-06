package feature_test

import (
	"testing"

	"app/tests"
)

// Confirming the password before a security change (spec 041, T046; spec 034),
// replayed against what the PHP application answered. The `password.confirm` guard is
// tested with the first route that uses it (two-step enrolment).

func Test_v1_auth_confirm_password_ConfirmsTheSignedInPersonsPassword(t *testing.T) {
	client := tests.New(t)
	guest := tests.NewBrowser(t, client.Client)
	guest.Replay("csrf-cookie")
	guest.Replay("confirm.guest")

	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("confirm.login.csrf-cookie")
	browser.Replay("confirm.login")
	for _, name := range []string{"empty", "number", "spaces"} {
		browser.Replay("confirm.check." + name)
	}
	browser.Replay("confirm.wrong")
	browser.Replay("confirm.right")
	browser.Replay("confirm.again")
	browser.Replay("confirm.limited")
}
