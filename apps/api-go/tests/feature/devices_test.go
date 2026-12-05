package feature_test

import (
	"testing"

	"app/tests"
)

// An organization's device list (spec 041, T035), measured against what the PHP
// application answers the same cast (tooling/api-go/record-examples.php).

// as opens a browser signed in the way the recorded browser was.
func as(t *testing.T, who string) *tests.Browser {
	t.Helper()
	browser := tests.NewBrowser(t, tests.New(t).Client)
	browser.Replay("devices.login." + who + ".csrf-cookie")
	browser.Replay("devices.login." + who)

	return browser
}

func Test_device_index_AnswersAGuest401(t *testing.T) {
	browser := tests.NewBrowser(t, tests.New(t).Client)

	browser.Replay("devices.guest")
}

func Test_device_index_ListsTheOrganizationsDevices(t *testing.T) {
	browser := as(t, "admin")

	browser.Replay("devices.index")
}

func Test_device_index_Pages(t *testing.T) {
	browser := as(t, "admin")

	for _, example := range []string{"devices.page-2", "devices.page-beyond"} {
		browser.Replay(example)
	}
}

func Test_device_index_Sorts(t *testing.T) {
	browser := as(t, "admin")

	for _, sort := range []string{"name", "-name", "code", "-code", "last_seen", "-last_seen", "created", "-created"} {
		browser.Replay("devices.sort." + sort)
	}
}

func Test_device_index_FiltersByLifecycle(t *testing.T) {
	browser := as(t, "admin")

	for _, lifecycle := range []string{"registered", "active", "deactivated", "archived", "current"} {
		browser.Replay("devices.lifecycle." + lifecycle)
	}
}

func Test_device_index_FiltersByStatus(t *testing.T) {
	browser := as(t, "admin")

	for _, status := range []string{"online", "offline", "unseen", "unknown", "unconfigured", "updating", "failed", "deactivated", "archived", "offline_alert", "two"} {
		browser.Replay("devices.status." + status)
	}
}

func Test_device_index_SearchesAndFilters(t *testing.T) {
	browser := as(t, "admin")

	for _, example := range []string{
		"devices.search", "devices.search.code", "devices.search.like", "devices.search.empty", "devices.tag", "devices.tag.none",
		"devices.site", "devices.entity", "devices.entity.unknown", "devices.gateway", "devices.gateway.other", "devices.profile", "devices.combined",
	} {
		browser.Replay(example)
	}
}

func Test_device_index_RefusesInvalidFilters(t *testing.T) {
	browser := as(t, "admin")

	for _, example := range []string{"devices.invalid", "devices.invalid.types", "devices.invalid.empty", "devices.invalid.shapes", "devices.per-page.signed"} {
		browser.Replay(example)
	}
}

// A device on another organization's gateway sees its source, and nothing of the
// gateway behind it (spec 031).
func Test_device_index_ShowsAHostedDeviceItsPipeOnly(t *testing.T) {
	browser := as(t, "admin")

	browser.Replay("devices.hosted")
}

func Test_device_index_IsOneOrganizationsOwn(t *testing.T) {
	browser := as(t, "admin")

	for _, example := range []string{"devices.other-organization", "devices.unknown-organization", "devices.not-a-uuid"} {
		browser.Replay(example)
	}
}

func Test_device_index_NeedsThePermission(t *testing.T) {
	as(t, "viewer").Replay("devices.viewer")
	as(t, "nobody").Replay("devices.no-permission")
}

func Test_device_index_RefusesThoseWhoOweASecondStep(t *testing.T) {
	as(t, "super").Replay("devices.super")
	as(t, "required").Replay("devices.two-step-owed")
}
