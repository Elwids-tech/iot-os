package feature_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/storage"

	"app/tests"
)

// Issuing an edition (spec 046, research R3 and R4): what was looked at is fixed, and nothing
// that happens afterwards changes it.

// looked is an issue request for the draft as it was opened.
func looked(opened map[string]any, accept ...string) map[string]any {
	body := map[string]any{"revision": opened["revision"], "calculation_uuid": "00000000-0000-4000-8000-000000000001"}
	if calculation, has := opened["calculation"].(map[string]any); has {
		body["calculation_uuid"] = calculation["uuid"]
	}
	if len(accept) > 0 {
		body["accept"] = accept
	}

	return body
}

func (m *metering) issue(who *tests.Browser, report, draft map[string]any, body any, want int) map[string]any {
	m.t.Helper()

	return m.send(who, http.MethodPost, m.edition(report, draft)+"/issue", body, want)
}

// issued is a new report whose only edition is issued.
func (m *metering) issued(edit func(map[string]any), accept ...string) (report, edition map[string]any) {
	m.t.Helper()
	report, draft := m.made(m.asha, edit)
	answer := m.issue(m.asha, report, draft, looked(m.opened(m.asha, report, draft), accept...), http.StatusOK)["data"].(map[string]any)

	return answer["report"].(map[string]any), answer["draft"].(map[string]any)
}

func (m *metering) hasFile(path string) bool {
	m.t.Helper()
	has, err := storage.Use("local").Exists(m.client.Context(), path)
	if err != nil {
		m.t.Fatal(err)
	}

	return has
}

func asText(t *testing.T, value any) string {
	t.Helper()
	written, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	return string(written)
}

func Test_v1_reports_an_edition_is_issued(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	opened := m.opened(m.asha, report, draft)
	m.reads()
	answer := m.issue(m.asha, report, draft, looked(opened, "empty_page"), http.StatusOK)["data"].(map[string]any)
	// Nothing is calculated.
	m.reading()
	edition := answer["draft"].(map[string]any)
	if edition["state"] != "issued" || edition["version"] != 1.0 || edition["calculation"] != nil || edition["issued_at"] == nil ||
		edition["issued_by"].(map[string]any)["name"] != "Asha Admin" && edition["issued_by"].(map[string]any)["name"] == "" {
		t.Errorf("the edition is %v", edition)
	}
	if listed := answer["report"].(map[string]any)["editions"].([]any); len(listed) != 1 || listed[0].(map[string]any)["state"] != "issued" {
		t.Errorf("the editions are %v", listed)
	}
	content := edition["content"].(map[string]any)
	tests.AssertConforms(t, tests.SharedSchema(t, "reports/v1/report-content.schema.json"), asText(t, content))
	ids := []string{}
	for _, page := range content["pages"].([]any) {
		ids = append(ids, page.(map[string]any)["id"].(string))
	}
	// The page without an action has nothing on it.
	if slices.Contains(ids, "next") || !slices.Contains(ids, "total") || !slices.Contains(ids, "about") {
		t.Errorf("the pages are %v", ids)
	}
	if got, looked := asText(t, contentPage(t, edition, "total")), asText(t, contentPage(t, opened, "total")); got != looked {
		t.Errorf("issued %s, looked at %s", got, looked)
	}
	path := "reports/" + edition["uuid"].(string)
	if !m.hasFile(path+"/report.pdf") || m.hasFile(path+"/logo.png") {
		t.Error("the files are not the PDF alone")
	}
	row := value[string](t, m.client, `select concat_ws(' ', pdf_path, length(pdf_sha256), pdf_bytes > 5000, calculation_id is null) from public.report_editions`)
	if row != path+"/report.pdf 64 t t" {
		t.Errorf("the row has %s", row)
	}
	if got := m.actions(); got != "report.created report.edition.issued" {
		t.Errorf("recorded: %s", got)
	}
	// A period and a version, and no figure.
	if details := value[string](t, m.client, `select properties::text from public.activity_log where event = 'report.edition.issued' or description = 'report.edition.issued' limit 1`); details != `{"ends_on": "2026-11-30", "version": 1, "starts_on": "2026-11-01"}` {
		t.Errorf("recorded with %s", details)
	}
	// It stays as it is.
	if answer := m.issue(m.asha, report, draft, looked(opened, "empty_page"), http.StatusConflict); !strings.Contains(answer["message"].(string), "issued") {
		t.Error(answer)
	}
	m.send(m.asha, http.MethodPost, m.edition(report, draft)+"/calculation", nil, http.StatusConflict)
}

