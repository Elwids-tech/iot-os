package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"app/domain/reports"
	"app/tests"
)

// The figures of a report's draft (spec 046, contracts/report-content.md): read once by the
// queue's worker, shown with the draft, read again only where the report changed.

// metering is the reports test with a runtime that has a meter in each cold room: room 1 uses
// 100 kWh a day in November and 110 in October, room 2 uses 50 in both.
type metering struct {
	*reportsTest
	runtime *comparing
	// refuses are the devices the runtime has another answer for.
	refuses map[string]func() (int, any)
	// covered is the part of a period the counters have readings for.
	covered float64
}

func newMetering(t *testing.T, env map[string]string) *metering {
	t.Helper()
	runtime := &comparing{t: t}
	m := &metering{runtime: runtime, refuses: map[string]func() (int, any){}, covered: 1}
	runtime.answer = m.answer
	m.reportsTest = newReportsOn(t, tests.NewWithEnv(t, runtime.serve(env)))

	return m
}

func (m *metering) answer(path string, q url.Values) (int, any) {
	device := q.Get("device_uuid")
	if refuse := m.refuses[device]; refuse != nil {
		return refuse()
	}
	from, _ := time.Parse(time.RFC3339, q.Get("from"))
	to, _ := time.Parse(time.RFC3339, q.Get("to"))
	used := 100.0
	switch {
	case device == coldRoomTwo:
		used = 50
	case from.Month() == time.October:
		used = 110
	}
	switch {
	case path == "summary" && q.Get("parameter_uuid") == coldTemperature:
		one := summarized(q, "°C", 100, 400, 2, 9, 1, 4)
		one["limit"] = map[string]any{"value": 8, "above": side(10, 85, 7_200_000), "below": side(90, 315, 86_400_000), "crossed_up": 2, "crossed_down": 2}

		return http.StatusOK, map[string]any{"data": one}
	case path == "summary":
		return http.StatusOK, map[string]any{"data": summarized(q, "kWh", 43200, 1, 1, 9, m.covered, 1)}
	}
	points := []any{}
	for at := from; at.Before(to); at = at.AddDate(0, 0, 1) {
		points = append(points, map[string]any{"at": at.Format(time.RFC3339), "increase": used, "samples": 1440, "resets": 0, "partial": false})
	}

	return http.StatusOK, map[string]any{"data": map[string]any{"from": q.Get("from"), "to": q.Get("to"), "bucket": q.Get("bucket"), "timezone": q.Get("timezone"), "unit": "kWh", "points": points}}
}

// reads are the readings the runtime was asked for since the last look, as `device from`.
func (m *metering) reads() []string {
	m.runtime.mu.Lock()
	defer m.runtime.mu.Unlock()
	names := map[string]string{coldRoomOne: "one", coldRoomTwo: "two"}
	reads := []string{}
	for _, q := range m.runtime.asked {
		if q.Get("path") == "summary" {
			reads = append(reads, names[q.Get("device_uuid")]+" "+q.Get("from")[:7])
		}
	}
	m.runtime.asked = nil
	slices.Sort(reads)

	return reads
}

func (m *metering) reading(want ...string) {
	m.t.Helper()
	if got := m.reads(); !slices.Equal(got, want) {
		m.t.Errorf("the runtime was asked for %v, not %v", got, want)
	}
}

// edition is the path of a draft.
func (m *metering) edition(report, draft map[string]any) string {
	return m.at(report) + "/editions/" + draft["uuid"].(string)
}

func (m *metering) opened(who *tests.Browser, report, draft map[string]any) map[string]any {
	m.t.Helper()

	return m.send(who, http.MethodGet, m.edition(report, draft), nil, http.StatusOK)["data"].(map[string]any)
}

func contentPage(t *testing.T, draft map[string]any, id string) map[string]any {
	t.Helper()
	for _, page := range draft["content"].(map[string]any)["pages"].([]any) {
		if page := page.(map[string]any); page["id"] == id {
			return page
		}
	}
	t.Fatalf("there is no page %s", id)

	return nil
}

