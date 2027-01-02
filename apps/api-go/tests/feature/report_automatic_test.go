package feature_test

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"go.laravel.com/mailtest"

	"app/domain/reports"
)

// A report that is sent without review (spec 046 US6, FR-043, ADR-082): only what the platform
// calculated and wrote, and only when nothing would stop or warn a person. Else it waits, and its
// owner is told once why.

func withoutReview(day, at string) map[string]any {
	return map[string]any{"day": day, "at_time": at, "automatic": true}
}

// monthly is an issued October with somebody who gets the report, on a schedule that sends by itself.
func (m *metering) monthly() map[string]any {
	m.t.Helper()
	report, _ := m.inOctober(nil)
	m.recipients(report, http.StatusOK, map[string]any{"user_id": m.userID("admin@example.test")})
	if shown := m.scheduled(m.asha, report, withoutReview("first_working_day", "08:00")); shown["automatic"] != true {
		m.t.Errorf("the schedule is %v", shown)
	}

	return report
}

// waits is why the latest draft waits, empty when there is none.
func (m *metering) waits() string {
	m.t.Helper()

	return value[string](m.t, m.client, `select coalesce(max(held_reason), '') from public.report_editions where state = 'draft'`)
}

// An AI's last change is remembered however often a person saves after it.
func Test_report_automatic_remembers_what_an_ai_changed(t *testing.T) {
	m := newMetering(t, nil)
	report := m.monthly()
	exec(t, m.client, `insert into public.report_revisions (report_id, revision, definition, origin, created_by, created_at)
		select id, 1000, definition, 'agent', created_by, now() + interval '1 hour' from public.reports`)
	exec(t, m.client, `insert into public.report_revisions (report_id, revision, definition, created_by, created_at)
		select id, 1000 + n, definition, created_by, now() - interval '20 minutes' from public.reports, generate_series(1, 60) n`)
	exec(t, m.client, `update public.reports set revision = 1060`)
	now := m.send(m.asha, http.MethodGet, m.at(report), nil, http.StatusOK)["data"].(map[string]any)
	m.send(m.asha, http.MethodPut, m.at(report), map[string]any{"revision": now["revision"], "definition": m.definition(func(definition map[string]any) { definition["title"] = "Cold rooms, renamed" })}, http.StatusOK)
	if kept := value[int](t, m.client, `select count(*) from public.report_revisions`); kept != 51 {
		t.Errorf("%d versions are kept", kept)
	}
	m.tick("2027-01-01 08:00")
	if got := m.waits(); got != "changed_by_ai" {
		t.Errorf("it waits for %q", got)
	}
}

func Test_report_automatic_needs_an_edition_a_person_issued(t *testing.T) {
	m := newMetering(t, nil)
	report, _ := m.made(m.asha, nil)
	answer := m.send(m.asha, http.MethodPut, m.at(report)+"/schedule", withoutReview("first_day", "08:00"), http.StatusUnprocessableEntity)
	if !strings.Contains(asText(t, answer), "Issue an edition yourself first") {
		t.Errorf("before one was issued it says %v", answer)
	}
	if shown := m.scheduled(m.asha, report, onDay("first_day", "08:00")); shown["automatic"] != false {
		t.Errorf("the schedule is %v", shown)
	}
}

func Test_report_automatic_issues_and_sends_what_the_platform_wrote(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	report := m.monthly()
	if m.tick("2027-01-01 08:00") != 1 {
		t.Fatal("nothing was prepared")
	}
	if got := m.drafts(); got != "2026-10-01 issued, 2026-12-01 issued scheduled" {
		t.Errorf("the editions are %s, and it waits for %q", got, m.waits())
	}
	// One email, the edition itself: nobody has to be told that it waits.
	if got := subjects(mails, &seen); got != "admin@example.test: Cold rooms, December 2026" {
		t.Errorf("the emails are %s", got)
	}
	m.signsInAgain()
	uuid := value[string](t, m.client, `select uuid::text from public.report_editions where prepared_by_schedule`)
	shown := m.send(m.asha, http.MethodGet, m.edition(report, map[string]any{"uuid": uuid}), nil, http.StatusOK)["data"]
	text := asText(t, shown)
	if !strings.Contains(text, "was issued automatically, without review") || strings.Contains(text, "Fit the curtain") || !strings.Contains(text, `"automatic":true`) {
		t.Errorf("the edition is %s", text)
	}
	if origins := value[string](t, m.client, `select string_agg(event || ' ' || (properties->>'origin'), ', ' order by id) from public.activity_log where properties->>'origin' is not null`); origins != "report.edition.prepared schedule, report.edition.issued schedule, report.sent schedule" {
		t.Errorf("the log has %s", origins)
	}
	// A job that runs again sends and tells nothing.
	id := value[int64](t, m.client, `select id from public.report_editions where prepared_by_schedule`)
	if err := (reports.SendItself{Edition: id}).Handle(m.client.Context()); err != nil || subjects(mails, &seen) != "" {
		t.Errorf("a second run: %v", err)
	}
}

