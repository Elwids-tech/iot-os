package feature_test

import (
	"testing"

	"app/tests"
)

// A device's latest readings (spec 041, T036), measured against what the PHP
// application answers the same cast, with the device runtime faked on both sides
// (tooling/api-go/record-examples.php, tests/runtime.go).

// signedIn opens a browser signed in the way the recorded browser was, on an
// application whose runtime is the fake.
func signedIn(t *testing.T, who string) *tests.Browser {
	t.Helper()
	client, runtime := tests.NewWithRuntime(t)
	browser := tests.NewBrowser(t, client.Client)
	browser.Runtime = runtime
	browser.Replay("latest.login." + who + ".csrf-cookie")
	browser.Replay("latest.login." + who)

	return browser
}

func Test_device_latest_AnswersAGuest401(t *testing.T) {
	tests.NewBrowser(t, tests.New(t).Client).Replay("latest.guest")
}

func Test_device_latest_PassesTheRuntimesReadingsOn(t *testing.T) {
	browser := signedIn(t, "admin")

	// The configuration it runs, the one it last ran, and none.
	for _, example := range []string{"latest", "latest.last-applied", "latest.unconfigured"} {
		browser.Replay(example)
	}
}

func Test_device_latest_SaysWhatTheRuntimeCouldNotDo(t *testing.T) {
	browser := signedIn(t, "admin")

	for _, example := range []string{
		"latest.runtime-422", "latest.runtime-422.no-message", "latest.runtime-504", "latest.runtime-504.no-message",
		"latest.runtime-500", "latest.runtime-404", "latest.runtime-401", "latest.runtime-refused",
		"latest.runtime-null", "latest.runtime-text", "latest.runtime-empty",
	} {
		browser.Replay(example)
	}
}

// PHP's method returns an array, so a runtime that answers a bare number fails there.
func Test_device_latest_FailsWhereThePHPApplicationFails(t *testing.T) {
	browser := signedIn(t, "admin")

	tests.ExpectServerError(t)
	browser.Replay("latest.runtime-number")
}

func Test_device_latest_NeedsARuntime(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)
	browser.Replay("latest.login.admin.csrf-cookie")
	browser.Replay("latest.login.admin")

	browser.Replay("latest.not-configured")
}

// A device of a hosted organization keeps its installation and serial, not the pipe
// owner's adapter revision (spec 031).
func Test_device_latest_HidesThePipeOwnersAdapterRevision(t *testing.T) {
	signedIn(t, "admin").Replay("latest.hosted")
}

func Test_device_latest_IsOneOrganizationsOwn(t *testing.T) {
	browser := signedIn(t, "admin")

	for _, example := range []string{
		"latest.device-elsewhere", "latest.unknown-device", "latest.not-a-uuid", "latest.unknown-organization",
		"latest.other-organization", "latest.other-organization.unknown-device",
	} {
		browser.Replay(example)
	}
}

func Test_device_latest_NeedsThePermission(t *testing.T) {
	signedIn(t, "viewer").Replay("latest.viewer")

	nobody := signedIn(t, "nobody")
	nobody.Replay("latest.no-permission")
	nobody.Replay("latest.no-permission.device-elsewhere")
}

func Test_device_latest_RefusesThoseWhoOweASecondStep(t *testing.T) {
	signedIn(t, "super").Replay("latest.super")
}
