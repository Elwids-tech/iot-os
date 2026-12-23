package feature_test

import (
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"

	"app/tests"
)

// A dashboard (spec 041, T037), measured against what the PHP application answers the
// same cast (tooling/api-go/record-examples.php). Opening one records when the person
// last did; the replay checks that moment is a time, not the same time.

// onDashboards opens a browser signed in the way the recorded browser was.
func onDashboards(t *testing.T, who string) (*tests.Browser, *laraveltest.Client) {
	t.Helper()
	client := tests.New(t)
	browser := tests.NewBrowser(t, client.Client)
	browser.Replay("dashboard.login." + who + ".csrf-cookie")
	browser.Replay("dashboard.login." + who)

	return browser, client
}

func Test_dashboard_show_AnswersAGuest401(t *testing.T) {
	tests.NewBrowser(t, tests.New(t).Client).Replay("dashboard.guest")
}

// The read fills in what legacy panels lack, keeps PHP's reading of the stored JSON,
// and names the panels' devices that moved elsewhere.
func Test_dashboard_show_ReadsTheDashboardAsThePHPApplicationDoes(t *testing.T) {
	browser, _ := onDashboards(t, "admin")

	for _, example := range []string{"dashboard", "dashboard.restricted", "dashboard.shared", "dashboard.archived", "dashboard.orphan"} {
		browser.Replay(example)
	}
}

// Who may do what: the owner, a share through a role, everyone with the permission.
func Test_dashboard_show_SaysWhatThePersonMayDo(t *testing.T) {
	admin, _ := onDashboards(t, "admin")
	for _, example := range []string{"dashboard.owned", "dashboard.role-share", "dashboard.open", "dashboard.closed"} {
		admin.Replay(example)
	}

	viewer, _ := onDashboards(t, "viewer")
	for _, example := range []string{
		"dashboard.viewer", "dashboard.viewer.shared", "dashboard.viewer.role-share", "dashboard.viewer.owned-archived", "dashboard.viewer.restricted",
	} {
		viewer.Replay(example)
	}
}

// Opening a dashboard again moves the moment it was last opened and keeps the star.
func Test_dashboard_show_RecordsWhenThePersonOpenedIt(t *testing.T) {
	browser, client := onDashboards(t, "admin")
	before := client.Now().Add(-time.Minute)

	browser.Replay("dashboard")
	browser.Replay("dashboard.again")

	seen, err := db.Select[struct {
		Starred      bool
		LastViewedAt time.Time
	}](client.Context(), `select preference.starred, preference.last_viewed_at from public.dashboard_user preference
		join public.dashboards dashboard on dashboard.id = preference.dashboard_id
		join public.users person on person.id = preference.user_id
		where dashboard.name = 'Line overview' and person.email = 'admin@example.test'`)
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || !seen[0].Starred || seen[0].LastViewedAt.Before(before) {
		t.Fatalf("the admin's preference for the dashboard is %+v; want it starred and opened just now", seen)
	}
}

func Test_dashboard_show_IsOneOrganizationsOwn(t *testing.T) {
	browser, _ := onDashboards(t, "admin")

	for _, example := range []string{
		"dashboard.elsewhere", "dashboard.unknown", "dashboard.not-a-uuid", "dashboard.unknown-organization",
		"dashboard.other-organization", "dashboard.other-organization.unknown",
	} {
		browser.Replay(example)
	}
}

func Test_dashboard_show_NeedsThePermission(t *testing.T) {
	browser, _ := onDashboards(t, "nobody")

	for _, example := range []string{"dashboard.no-permission", "dashboard.no-permission.own", "dashboard.no-permission.elsewhere"} {
		browser.Replay(example)
	}
}

func Test_dashboard_show_RefusesThoseWhoOweASecondStep(t *testing.T) {
	browser, _ := onDashboards(t, "super")
	browser.Replay("dashboard.super")
}