func Test_report_automatic_waits_for_a_person(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	m.monthly()
	exec(t, m.client, `update public.report_revisions set origin = 'assistant', created_at = now() + interval '1 hour'`)
	m.tick("2027-01-01 08:00")
	if got := m.waits(); got != "changed_by_ai" {
		t.Errorf("it waits for %q", got)
	}
	if got := subjects(mails, &seen); got != "admin@example.test: Cold rooms: December 2026 is ready to review" {
		t.Fatalf("the emails are %s", got)
	}
	if text := mails.Emails()[0].Text; !strings.Contains(text, "It was not sent by itself") || !strings.Contains(text, "An AI changed the report") {
		t.Errorf("the email says %s", text)
	}
	if m.tick("2027-01-01 08:05"); subjects(mails, &seen) != "" {
		t.Error("its owner was told twice")
	}
	// The open action is there for whoever reviews it.
	if texts := value[string](t, m.client, `select texts::text from public.report_editions where state = 'draft'`); !strings.Contains(texts, "Fit the curtain") {
		t.Errorf("the draft has %s", texts)
	}
}

func Test_report_automatic_waits_when_readings_are_missing(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	m.monthly()
	m.covered = 0.62
	m.tick("2027-01-01 08:00")
	if got := m.waits(); got != "low_coverage" {
		t.Errorf("it waits for %q", got)
	}
	if subjects(mails, &seen); !strings.Contains(mails.Emails()[0].Text, "has readings for 62.0% of") {
		t.Errorf("the email says %s", mails.Emails()[0].Text)
	}
}

func Test_report_automatic_leaves_a_draft_somebody_began(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	report := m.monthly()
	m.prepares(m.asha, report, map[string]any{"starts_on": "2026-12-01", "ends_on": "2026-12-31"})
	m.tick("2027-01-01 08:00")
	if got := m.waits(); got != "draft_existed" {
		t.Errorf("it waits for %q", got)
	}
	if got := subjects(mails, &seen); got != "admin@example.test: Cold rooms: December 2026 is ready to review" {
		t.Errorf("the emails are %s", got)
	}
}

func Test_report_automatic_after_an_interruption_sends_the_latest_only(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	m.monthly()
	if m.tick("2027-03-02 08:00") != 3 {
		t.Error("not every period was prepared")
	}
	if got := m.drafts(); got != "2026-10-01 issued, 2026-12-01 scheduled, 2027-01-01 scheduled, 2027-02-01 issued scheduled" {
		t.Errorf("the editions are %s", got)
	}
	got := subjects(mails, &seen)
	if strings.Count(got, "Cold rooms, February 2027") != 1 || strings.Count(got, "ready to review") != 2 || strings.Count(got, "|") != 2 {
		t.Errorf("the emails are %s", got)
	}
	if got := m.waits(); got != "earlier_period" {
		t.Errorf("the others wait for %q", got)
	}
}

func Test_report_automatic_chosen_later_sends_no_draft_that_was_to_be_reviewed(t *testing.T) {
	m := newMetering(t, nil)
	report, _ := m.inOctober(nil)
	m.scheduled(m.asha, report, onDay("first_working_day", "08:00"))
	m.tick("2027-01-01 08:00")
	exec(t, m.client, `update public.report_editions set told_at = null, texts = '{}' where state = 'draft'`)
	m.signsInAgain()
	m.scheduled(m.asha, report, withoutReview("first_working_day", "08:00"))
	id := value[int64](t, m.client, `select id from public.report_editions where state = 'draft'`)
	if err := (reports.SendItself{Edition: id}).Handle(m.client.Context()); err != nil {
		t.Fatal(err)
	}
	if got := m.drafts(); got != "2026-10-01 issued, 2026-12-01 scheduled" {
		t.Errorf("the editions are %s", got)
	}
}