func firstFigure(t *testing.T, draft map[string]any, page string) map[string]any {
	t.Helper()

	return contentPage(t, draft, page)["figures"].([]any)[0].(map[string]any)
}

// remarked are the codes of a draft's blocks or warnings.
func remarked(draft map[string]any, list string) string {
	codes := []string{}
	for _, one := range draft[list].([]any) {
		codes = append(codes, one.(map[string]any)["code"].(string))
	}

	return strings.Join(codes, " ")
}

func (m *metering) calculations() int64 {
	return value[int64](m.t, m.client, `select count(*) from public.report_calculations`)
}

func Test_v1_reports_a_draft_has_its_figures(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	m.reading("one 2026-10", "one 2026-11", "two 2026-10", "two 2026-11")
	if most := m.runtime.most.Load(); most > 2 {
		t.Errorf("%d reads were under way at one moment", most)
	}
	opened := m.opened(m.asha, report, draft)
	calculation := opened["calculation"].(map[string]any)
	if calculation["status"] != "ready" || calculation["done"] != 5.0 || calculation["of"] != 5.0 || calculation["finished_at"] == nil {
		t.Errorf("the calculation is %v", calculation)
	}
	if remarked(opened, "blocks") != "" || opened["figures_hidden"] != false {
		t.Errorf("the draft is %v, %v", opened["blocks"], opened["figures_hidden"])
	}
	content := opened["content"].(map[string]any)
	if content["title"] != "Cold rooms" || content["period"].(map[string]any)["label"] != "November 2026" || content["organization"] != "Acme Manufacturing" {
		t.Errorf("the document is headed %v", content)
	}
	total := firstFigure(t, opened, "total")
	if got := fmt.Sprint(total["text"], " | ", total["compared_text"], " | ", total["difference_text"]); got != "4,500 kWh | 4,960 kWh in October | 9.3% less than October" {
		t.Errorf("the total is %s", got)
	}
	if message := contentPage(t, opened, "total")["message"].(map[string]any); message["by"] != "platform" || message["text"] != "Energy was 4,500 kWh, 9.3% less than October" {
		t.Errorf("the message is %v", message)
	}
	if about := contentPage(t, opened, "about")["devices"].([]any); len(about) != 2 || about[0].(map[string]any)["device"] != "Cold room 1" {
		t.Errorf("the devices are %v", about)
	}
	written, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	tests.AssertConforms(t, tests.SharedSchema(t, "reports/v1/report-content.schema.json"), string(written))
	// Opening it reads nothing and writes nothing.
	m.reading()
	if count := m.calculations(); count != 1 {
		t.Errorf("there are %d calculations", count)
	}
}

