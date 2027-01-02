package feature_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/mailtest"

	"app/domain/reports"
	"app/tests"
)

// Sending an issued edition (spec 046 US6, FR-041): once for each person and version, a link for
// members, and the PDF for people without an account where the organization allows that.

func (m *metering) recipients(report map[string]any, want int, who ...map[string]any) map[string]any {
	m.t.Helper()
	if who == nil {
		who = []map[string]any{}
	}

	return m.send(m.asha, http.MethodPut, m.at(report)+"/recipients", map[string]any{"recipients": who}, want)
}

// vikReads lets the viewer open reports and have emails.
func (m *metering) vikReads() {
	m.t.Helper()
	m.vikMay("Report.view")
	exec(m.t, m.client, `update public.users set email_verified_at = now() where email = 'viewer@example.test'`)
}

func (m *metering) userID(email string) int64 {
	m.t.Helper()

	return value[int64](m.t, m.client, `select id from public.users where email = '`+email+`'`)
}

// sendsTo sends an edition and says what became of every email, people by their name.
func (m *metering) sendsTo(report, edition map[string]any) string {
	m.t.Helper()
	m.send(m.asha, http.MethodPost, m.edition(report, edition)+"/deliveries", nil, http.StatusAccepted)

	return m.deliveries()
}

func (m *metering) deliveries() string {
	m.t.Helper()
	found, err := db.Select[string](m.client.Context(), `select coalesce(u.email, d.email) || ' ' || d.status || coalesce(' ' || d.error, '') from public.report_deliveries d left join public.users u on u.id = d.user_id order by d.edition_id, d.id`)
	if err != nil {
		m.t.Fatal(err)
	}

	return strings.Join(found, ", ")
}

func (m *metering) allowOutside(allowed bool) {
	m.t.Helper()
	m.send(m.asha, http.MethodPut, strings.TrimSuffix(m.path, "/reports")+"/settings/report-email", map[string]any{"outside": allowed}, http.StatusOK)
}

func Test_v1_report_sending_reaches_each_person_once(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	report, edition := m.issued(nil, "empty_page")
	if answer := m.send(m.asha, http.MethodPost, m.edition(report, edition)+"/deliveries", nil, http.StatusConflict); !strings.Contains(asText(t, answer), "Nobody gets this report") {
		t.Errorf("without people it says %v", answer)
	}
	m.vikReads()
	m.shares(m.asha, report, "organization", http.StatusOK)
	asha, vik := m.userID("admin@example.test"), m.userID("viewer@example.test")
	shown := m.recipients(report, http.StatusOK, map[string]any{"user_id": asha}, map[string]any{"user_id": vik}, map[string]any{"user_id": vik})["data"].(map[string]any)
	if list := shown["recipients"].([]any); len(list) != 2 || shown["outside"] != false || list[1].(map[string]any)["reached"] != true {
		t.Errorf("the list is %v", shown)
	}
	if got := m.sendsTo(report, edition); got != "admin@example.test sent, viewer@example.test sent" {
		t.Errorf("sent: %s", got)
	}
	if got := subjects(mails, &seen); got != "admin@example.test: Cold rooms, November 2026 | viewer@example.test: Cold rooms, November 2026" {
		t.Errorf("the emails are %s", got)
	}
	one := mails.Emails()[1]
	if !strings.Contains(one.Text, "/reports/"+report["uuid"].(string)+"/"+edition["uuid"].(string)) || len(one.Attachments) != 0 || strings.Contains(one.Text, "kWh") {
		t.Errorf("a member's email says %s with %d files", one.Text, len(one.Attachments))
	}
	// Again: nobody has a second one, and only somebody new gets it.
	if m.sendsTo(report, edition); subjects(mails, &seen) != "" {
		t.Error("somebody was sent it twice")
	}
	data := m.send(m.asha, http.MethodGet, m.edition(report, edition)+"/deliveries", nil, http.StatusOK)["data"].(map[string]any)
	if len(data["deliveries"].([]any)) != 2 || data["unsent"] != 0.0 {
		t.Errorf("the results are %v", data)
	}
	// A reader neither sees to whom it went nor decides it.
	m.send(m.vik, http.MethodGet, m.edition(report, edition)+"/deliveries", nil, http.StatusForbidden)
	m.send(m.vik, http.MethodGet, m.at(report)+"/recipients", nil, http.StatusForbidden)
	if actions := m.actions(); actions != "report.created report.edition.issued report.shared report.recipients.updated report.sent" {
		t.Errorf("the log has %s", actions)
	}
	if text := value[string](t, m.client, `select string_agg(properties::text, ' ') from public.activity_log where event in ('report.sent', 'report.recipients.updated')`); strings.Contains(text, "@") {
		t.Errorf("the log has an address: %s", text)
	}
}