func Test_v1_reports_issue_only_what_was_looked_at(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	before := m.opened(m.asha, report, draft)
	m.issue(m.asha, report, draft, map[string]any{}, http.StatusUnprocessableEntity)
	// Somebody saved.
	report, draft = m.saves(m.asha, report, draft, func(body map[string]any) { body["definition"].(map[string]any)["title"] = "Two rooms" })
	if answer := m.issue(m.asha, report, draft, looked(before, "empty_page"), http.StatusConflict); !strings.Contains(answer["message"].(string), "changed by someone else") {
		t.Error(answer)
	}
	// Somebody read the figures again.
	opened := m.opened(m.asha, report, draft)
	m.send(m.asha, http.MethodPost, m.edition(report, draft)+"/calculation", nil, http.StatusAccepted)
	if answer := m.issue(m.asha, report, draft, looked(opened, "empty_page"), http.StatusConflict); !strings.Contains(answer["message"].(string), "figures have changed") {
		t.Error(answer)
	}
	if state := value[string](t, m.client, `select state from public.report_editions`); state != "draft" {
		t.Errorf("the edition is %s", state)
	}
	opened = m.opened(m.asha, report, draft)
	// The warning was not shown to the person.
	answer := m.issue(m.asha, report, draft, looked(opened), http.StatusUnprocessableEntity)
	if remarked(answer, "warnings") != "empty_page" || answer["blocks"] != nil {
		t.Errorf("the warnings are %v", answer)
	}
	m.issue(m.asha, report, draft, looked(opened, "empty_page"), http.StatusOK)
}

func Test_v1_reports_what_keeps_an_edition_from_being_issued(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	blocked := func(want string) {
		t.Helper()
		opened := m.opened(m.asha, report, draft)
		if got := remarked(opened, "blocks"); got != want && want != "too_many_editions" {
			t.Errorf("the draft says %q, want %q", got, want)
		}
		if got := remarked(m.issue(m.asha, report, draft, looked(opened, "empty_page"), http.StatusUnprocessableEntity), "blocks"); got != want {
			t.Errorf("blocked by %q, want %q", got, want)
		}
	}
	say := func(message string) {
		t.Helper()
		report, draft = m.saves(m.asha, report, draft, func(body map[string]any) {
			body["texts"] = map[string]any{"total": map[string]any{"message": map[string]any{"text": message}}}
		})
	}
	say("Why? [[Ask the night shift]]")
	blocked("open_question")
	say("මෙය කියවන්න")
	blocked("not_printable")
	if answer := m.opened(m.asha, report, draft)["blocks"].([]any)[0].(map[string]any); answer["page_id"] != "total" || !strings.Contains(answer["message"].(string), "“කියවන්න”") {
		t.Errorf("it says %v", answer)
	}
	say("Less than October")

	exec(t, m.client, `update public.report_calculations set status = 'running', finished_at = null`)
	blocked("calculating")
	exec(t, m.client, `update public.report_calculations set status = 'failed', error = 'The readings could not be read.', finished_at = now()`)
	blocked("figure_problem")
	exec(t, m.client, `update public.report_calculations set status = 'ready', error = null, blocks = '{}'`)
	blocked("figures_changed")
	m.send(m.asha, http.MethodPost, m.edition(report, draft)+"/calculation", nil, http.StatusAccepted)

	exec(t, m.client, `insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, state, version, content, pdf_path, issued_at, created_at, updated_at)
		select gen_random_uuid(), id, organization_id, '2026-10-01', '2026-10-31', 'UTC', 'issued', v, '{}', 'x', now(), now(), now() from public.reports, generate_series(1, 260) v`)
	blocked("too_many_editions")
	exec(t, m.client, `delete from public.report_editions where state = 'issued' and version = 1`)
	m.issue(m.asha, report, draft, looked(m.opened(m.asha, report, draft), "empty_page"), http.StatusOK)
}