func Test_v1_reports_read_only_what_a_change_needs(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	m.reads()
	addPage := func(page map[string]any) func(map[string]any) {
		return func(body map[string]any) {
			definition := body["definition"].(map[string]any)
			definition["pages"] = append([]any{page}, definition["pages"].([]any)...)
		}
	}
	// The same readings on another page.
	report, draft = m.saves(m.asha, report, draft, addPage(map[string]any{"id": "rooms", "component": "comparison", "rows": "devices", "combined": true,
		"columns": []any{map[string]any{"measure": "energy", "figure": "total"}, map[string]any{"measure": "energy", "figure": "per_day"}}}))
	m.reading()
	if rows := contentPage(t, draft, "rooms")["comparison"].(map[string]any)["rows"].([]any); len(rows) != 2 || rows[0].(map[string]any)["cells"].([]any)[0].(map[string]any)["text"] != "3,000" {
		t.Errorf("the rows are %v", rows)
	}
	// Texts read nothing.
	report, draft = m.saves(m.asha, report, draft, func(body map[string]any) {
		body["texts"] = map[string]any{"total": map[string]any{"message": map[string]any{"text": "We saved"}}}
	})
	m.reading()
	if remarked(draft, "blocks") != "" {
		t.Errorf("after texts the draft is blocked: %v", draft["blocks"])
	}
	// A new measure reads its own readings.
	report, draft = m.saves(m.asha, report, draft, func(body map[string]any) {
		definition := body["definition"].(map[string]any)
		definition["measures"] = append(definition["measures"].([]any), map[string]any{"id": "air", "name": "Air", "limit": map[string]any{"value": 8},
			"readings": []any{map[string]any{"device_uuid": coldRoomOne, "parameter_uuid": coldTemperature}}})
		addPage(map[string]any{"id": "warm", "component": "figures", "items": []any{map[string]any{"measure": "air", "figure": "time_above"}}})(body)
	})
	m.reading("one 2026-10", "one 2026-11")
	if warm := firstFigure(t, draft, "warm"); warm["text"] != "2 h" {
		t.Errorf("the time above is %v", warm)
	}
	// Another period reads only its own: October was there to compare with.
	report, draft = m.saves(m.asha, report, draft, func(body map[string]any) { body["starts_on"], body["ends_on"] = "2026-10-01", "2026-10-31" })
	m.reading("one 2026-09", "one 2026-09", "two 2026-09")
	if status := draft["calculation"].(map[string]any)["status"]; status != "ready" {
		t.Errorf("the calculation is %v", status)
	}
	// One without a difference reads nothing either.
	_, draft = m.saves(m.asha, report, draft, func(body map[string]any) {
		body["definition"].(map[string]any)["period"] = map[string]any{"unit": "month", "comparison": "none"}
	})
	m.reading()
	if total := firstFigure(t, draft, "total"); total["compared_text"] != nil || total["difference_text"] != nil {
		t.Errorf("without a comparison the total is %v", total)
	}
}

func Test_v1_reports_calculation_reads_everything_again(t *testing.T) {
	m := newMetering(t, map[string]string{})
	report, draft := m.made(m.asha, nil)
	m.reads()
	path := m.edition(report, draft) + "/calculation"
	data := m.send(m.asha, http.MethodPost, path, map[string]any{}, http.StatusAccepted)["data"].(map[string]any)
	after := data["draft"].(map[string]any)
	if after["calculation"].(map[string]any)["uuid"] == draft["calculation"].(map[string]any)["uuid"] || data["report"].(map[string]any)["revision"] != report["revision"] {
		t.Errorf("after a refresh: %v", after["calculation"])
	}
	m.reading("one 2026-10", "one 2026-11", "two 2026-10", "two 2026-11")

	// Who has no part in the report is not told of it, and its author needs the devices.
	m.send(m.vik, http.MethodPost, path, map[string]any{}, http.StatusNotFound)
	m.send(m.asha, http.MethodPost, m.at(report)+"/editions/00000000-0000-4000-8000-00000000dead/calculation", map[string]any{}, http.StatusNotFound)
	exec(t, m.client, `update public.report_editions set calculation_id = null, state = 'issued', content = '{}', pdf_path = 'x', issued_at = now()`)
	if answer := m.send(m.asha, http.MethodPost, path, map[string]any{}, http.StatusConflict); !strings.Contains(answer["message"].(string), "issued") {
		t.Error(answer)
	}
	for range 7 {
		m.send(m.asha, http.MethodPost, path, map[string]any{}, http.StatusConflict)
	}
	m.send(m.asha, http.MethodPost, path, map[string]any{}, http.StatusTooManyRequests)
	// Saving has a limit of its own.
	m.send(m.asha, http.MethodPost, m.path, november(m.definition(nil)), http.StatusCreated)
}