func Test_v1_report_sending_leaves_out_who_may_not_or_will_not_get_it(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	report, edition := m.issued(nil, "empty_page")
	vik := map[string]any{"user_id": m.userID("viewer@example.test")}
	m.vikReads()
	m.recipients(report, http.StatusOK, vik)
	// It is not shared with them: a link would lead nowhere.
	if got := m.sendsTo(report, edition); got != "viewer@example.test failed cannot_open" {
		t.Errorf("unshared: %s", got)
	}
	// Shared since, the same button sends it.
	m.shares(m.asha, report, "organization", http.StatusOK)
	exec(t, m.client, `insert into public.notification_preferences (user_id, grid, report_email, created_at, updated_at) values ((select id from public.users where email = 'viewer@example.test'), '{}', false, now(), now())
		on conflict (user_id) do update set report_email = false`)
	if got := m.sendsTo(report, edition); got != "viewer@example.test failed emails_off" {
		t.Errorf("switched off: %s", got)
	}
	exec(t, m.client, `update public.notification_preferences set report_email = true`)
	// They stop this report only, and naming them again does not undo it.
	m.send(m.vik, http.MethodPost, m.at(report)+"/unsubscribe", nil, http.StatusOK)
	if own := m.send(m.vik, http.MethodGet, m.at(report)+"/unsubscribe", nil, http.StatusOK)["data"].(map[string]any); own["listed"] != true || own["stopped"] != true {
		t.Errorf("they are told %v", own)
	}
	m.recipients(report, http.StatusOK)
	shown := m.recipients(report, http.StatusOK, vik)["data"].(map[string]any)["recipients"].([]any)
	if len(shown) != 1 || shown[0].(map[string]any)["stopped"] != true {
		t.Errorf("after they stopped it the list is %v", shown)
	}
	if m.sendsTo(report, edition); subjects(mails, &seen) != "" {
		t.Error("somebody who stopped it was sent it")
	}
	m.send(m.vik, http.MethodDelete, m.at(report)+"/unsubscribe", nil, http.StatusOK)
	if m.sendsTo(report, edition); subjects(mails, &seen) != "viewer@example.test: Cold rooms, November 2026" {
		t.Error("they get it again and were not sent it")
	}
	for _, wrong := range []map[string]any{{"user_id": 999999}, {"email": "no address"}, {"email": "viewer@example.test"}, {}, {"user_id": vik["user_id"], "email": "a@example.com"}} {
		m.recipients(report, http.StatusUnprocessableEntity, wrong)
	}
}

func Test_v1_report_sending_to_people_without_an_account(t *testing.T) {
	m := newMetering(t, nil)
	mails, seen := mailtest.New(m.client), 0
	report, edition := m.issued(nil, "empty_page")
	plant := map[string]any{"email": " Plant@Example.com "}
	if answer := m.recipients(report, http.StatusUnprocessableEntity, plant); !strings.Contains(asText(t, answer), "sent to members only") {
		t.Errorf("without the setting it says %v", answer)
	}
	m.vikMay("Report.manage")
	m.send(m.vik, http.MethodPut, strings.TrimSuffix(m.path, "/reports")+"/settings/report-email", map[string]any{"outside": true}, http.StatusForbidden)
	m.allowOutside(true)
	m.recipients(report, http.StatusOK, plant)
	if got := m.sendsTo(report, edition); got != "plant@example.com sent" {
		t.Errorf("sent: %s", got)
	}
	one := mails.Emails()[0]
	if subjects(mails, &seen) != "plant@example.com: Cold rooms, November 2026" || len(one.Attachments) != 1 || strings.Contains(one.Text, "/organizations/") {
		t.Errorf("the email has %d files and says %s", len(one.Attachments), one.Text)
	}
	// The link shows what it stops, and stops it when the person says so.
	_, token, _ := strings.Cut(strings.TrimSpace(one.Text), "/report-emails/")
	guest := tests.NewBrowser(t, m.client.Client)
	at := "/api/v1/report-emails/" + token
	shown := m.send(guest, http.MethodGet, at, nil, http.StatusOK)["data"].(map[string]any)
	if shown["title"] != "Cold rooms" || shown["stopped"] != false || len(shown) != 3 {
		t.Errorf("the link shows %v", shown)
	}
	m.send(guest, http.MethodPost, at, nil, http.StatusOK)
	if shown := m.send(guest, http.MethodGet, at, nil, http.StatusOK)["data"].(map[string]any); shown["stopped"] != true {
		t.Errorf("after it was stopped it shows %v", shown)
	}
	m.send(guest, http.MethodGet, "/api/v1/report-emails/"+strings.Repeat("0", 36), nil, http.StatusNotFound)
	// Switched off, an address stays on the list and is not sent anything.
	m.recipients(report, http.StatusOK, plant, map[string]any{"email": "owner@example.com"})
	m.allowOutside(false)
	if m.sendsTo(report, edition); subjects(mails, &seen) != "" {
		t.Error("an address was sent a report that members only get")
	}
}