func Test_report_automatic_waits_when_no_edition_of_a_person_is_left(t *testing.T) {
	m := newMetering(t, nil)
	mailtest.New(m.client)
	m.monthly()
	exec(t, m.client, `update public.report_editions set issued_automatically = true`)
	m.tick("2027-01-01 08:00")
	if got := m.waits(); got != "no_person_issued" {
		t.Errorf("it waits for %q", got)
	}
}

func Test_report_automatic_keeps_the_open_actions_for_the_next_person(t *testing.T) {
	m := newMetering(t, nil)
	mailtest.New(m.client)
	m.monthly()
	m.tick("2027-01-01 08:00")
	m.covered = 0.62
	m.tick("2027-02-01 08:00")
	if got := m.drafts(); got != "2026-10-01 issued, 2026-12-01 issued scheduled, 2027-01-01 scheduled" {
		t.Fatalf("the editions are %s", got)
	}
	// December went out without actions. Those of October are still open.
	if texts := value[string](t, m.client, `select texts::text from public.report_editions where state = 'draft'`); !strings.Contains(texts, "Fit the curtain") {
		t.Errorf("the draft has %s", texts)
	}
}

func Test_report_automatic_schedule_saved_while_a_draft_is_decided(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	report, _ := m.inOctober(nil)
	m.scheduled(m.asha, report, onDay("first_working_day", "08:00"))
	m.tick("2027-01-01 08:00")
	// A draft of a schedule that sends by itself, whose figures are read and that is not decided.
	again := func() reports.SendItself {
		subjects(mails, &seen)
		exec(t, m.client, `update public.report_schedules set automatic = true`)
		exec(t, m.client, `update public.report_editions set held_reason = null, held_message = null, told_at = null, texts = '{}' where state = 'draft'`)

		return reports.SendItself{Edition: value[int64](t, m.client, `select id from public.report_editions where prepared_by_schedule`)}
	}
	m.signsInAgain()
	// Another time of day changes nothing for it.
	job := again()
	m.scheduled(m.asha, report, withoutReview("first_working_day", "09:00"))
	if got := m.waits(); got != "" {
		t.Errorf("it waits for %q", got)
	}
	// Reviewing from now on gives it the open actions, and its owner is told.
	m.scheduled(m.asha, report, onDay("first_working_day", "09:00"))
	if texts := value[string](t, m.client, `select texts::text from public.report_editions where state = 'draft'`); !strings.Contains(texts, "Fit the curtain") {
		t.Errorf("the draft has %s", texts)
	}
	if err := job.Handle(m.client.Context()); err != nil {
		t.Fatal(err)
	}
	if got := subjects(mails, &seen); got != "admin@example.test: Cold rooms: December 2026 is ready to review" {
		t.Errorf("the emails are %s", got)
	}
	// Off and on again leaves it to a person, who is told by the job that finds it so.
	job = again()
	m.scheduled(m.asha, report, onDay("first_working_day", "09:00"))
	m.scheduled(m.asha, report, withoutReview("first_working_day", "09:00"))
	if err := job.Handle(m.client.Context()); err != nil {
		t.Fatal(err)
	}
	if got := subjects(mails, &seen); m.waits() != "draft_existed" || got != "admin@example.test: Cold rooms: December 2026 is ready to review" {
		t.Errorf("it waits for %q, and the emails are %s", m.waits(), got)
	}
}

// Who gets a report, and that it goes out without review, is for a person to choose: no tool of an
// agent or of the assistant has a field for it.
func Test_report_automatic_is_in_no_tool(t *testing.T) {
	tools, err := os.ReadFile("../../domain/agents/go-tools.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"automatic"`, `"recipients"`, `"at_time"`, `"send"`} {
		if strings.Contains(string(tools), field) {
			t.Errorf("a tool has the field %s", field)
		}
	}
}