func Test_v1_reports_a_reading_that_fails_is_asked_twice(t *testing.T) {
	m := newMetering(t, nil)
	m.refuses[coldRoomTwo] = func() (int, any) {
		return http.StatusGatewayTimeout, map[string]any{"message": "This range has too many readings to load in time. Choose a shorter range."}
	}
	report, draft := m.made(m.asha, nil)
	m.reading("one 2026-10", "one 2026-11", "two 2026-10", "two 2026-10", "two 2026-11", "two 2026-11")
	total := firstFigure(t, draft, "total")
	if total["text"] != "No figure" || total["value"] != nil || total["problem"].(map[string]any)["code"] != "took_too_long" || remarked(draft, "blocks") != "figure_problem" {
		t.Errorf("the total is %v, and the blocks %v", total, draft["blocks"])
	}
	if draft["calculation"].(map[string]any)["status"] != "ready" {
		t.Errorf("the calculation is %v", draft["calculation"])
	}
	// It is not asked at every save, but a change of the report asks once more.
	m.refuses = map[string]func() (int, any){}
	report, draft = m.saves(m.asha, report, draft, func(body map[string]any) { body["definition"].(map[string]any)["title"] = "Another" })
	m.reading()
	m.send(m.asha, http.MethodPost, m.edition(report, draft)+"/calculation", map[string]any{}, http.StatusAccepted)
	if after := m.opened(m.asha, report, draft); firstFigure(t, after, "total")["text"] != "4,500 kWh" || remarked(after, "blocks") != "" {
		t.Errorf("after a refresh the blocks are %v", after["blocks"])
	}

	// A unit that changed stays so, and is asked once.
	m.reads()
	m.refuses[coldRoomTwo] = func() (int, any) {
		return http.StatusUnprocessableEntity, map[string]any{"message": "The counter's unit changed in this range.", "errors": map[string]any{"from": []any{"The counter's unit changed in this range."}}}
	}
	m.send(m.asha, http.MethodPost, m.edition(report, draft)+"/calculation", map[string]any{}, http.StatusAccepted)
	problem := firstFigure(t, m.opened(m.asha, report, draft), "total")["problem"].(map[string]any)
	if problem["code"] != "unit_changed" || !strings.HasPrefix(problem["message"].(string), "The unit of Cold room 2's reading changed") {
		t.Errorf("the problem is %v", problem)
	}
}

// A period with a change of unit in it has no figure, and the draft names the day, so that the
// author can choose the time before it or after it.
func Test_v1_reports_name_the_day_a_unit_changed(t *testing.T) {
	for _, day := range []string{"2026-11-01", "2026-11-12", "2026-11-30"} {
		t.Run(day, func(t *testing.T) {
			m := newMetering(t, nil)
			changed, _ := time.Parse(time.RFC3339, day+"T09:30:00Z")
			m.runtime.answer = func(path string, q url.Values) (int, any) {
				from, _ := time.Parse(time.RFC3339, q.Get("from"))
				to, _ := time.Parse(time.RFC3339, q.Get("to"))
				if q.Get("device_uuid") == coldRoomTwo && from.Before(changed) && to.After(changed) {
					return http.StatusUnprocessableEntity, map[string]any{"message": "The counter's unit changed in this range.", "errors": map[string]any{"from": []any{"The counter's unit changed in this range."}}}
				}

				return m.answer(path, q)
			}
			report, draft := m.made(m.asha, nil)
			m.reads()
			problem := firstFigure(t, m.opened(m.asha, report, draft), "total")["problem"].(map[string]any)
			want := "The unit of Cold room 2's reading changed on " + changed.Format("2 January 2006") + ", so it has no figure for all of this period. Choose one that ends before that day or begins after it."
			if problem["code"] != "unit_changed" || problem["message"] != want {
				t.Errorf("the problem is %v", problem)
			}
		})
	}
}

