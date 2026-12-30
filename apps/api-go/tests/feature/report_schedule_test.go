package feature_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/mailtest"

	"app/domain/reports"
	"app/tests"
)

// A report that is prepared by itself (spec 046 US6): one draft for every period, also after an
// interruption, and an email that asks its owner to review it. Nobody is sent a report. The
// tests' clock begins on Wednesday 23 December 2026.

func (m *metering) scheduled(who *tests.Browser, report map[string]any, when map[string]any) map[string]any {
	m.t.Helper()

	return m.send(who, http.MethodPut, m.at(report)+"/schedule", when, http.StatusOK)["data"].(map[string]any)
}

func onDay(day, at string) map[string]any { return map[string]any{"day": day, "at_time": at} }

// tick runs the minute's task at a moment.
func (m *metering) tick(at string) int {
	m.t.Helper()
	moment, err := time.Parse("2006-01-02 15:04", at)
	if err != nil {
		m.t.Fatal(err)
	}
	m.client.TravelTo(moment)
	prepared, err := reports.PrepareDue(m.client.Context())
	if err != nil {
		m.t.Fatal(err)
	}

	return prepared
}

// signsInAgain is after the clock moved past the sessions.
func (m *metering) signsInAgain() { m.asha = signedInPerson(m.t, m.client, "admin@example.test") }

// drafts are the periods of the report's editions, oldest first, with how each began.
func (m *metering) drafts() string {
	m.t.Helper()
	found, err := db.Select[string](m.client.Context(), `select starts_on::text || case when state = 'draft' then '' else ' ' || state end || case when prepared_by_schedule then ' scheduled' else '' end
		from public.report_editions order by starts_on, version`)
	if err != nil {
		m.t.Fatal(err)
	}

	return strings.Join(found, ", ")
}

// subjects are those of the emails since the last look.
func subjects(mails *mailtest.Fake, seen *int) string {
	all, found := mails.Emails(), []string{}
	for _, one := range all[*seen:] {
		found = append(found, one.To[0].Email+": "+one.Subject)
	}
	*seen = len(all)

	return strings.Join(found, " | ")
}