func Test_report_sending_after_a_failure(t *testing.T) {
	m := newMetering(t, nil)
	mails := mailtest.New(m.client)
	report, edition := m.issued(nil, "empty_page")
	m.recipients(report, http.StatusOK, map[string]any{"user_id": m.userID("admin@example.test")})
	delivery := func(set string) int64 {
		exec(t, m.client, `delete from public.report_deliveries`)

		return value[int64](t, m.client, `insert into public.report_deliveries (edition_id, user_id, created_at, `+set+`) `+
			`select e.id, u.id, now(), `+map[bool]string{true: "now()", false: "2"}[set == "started_at"]+` from public.report_editions e, public.users u where e.uuid = '`+edition["uuid"].(string)+`' and u.email = 'admin@example.test' returning id`)
	}
	// The worker stopped while it was sending: the email may have gone out, so it is not repeated.
	ctx := m.client.Context()
	if err := (reports.Deliver{Delivery: delivery("started_at")}).Handle(ctx); err != nil {
		t.Fatal(err)
	}
	if got := m.deliveries(); got != "admin@example.test uncertain" || len(mails.Emails()) != 0 {
		t.Errorf("after an interruption: %s, %d emails", got, len(mails.Emails()))
	}
	// Uncertain ones are not sent again by the button either.
	if got := m.sendsTo(report, edition); got != "admin@example.test uncertain" {
		t.Errorf("sent again: %s", got)
	}
	// A job that gave up says so, and the button tries again.
	id := delivery("attempts")
	if err := (reports.Deliver{Delivery: id}).Failed(ctx, errors.New("no answer")); err != nil {
		t.Fatal(err)
	}
	if got := m.deliveries(); got != "admin@example.test failed refused" {
		t.Errorf("after it gave up: %s", got)
	}
	if got := m.sendsTo(report, edition); got != "admin@example.test sent" {
		t.Errorf("tried again: %s", got)
	}
	// A job that runs twice sends once.
	if err := (reports.Deliver{Delivery: id}).Handle(context.WithoutCancel(ctx)); err != nil || len(mails.Emails()) != 1 {
		t.Errorf("a second run: %v, %d emails", err, len(mails.Emails()))
	}
}

func Test_report_sending_does_not_send_what_was_overtaken(t *testing.T) {
	m := newMetering(t, nil)
	mails := mailtest.New(m.client)
	report, edition := m.issued(nil, "empty_page")
	m.recipients(report, http.StatusOK, map[string]any{"user_id": m.userID("admin@example.test")})
	waits := func() int64 {
		exec(t, m.client, `delete from public.report_deliveries`)

		return value[int64](t, m.client, `insert into public.report_deliveries (edition_id, user_id, created_at) select e.id, u.id, now() from public.report_editions e, public.users u where e.uuid = '`+edition["uuid"].(string)+`' and u.email = 'admin@example.test' returning id`)
	}
	// A correction was issued while the email waited for another try.
	id := waits()
	exec(t, m.client, `insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, version, state, texts, content, pdf_path, pdf_sha256, pdf_bytes, answers, issued_by, issued_at, created_at, updated_at)
		select gen_random_uuid(), report_id, organization_id, starts_on, ends_on, timezone, 2, 'issued', texts, content, pdf_path, pdf_sha256, pdf_bytes, answers, issued_by, now(), now(), now() from public.report_editions`)
	if err := (reports.Deliver{Delivery: id}).Handle(m.client.Context()); err != nil || m.deliveries() != "admin@example.test failed replaced" {
		t.Errorf("after a correction: %v, %s", err, m.deliveries())
	}
	exec(t, m.client, `delete from public.report_editions where version = 2`)
	// Its reader was taken off the list meanwhile.
	id = waits()
	m.recipients(report, http.StatusOK)
	if err := (reports.Deliver{Delivery: id}).Handle(m.client.Context()); err != nil || m.deliveries() != "admin@example.test failed removed" {
		t.Errorf("after they were taken off: %v, %s", err, m.deliveries())
	}
	if len(mails.Emails()) != 0 {
		t.Errorf("%d emails went out", len(mails.Emails()))
	}
}

func Test_v1_report_sending_takes_somebody_who_stopped_off_the_list(t *testing.T) {
	m := newMetering(t, nil)
	report, _ := m.issued(nil, "empty_page")
	asha := map[string]any{"user_id": m.userID("admin@example.test")}
	m.recipients(report, http.StatusOK, asha)
	m.send(m.asha, http.MethodPost, m.at(report)+"/unsubscribe", nil, http.StatusOK)
	if shown := asText(t, m.recipients(report, http.StatusOK)); !strings.Contains(shown, `"recipients":[]`) {
		t.Errorf("after they were taken off it lists %s", shown)
	}
	// They are off the list, so there is nothing they can start again.
	if own := asText(t, m.send(m.asha, http.MethodDelete, m.at(report)+"/unsubscribe", nil, http.StatusOK)); !strings.Contains(own, `"listed":false`) {
		t.Errorf("their own answer is %s", own)
	}
	// Named again, they are still stopped, until they start it themselves.
	if shown := asText(t, m.recipients(report, http.StatusOK, asha)); !strings.Contains(shown, `"stopped":true`) {
		t.Errorf("named again it lists %s", shown)
	}
	if own := asText(t, m.send(m.asha, http.MethodDelete, m.at(report)+"/unsubscribe", nil, http.StatusOK)); !strings.Contains(own, `"stopped":false`) {
		t.Errorf("started again it is %s", own)
	}
}