func Test_v1_reports_figures_need_the_devices(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	id := draft["calculation"].(map[string]any)["uuid"].(string)
	exec(t, m.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view');
		delete from public.model_has_permissions where permission_id in (select id from public.permissions where name = 'Device.view')`)
	m.vikMay("Report.manage")
	hidden := m.opened(m.vik, report, draft)
	if hidden["figures_hidden"] != true || hidden["content"] != nil || hidden["calculation"] != nil || len(hidden["blocks"].([]any)) != 0 {
		t.Errorf("without devices the draft is %v", hidden)
	}
	m.send(m.vik, http.MethodPost, m.edition(report, draft)+"/calculation", map[string]any{}, http.StatusForbidden)
	// Who asked may no longer see the devices when the job runs.
	exec(t, m.client, `update public.report_calculations set status = 'queued', blocks = '{}'`)
	m.reads()
	if err := (reports.Calculate{Calculation: id}).Handle(m.client.Context()); err != nil {
		t.Fatal(err)
	}
	m.reading()
	if got := value[string](t, m.client, `select status || ': ' || error from public.report_calculations`); !strings.HasPrefix(got, "failed: The person who asked for these figures may no longer see the devices") {
		t.Errorf("the calculation is %s", got)
	}
	// Saving without that permission starts nothing.
	m.saves(m.vik, report, draft, func(body map[string]any) { body["starts_on"], body["ends_on"] = "2026-10-01", "2026-10-31" })
	if count := m.calculations(); count != 1 {
		t.Errorf("there are %d calculations after a save without the devices", count)
	}
}

func Test_report_calculation_that_runs_again_reads_nothing_again(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	job := reports.Calculate{Calculation: draft["calculation"].(map[string]any)["uuid"].(string)}
	m.reads()
	handle := func() {
		t.Helper()
		if err := job.Handle(m.client.Context()); err != nil {
			t.Fatal(err)
		}
	}
	handle()
	m.reading()
	// Cut short, it goes on where it was.
	exec(t, m.client, `update public.report_calculations set status = 'running', finished_at = null, alerts = null, blocks = (select jsonb_object_agg(key, value) from (select * from jsonb_each(blocks) order by key limit 3) kept)`)
	if remarked(m.opened(m.asha, report, draft), "blocks") != "calculating" {
		t.Error("a draft under way is not blocked")
	}
	if total := firstFigure(t, m.opened(m.asha, report, draft), "total"); total["text"] == "4,500 kWh" {
		t.Errorf("the total is there before its readings: %v", total)
	}
	handle()
	if reads := m.reads(); len(reads) != 1 {
		t.Errorf("it read %v", reads)
	}
	if after := m.opened(m.asha, report, draft); remarked(after, "blocks") != "" || firstFigure(t, after, "total")["text"] != "4,500 kWh" {
		t.Errorf("after it went on: %v", after["blocks"])
	}
	// One that no draft shows is left alone, and pruned after a day.
	exec(t, m.client, `update public.report_calculations set status = 'queued', blocks = '{}'`)
	exec(t, m.client, `update public.report_editions set calculation_id = null`)
	handle()
	m.reading()
	for _, one := range []struct {
		age  string
		left int64
	}{{"23 hours", 1}, {"25 hours", 0}} {
		exec(t, m.client, `update public.report_calculations set created_at = ?::timestamptz - ?::interval`, m.client.Now().UTC().Format(time.RFC3339), one.age)
		m.client.Command("reports:prune").AssertSuccessful()
		if left := m.calculations(); left != one.left {
			t.Errorf("after %s %d calculations are left", one.age, left)
		}
	}
	if err := job.Failed(m.client.Context(), nil); err != nil {
		t.Error(err)
	}
}

func Test_v1_reports_messages_the_platform_writes(t *testing.T) {
	m := newMetering(t, nil)
	report, draft := m.made(m.asha, nil)
	report, draft = m.saves(m.asha, report, draft, func(body map[string]any) {
		body["texts"] = map[string]any{"total": map[string]any{"message": map[string]any{"text": "We saved"}, "body": map[string]any{"text": "A lot. [[How?]]"}},
			"days": map[string]any{"message": map[string]any{"text": "Every day"}, "marked_day": "2026-11-12"}}
	})
	if remarked(draft, "blocks") != "open_question" || contentPage(t, draft, "total")["message"].(map[string]any)["by"] != "person" {
		t.Errorf("the draft is %v", draft)
	}
	path := m.edition(report, draft) + "/messages"
	m.send(m.vik, http.MethodPost, path, map[string]any{"page_ids": []any{"total"}}, http.StatusNotFound)
	m.send(m.asha, http.MethodPost, m.at(report)+"/editions/00000000-0000-4000-8000-00000000dead/messages", map[string]any{"page_ids": []any{"total"}}, http.StatusNotFound)
	m.refused(http.MethodPost, path, map[string]any{}, "page_ids")
	m.refused(http.MethodPost, path, map[string]any{"page_ids": []any{"total", "gone"}}, "page_ids.1")
	data := m.send(m.asha, http.MethodPost, path, map[string]any{"page_ids": []any{"total", "days"}}, http.StatusOK)["data"].(map[string]any)
	report, draft = data["report"].(map[string]any), data["draft"].(map[string]any)
	if report["revision"] != 3.0 || remarked(draft, "blocks") != "" || contentPage(t, draft, "total")["message"].(map[string]any)["text"] != "Energy was 4,500 kWh, 9.3% less than October" {
		t.Errorf("after it wrote: revision %v, %v", report["revision"], draft["blocks"])
	}
	if texts := fmt.Sprint(draft["texts"]); texts != "map[days:map[body:<nil> marked_day:2026-11-12 message:<nil>]]" {
		t.Errorf("the texts are %s", texts)
	}
	// Nothing to take away is no new version.
	if data := m.send(m.asha, http.MethodPost, path, map[string]any{"page_ids": []any{"total"}}, http.StatusOK)["data"].(map[string]any); data["report"].(map[string]any)["revision"] != 3.0 {
		t.Error("nothing changed, and it is a new revision")
	}
	exec(t, m.client, `update public.report_editions set calculation_id = null, state = 'issued', content = '{}', pdf_path = 'x', issued_at = now()`)
	m.send(m.asha, http.MethodPost, path, map[string]any{"page_ids": []any{"total"}}, http.StatusConflict)
}

// The documents the drawings are tested with are ones the schema allows.
func Test_report_documents_conform(t *testing.T) {
	kept, err := filepath.Glob(filepath.Join(tests.Root(), "contracts", "reports", "v1", "fixtures", "*.json"))
	if err != nil || len(kept) != 8 {
		t.Fatalf("there are %d documents: %v", len(kept), err)
	}
	for _, path := range kept {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		tests.AssertConforms(t, tests.SharedSchema(t, "reports/v1/report-content.schema.json"), string(raw))
	}
}

// A draft without its job would say for ever that its figures are being read.
func Test_report_calculation_is_queued_with_its_row(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"QUEUE_CONNECTION": "database"})
	s := newReportsOn(t, client)
	owedJobs{rows: `select count(*) from public.report_calculations`, queued: "reports 0",
		change: func() { s.asha.Send(http.MethodPost, s.path, november(s.definition(nil)), nil) }}.check(t, client)
	shown := s.send(s.asha, http.MethodGet, s.path, nil, http.StatusOK)["data"].([]any)[0].(map[string]any)
	draft := shown["drafts"].([]any)[0].(map[string]any)
	path := s.at(shown) + "/editions/" + draft["uuid"].(string)
	opened := s.send(s.asha, http.MethodGet, path, nil, http.StatusOK)["data"].(map[string]any)
	if status := opened["calculation"].(map[string]any); status["status"] != "queued" || status["done"] != 0.0 || remarked(opened, "blocks") != "calculating" {
		t.Errorf("a queued draft is %v, %v", status, opened["blocks"])
	}
	if total := firstFigure(t, opened, "total"); total["problem"].(map[string]any)["code"] != "calculating" || total["value"] != nil {
		t.Errorf("its total is %v", total)
	}
	written, _ := json.Marshal(opened["content"])
	tests.AssertConforms(t, tests.SharedSchema(t, "reports/v1/report-content.schema.json"), string(written))
	// A save meanwhile is taken up by the job that waits.
	report := s.send(s.asha, http.MethodGet, s.at(shown), nil, http.StatusOK)["data"].(map[string]any)
	s.saves(s.asha, report, opened, func(body map[string]any) { body["definition"].(map[string]any)["title"] = "Another" })
	if got := value[string](t, client, `select (select count(*) from api_go.jobs) || ' ' || count(*) || ' ' || min(definition->>'title') from public.report_calculations`); got != "1 1 Another" {
		t.Errorf("after a save there are %s", got)
	}
}