func Test_v1_reports_a_schedule_is_saved_shown_and_stopped(t *testing.T) {
	m := newMetering(t, nil)
	report, _ := m.made(m.asha, nil)
	at := m.at(report) + "/schedule"
	if data := m.send(m.asha, http.MethodGet, at, nil, http.StatusOK)["data"]; data != nil {
		t.Errorf("a report without a schedule has %v", data)
	}
	meeting := map[string]any{"day": "before_meeting", "at_time": "08:00", "meeting": map[string]any{"week": "second", "weekday": "thursday", "working_days_before": 2}}
	preview := m.send(m.asha, http.MethodPost, at+"/preview", meeting, http.StatusOK)["data"].(map[string]any)
	first := preview["upcoming"].([]any)[0].(map[string]any)
	if len(preview["upcoming"].([]any)) != 3 || first["starts_on"] != "2026-12-01" || first["at"] != "2027-01-12T08:00:00+00:00" || first["early"] != false {
		t.Errorf("the preview is %v", preview)
	}
	if count := value[int64](t, m.client, `select count(*) from public.report_schedules`); count != 0 {
		t.Error("a preview was saved")
	}
	shown := m.scheduled(m.asha, report, meeting)
	if asText(t, shown["upcoming"]) != asText(t, preview["upcoming"]) || shown["paused"] != nil || shown["owner"] == nil || shown["meeting"].(map[string]any)["week"] != "second" {
		t.Errorf("the schedule is %v", shown)
	}
	opened := m.send(m.asha, http.MethodGet, m.at(report), nil, http.StatusOK)["data"].(map[string]any)
	if next, _ := opened["schedule"].(map[string]any); next["at"] != "2027-01-12T08:00:00+00:00" || next["paused"] != false {
		t.Errorf("the report says %v", opened["schedule"])
	}
	listed := m.send(m.asha, http.MethodGet, m.path, nil, http.StatusOK)["data"].([]any)[0].(map[string]any)
	if asText(t, listed["schedule"]) != asText(t, opened["schedule"]) {
		t.Errorf("the list says %v", listed["schedule"])
	}
	for field, wrong := range map[string]map[string]any{
		"day": onDay("every_day", "08:00"), "at_time": onDay("first_day", "24:00"), "meeting": onDay("before_meeting", "08:00"),
		"meeting.working_days_before": {"day": "before_meeting", "at_time": "08:00", "meeting": map[string]any{"week": "second", "weekday": "thursday", "working_days_before": 11}},
	} {
		m.refused(http.MethodPut, at, wrong, field)
	}
	// Somebody it is shared with to edit does not decide when it is prepared, and a manager who may
	// not see devices cannot have it done as them.
	m.vikMay("Report.manage")
	exec(t, m.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view')
		and role_id in (select role_id from public.model_has_roles h join public.users u on u.id = h.model_id where u.email = 'viewer@example.test')`)
	m.send(m.vik, http.MethodPut, at, onDay("first_day", "08:00"), http.StatusForbidden)
	seen := m.send(m.vik, http.MethodGet, m.at(report), nil, http.StatusOK)["data"].(map[string]any)
	if seen["schedule"] != nil || seen["abilities"].(map[string]any)["schedule"] != false {
		t.Errorf("without devices they see %v and may %v", seen["schedule"], seen["abilities"])
	}
	m.send(m.asha, http.MethodDelete, at, nil, http.StatusOK)
	if data := m.send(m.asha, http.MethodGet, at, nil, http.StatusOK)["data"]; data != nil {
		t.Errorf("after it was stopped it is %v", data)
	}
	if m.tick("2027-02-20 09:00") != 0 {
		t.Error("a stopped schedule prepared a draft")
	}
	if actions := m.actions(); actions != "report.created report.schedule.updated report.schedule.updated" {
		t.Errorf("the log has %s", actions)
	}
}

func Test_report_schedule_prepares_a_draft_for_each_period_and_tells_its_owner(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	report, _ := m.inOctober(nil)
	m.scheduled(m.asha, report, onDay("first_working_day", "08:00"))
	if m.tick("2027-01-01 07:59") != 0 {
		t.Error("it was prepared before its time")
	}
	if m.tick("2027-01-01 08:00") != 1 || m.tick("2027-01-01 08:01") != 0 {
		t.Error("the period was not prepared once")
	}
	if got := m.drafts(); got != "2026-10-01 issued, 2026-12-01 scheduled" {
		t.Errorf("the editions are %s", got)
	}
	m.signsInAgain()
	// The figures are there, and the open action came along.
	uuid := value[string](t, m.client, `select uuid::text from public.report_editions where prepared_by_schedule`)
	draft := m.opened(m.asha, report, map[string]any{"uuid": uuid})
	if firstFigure(t, draft, "total")["value"] != 4650.0 || !strings.Contains(asText(t, draft["texts"]), "Fit the curtain") {
		t.Errorf("the draft has %v and %v", firstFigure(t, draft, "total"), draft["texts"])
	}
	if got := subjects(mails, &seen); got != "admin@example.test: Cold rooms: December 2026 is ready to review" {
		t.Errorf("the emails are %s", got)
	}
	text := mails.Emails()[0].Text
	if !strings.Contains(text, "/reports/"+report["uuid"].(string)+"/"+uuid) || strings.Contains(text, "4,650") || strings.Contains(text, "kWh") {
		t.Errorf("the email says %s", text)
	}
	if origin := value[string](t, m.client, `select properties->>'origin' from public.activity_log where event = 'report.edition.prepared'`); origin != "schedule" {
		t.Errorf("the log says it came from %s", origin)
	}
	// It waits for three days: one reminder.
	if m.tick("2027-01-04 07:59"); subjects(mails, &seen) != "" {
		t.Error("it reminded too early")
	}
	m.tick("2027-01-04 08:01")
	m.tick("2027-01-09 08:00")
	if got := subjects(mails, &seen); got != "admin@example.test: Cold rooms: December 2026 still waits for you" {
		t.Errorf("the reminders are %s", got)
	}
}

func Test_report_schedule_catches_up_and_never_prepares_twice(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	report, _ := m.inOctober(nil)
	m.scheduled(m.asha, report, onDay("first_day", "06:00"))
	// Nothing ran for three months.
	if m.tick("2027-03-02 09:00") != 3 || m.tick("2027-03-02 09:01") != 0 {
		t.Error("it did not prepare the three months that went by")
	}
	if got := m.drafts(); got != "2026-10-01 issued, 2026-12-01 scheduled, 2027-01-01 scheduled, 2027-02-01 scheduled" {
		t.Errorf("the editions are %s", got)
	}
	if got := value[string](t, m.client, `select next_starts_on::text || ' ' || (next_run_at at time zone 'UTC')::text from public.report_schedules`); got != "2027-03-01 2027-04-01 06:00:00" {
		t.Errorf("the next is %s", got)
	}
	if count := strings.Count(subjects(mails, &seen), "admin@example.test"); count < 1 || count > 3 {
		t.Errorf("it sent %d emails about three drafts", count)
	}
	if left := value[int64](t, m.client, `select count(*) from public.report_editions where prepared_by_schedule and told_at is null`); left != 0 {
		t.Errorf("%d drafts were never told of", left)
	}
	// A reminder names them together.
	m.tick("2027-03-06 09:00")
	if got := subjects(mails, &seen); got != "admin@example.test: Cold rooms: 3 drafts still wait for you" {
		t.Errorf("the reminder is %s", got)
	}
}

// Two schedulers that begin in the same second, each with connections of its own.
func Test_report_schedule_run_twice_at_once_prepares_once(t *testing.T) {
	runtime := &comparing{t: t}
	m := &metering{runtime: runtime, refuses: map[string]func() (int, any){}}
	runtime.answer = m.answer
	client, _ := tests.NewCommitted(t, runtime.serve(nil))
	client.Command("migrate").AssertSuccessful() // the queue's own tables
	m.reportsTest = newReportsOn(t, client)
	for range 5 {
		report, _ := m.made(m.asha, nil)
		m.scheduled(m.asha, report, onDay("first_day", "06:00"))
	}
	client.TravelTo(time.Date(2027, 2, 2, 9, 0, 0, 0, time.UTC))
	var both sync.WaitGroup
	prepared := make([]int, 2)
	for i := range prepared {
		both.Go(func() {
			var err error
			if prepared[i], err = reports.PrepareDue(client.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	both.Wait()
	// What one held the other left out: the next minute has nothing to add.
	if prepared[0]+prepared[1] != 10 || m.tick("2027-02-02 09:01") != 0 {
		t.Errorf("they prepared %v", prepared)
	}
	if count := value[int64](t, client, `select count(*) from (select report_id, starts_on from public.report_editions where prepared_by_schedule group by 1, 2 having count(*) = 1) once`); count != 10 {
		t.Errorf("%d of 10 periods have one draft", count)
	}
}

// One report that cannot be prepared does not hold up the others, and is tried again.
func Test_report_schedule_goes_on_past_a_failure(t *testing.T) {
	m := newMetering(t, nil)
	mailtest.New(m.client)
	broken, _ := m.made(m.asha, nil)
	good, _ := m.made(m.asha, nil)
	m.scheduled(m.asha, broken, onDay("first_day", "05:00"))
	m.scheduled(m.asha, good, onDay("first_day", "06:00"))
	exec(t, m.client, `update public.reports set definition = jsonb_set(definition, '{title}', '7') where uuid = ?::uuid`, broken["uuid"])
	m.client.TravelTo(time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC))
	if prepared, err := reports.PrepareDue(m.client.Context()); prepared != 1 || err == nil {
		t.Errorf("it prepared %d and said %v", prepared, err)
	}
	exec(t, m.client, `update public.reports set definition = jsonb_set(definition, '{title}', '"Cold rooms"') where uuid = ?::uuid`, broken["uuid"])
	if m.tick("2027-01-01 09:01") != 1 {
		t.Error("it was not tried again")
	}
}

func Test_report_schedule_takes_what_is_there(t *testing.T) {
	m := newMetering(t, nil)
	report, _ := m.inOctober(nil)
	m.scheduled(m.asha, report, onDay("first_day", "06:00"))
	// December was begun by hand while it was under way, with a sentence.
	report, december := m.prepares(m.asha, report, inPeriod("2026-12-01", "2026-12-31"))
	m.saves(m.asha, report, december, func(body map[string]any) {
		body["texts"] = map[string]any{"total": map[string]any{"message": map[string]any{"text": "So far so good"}}}
	})
	m.reads()
	if m.tick("2027-01-01 06:00") != 1 {
		t.Error("the draft was not read again")
	}
	if len(m.reads()) == 0 || m.drafts() != "2026-10-01 issued, 2026-12-01 scheduled" {
		t.Errorf("the editions are %s", m.drafts())
	}
	m.signsInAgain()
	if draft := m.opened(m.asha, report, december); !strings.Contains(asText(t, draft["texts"]), "So far so good") {
		t.Errorf("the draft lost its words: %v", draft["texts"])
	}
	// An issued period is left alone.
	m.client.TravelTo(time.Date(2027, 2, 1, 5, 0, 0, 0, time.UTC))
	m.signsInAgain()
	report, january := m.prepares(m.asha, report, inPeriod("2027-01-01", "2027-01-31"))
	m.issue(m.asha, report, january, looked(m.opened(m.asha, report, january), "empty_page"), http.StatusOK)
	if m.tick("2027-02-01 06:00") != 0 || m.drafts() != "2026-10-01 issued, 2026-12-01 scheduled, 2027-01-01 issued" {
		t.Errorf("the editions are %s", m.drafts())
	}
	if got := value[string](t, m.client, `select next_starts_on::text from public.report_schedules`); got != "2027-02-01" {
		t.Errorf("the next is %s", got)
	}
}

func Test_report_schedule_stops_when_drafts_pile_up(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	daily := november(m.definition(func(definition map[string]any) {
		definition["period"] = map[string]any{"unit": "day"}
		definition["pages"] = definition["pages"].([]any)[:1]
	}))
	daily["starts_on"], daily["ends_on"] = "2026-12-22", "2026-12-22"
	report := m.send(m.asha, http.MethodPost, m.path, daily, http.StatusCreated)["data"].(map[string]any)["report"].(map[string]any)
	m.scheduled(m.asha, report, onDay("every_day", "06:00"))
	m.tick("2027-01-20 09:00")
	if count := value[int64](t, m.client, `select count(*) from public.report_editions where state = 'draft'`); count != 12 {
		t.Errorf("there are %d drafts", count)
	}
	if got := subjects(mails, &seen); !strings.HasSuffix(got, "admin@example.test: Cold rooms is no longer prepared: 12 drafts wait") {
		t.Errorf("the emails are %s", got)
	}
	m.signsInAgain()
	shown := m.send(m.asha, http.MethodGet, m.at(report)+"/schedule", nil, http.StatusOK)["data"].(map[string]any)
	if shown["paused"].(map[string]any)["code"] != "drafts" || len(shown["upcoming"].([]any)) != 0 {
		t.Errorf("the schedule is %v", shown)
	}
	// Paused, it neither prepares nor reminds, until somebody starts it again: from now on.
	m.tick("2027-01-28 09:00")
	if got := subjects(mails, &seen); got != "" {
		t.Errorf("a paused schedule sent %s", got)
	}
	exec(t, m.client, `delete from public.report_editions where state = 'draft'`)
	m.signsInAgain()
	again := m.scheduled(m.asha, report, onDay("every_day", "06:00"))
	if again["paused"] != nil || again["upcoming"].([]any)[0].(map[string]any)["starts_on"] != "2027-01-28" {
		t.Errorf("started again it is %v", again)
	}
}

// Two years of days: each run and each look reads the report with all of them.
func Test_report_schedule_of_a_report_with_800_editions(t *testing.T) {
	m := newMetering(t, nil)
	mailtest.New(m.client)
	daily := november(m.definition(func(definition map[string]any) {
		definition["period"] = map[string]any{"unit": "day"}
		definition["pages"] = definition["pages"].([]any)[:1]
	}))
	daily["starts_on"], daily["ends_on"] = "2026-12-22", "2026-12-22"
	report := m.send(m.asha, http.MethodPost, m.path, daily, http.StatusCreated)["data"].(map[string]any)["report"].(map[string]any)
	exec(t, m.client, `insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, state, content, pdf_path, issued_at, created_at, updated_at)
		select gen_random_uuid(), r.id, r.organization_id, day, day, 'UTC', 'issued', '{}', 'reports/none.pdf', now(), now(), now()
		  from public.reports r, generate_series(date '2024-10-10', date '2026-12-18', interval '1 day') day`)
	m.scheduled(m.asha, report, onDay("every_day", "06:00"))
	began := time.Now()
	// The day that was begun by hand, and the one after it.
	if m.tick("2026-12-24 06:00") != 2 {
		t.Error("the days were not prepared")
	}
	took := time.Since(began)
	m.signsInAgain()
	began = time.Now()
	opened := m.send(m.asha, http.MethodGet, m.at(report), nil, http.StatusOK)["data"].(map[string]any)
	took += time.Since(began)
	if count := len(opened["editions"].([]any)); count != 802 || took > 3*time.Second {
		t.Errorf("%d editions took %s", count, took)
	}
}

func Test_report_schedule_is_not_run_as_somebody_who_left(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	m.vikMay("Report.create", "Device.view", "Telemetry.view")
	report, _ := m.made(m.vik, nil)
	m.scheduled(m.vik, report, onDay("first_day", "06:00"))
	exec(t, m.client, `delete from public.organization_user where user_id = (select id from public.users where email = 'viewer@example.test')`)
	if m.tick("2027-01-01 06:00") != 0 || m.drafts() != "2026-11-01" {
		t.Errorf("it was prepared as somebody who left: %s", m.drafts())
	}
	if got := subjects(mails, &seen); got != "admin@example.test: Cold rooms is no longer prepared" {
		t.Errorf("the emails are %s", got)
	}
	if m.tick("2027-01-02 06:00"); subjects(mails, &seen) != "" {
		t.Error("it said so twice")
	}
	// Whoever starts it again has it prepared as them.
	m.signsInAgain()
	shown := m.send(m.asha, http.MethodGet, m.at(report)+"/schedule", nil, http.StatusOK)["data"].(map[string]any)
	if shown["paused"].(map[string]any)["code"] != "owner" {
		t.Errorf("the schedule is %v", shown)
	}
	m.scheduled(m.asha, report, onDay("first_day", "06:00"))
	if m.tick("2027-02-01 06:00") != 1 {
		t.Error("it was not prepared for its new owner")
	}
	if got := subjects(mails, &seen); got != "admin@example.test: Cold rooms: January 2027 is ready to review" {
		t.Errorf("the emails are %s", got)
	}
}

func Test_report_schedule_follows_the_report(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	m.scheduled(m.asha, report, map[string]any{"day": "before_meeting", "at_time": "08:00", "meeting": map[string]any{"week": "second", "weekday": "thursday", "working_days_before": 2}})
	next := func() string {
		return value[string](t, m.client, `select day || ' ' || next_starts_on || ' to ' || next_ends_on || ' at ' || (next_run_at at time zone 'UTC')::text from public.report_schedules`)
	}
	report, draft = m.saves(m.asha, report, draft, func(body map[string]any) {
		body["definition"].(map[string]any)["title"] = "Cold rooms at a glance"
	})
	if got := next(); got != "before_meeting 2026-12-01 to 2026-12-31 at 2027-01-12 08:00:00" {
		t.Errorf("after another title the next is %s", got)
	}
	m.saves(m.asha, report, draft, func(body map[string]any) {
		body["definition"].(map[string]any)["period"] = map[string]any{"unit": "week"}
		body["starts_on"], body["ends_on"] = "2026-12-14", "2026-12-20"
	})
	if got := next(); got != "first_day 2026-12-21 to 2026-12-27 at 2026-12-28 08:00:00" {
		t.Errorf("as a weekly report the next is %s", got)
	}
}

func Test_report_schedule_emails_can_be_switched_off(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	report, _ := m.made(m.asha, nil)
	m.scheduled(m.asha, report, onDay("first_day", "06:00"))
	exec(t, m.client, `insert into public.notification_preferences (user_id, email_enabled, grid, report_email, created_at, updated_at) select id, true, '{}', false, now(), now() from public.users where email = 'admin@example.test'
		on conflict (user_id) do update set report_email = false`)
	if m.tick("2027-01-01 06:00") != 1 {
		t.Error("without emails nothing is prepared")
	}
	if got := subjects(mails, &seen); got != "" {
		t.Errorf("it sent %s", got)
	}
}