func Test_v1_reports_warn_before_an_edition_is_issued(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	exec(t, m.client, `update public.report_calculations set finished_at = now() - interval '25 hours'`)
	opened := m.opened(m.asha, report, draft)
	if got := remarked(opened, "warnings"); got != "empty_page old_figures" {
		t.Errorf("the warnings are %q", got)
	}
	if got := remarked(m.issue(m.asha, report, draft, looked(opened, "empty_page"), http.StatusUnprocessableEntity), "warnings"); got != "old_figures" {
		t.Errorf("not accepted: %q", got)
	}
	m.issue(m.asha, report, draft, looked(opened, "empty_page", "old_figures"), http.StatusOK)
}

// newCommittedMetering is newMetering on a database of its own, where requests sent at the same
// moment have connections of their own. It also returns the owner's connection.
func newCommittedMetering(t *testing.T) (*metering, *pgx.Conn) {
	t.Helper()
	runtime := &comparing{t: t}
	m := &metering{runtime: runtime, refuses: map[string]func() (int, any){}}
	runtime.answer = m.answer
	client, url := tests.NewCommitted(t, runtime.serve(nil))
	m.reportsTest = newReportsOn(t, client)
	owner, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Close(context.Background()) })

	return m, owner
}

// Two people issue the same draft in one moment: one of them does. Then an issue that fails at
// its last step leaves no file.
func Test_v1_reports_two_people_issue_at_once(t *testing.T) {
	m, owner := newCommittedMetering(t)
	report, draft := m.made(m.asha, nil)
	body := looked(m.opened(m.asha, report, draft), "empty_page")
	m.vikMay("Report.view", "Report.manage", "Device.view")
	// Both wait for the report, so both have seen a draft.
	holding, err := owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holding.Exec(t.Context(), `select id from public.reports for update`); err != nil {
		t.Fatal(err)
	}
	var both sync.WaitGroup
	statuses := make([]int, 2)
	for i, who := range []*tests.Browser{m.asha, m.vik} {
		both.Go(func() { statuses[i] = who.Send(http.MethodPost, m.edition(report, draft)+"/issue", body, nil).Status })
	}
	for tries, waiting := 0, 0; waiting < 2; tries++ {
		if err := holding.QueryRow(t.Context(), `select count(*) from pg_stat_activity where datname = current_database() and wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if tries == 500 {
			t.Fatal("they never waited for the report")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := holding.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	both.Wait()
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{http.StatusOK, http.StatusConflict}) {
		t.Errorf("answered %v", statuses)
	}
	if !m.hasFile("reports/" + draft["uuid"].(string) + "/report.pdf") {
		t.Error("the one who came second removed the files")
	}

	report, draft = m.made(m.asha, nil)
	body = looked(m.opened(m.asha, report, draft), "empty_page")
	if _, err := owner.Exec(t.Context(), `create function public.refuse_issue() returns trigger language plpgsql as $$ begin raise exception 'no'; end $$;
		create trigger refuse_issue before update on public.report_editions for each row when (new.state = 'issued') execute function public.refuse_issue()`); err != nil {
		t.Fatal(err)
	}
	tests.ExpectServerError(t)
	if res := m.asha.Send(http.MethodPost, m.edition(report, draft)+"/issue", body, nil); res.Status != http.StatusInternalServerError {
		t.Errorf("answered %d", res.Status)
	}
	if m.hasFile("reports/" + draft["uuid"].(string) + "/report.pdf") {
		t.Error("the PDF of a failed issue is left behind")
	}
	if got := m.actions(); got != "report.created report.edition.issued report.created" {
		t.Errorf("recorded: %s", got)
	}
}

func Test_v1_reports_who_may_issue(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	body := looked(m.opened(m.asha, report, draft), "empty_page")
	// The report is not Vik's.
	m.issue(m.vik, report, draft, body, http.StatusNotFound)
	other, _ := m.made(m.asha, nil)
	m.send(m.asha, http.MethodPost, m.at(other)+"/editions/"+draft["uuid"].(string)+"/issue", body, http.StatusNotFound)
	m.send(m.asha, http.MethodPost, strings.Replace(m.edition(report, draft), m.path, m.harbourPath, 1)+"/issue", body, http.StatusNotFound)
	if left := value[int](t, m.client, `select count(*) from public.report_editions where state = 'issued'`); left != 0 {
		t.Errorf("%d are issued", left)
	}
}

// SC-006: a rename, a late reading, deleted readings, a deleted device and a changed report
// change nothing in an issued edition.
func Test_v1_reports_an_issued_edition_does_not_change(t *testing.T) {
	m := newMetering(t, nil)
	report, edition := m.issued(nil, "empty_page")
	pdf := m.edition(report, edition) + "/pdf"
	content, file := asText(t, edition["content"]), m.asha.Send(http.MethodGet, pdf, nil, nil).Body
	refuse := func() (int, any) { return http.StatusInternalServerError, map[string]any{} }
	m.refuses[coldRoomOne], m.refuses[coldRoomTwo] = refuse, refuse
	exec(t, m.client, `update public.devices set name = 'Renamed' where uuid = '`+coldRoomOne+`'`)
	exec(t, m.client, `update public.organizations set name = 'Renamed' where slug = 'acme-manufacturing'`)
	report = m.send(m.asha, http.MethodPut, m.at(report), map[string]any{"revision": report["revision"], "definition": m.definition(func(d map[string]any) { d["title"] = "Another" })}, http.StatusOK)["data"].(map[string]any)["report"].(map[string]any)
	m.reads()
	after := m.opened(m.asha, report, edition)
	if asText(t, after["content"]) != content {
		t.Error("the document changed")
	}
	if m.asha.Send(http.MethodGet, pdf, nil, nil).Body != file {
		t.Error("the PDF changed")
	}
	m.reading()
	for _, statement := range []string{`set content = '{}'`, `set pdf_sha256 = 'x'`, `set state = 'draft'`, `set texts = '{"a": {}}'`} {
		if !failing(t, m.client, `update public.report_editions `+statement) {
			t.Errorf("the database lets an issued edition be changed: %s", statement)
		}
	}
}

func Test_v1_reports_deleting_an_issued_edition_removes_its_files(t *testing.T) {
	m := newMetering(t, nil)
	report, edition := m.issued(nil, "empty_page")
	file := "reports/" + edition["uuid"].(string) + "/report.pdf"
	m.send(m.asha, http.MethodDelete, m.edition(report, edition), nil, http.StatusConflict)
	exec(t, m.client, `insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, state, texts, created_at, updated_at)
		select gen_random_uuid(), id, organization_id, '2026-10-01', '2026-10-31', 'UTC', 'draft', '{}', now(), now() from public.reports`)
	m.send(m.asha, http.MethodDelete, m.edition(report, edition), nil, http.StatusNoContent)
	if m.hasFile(file) {
		t.Error("the PDF is left behind")
	}
	report, edition = m.issued(nil, "empty_page")
	m.send(m.asha, http.MethodDelete, m.at(report), nil, http.StatusNoContent)
	if m.hasFile("reports/" + edition["uuid"].(string) + "/report.pdf") {
		t.Error("the PDF of a deleted report is left behind")
	}
}
