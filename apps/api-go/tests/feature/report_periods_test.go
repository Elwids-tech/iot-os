package feature_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"app/tests"
)

// The next period of a report (spec 046 US4): the same pages with new figures, the actions that
// are still open, and no other old text.

// prepares is a period that is prepared: the report and its new draft.
func (m *metering) prepares(who *tests.Browser, report map[string]any, body any) (after, draft map[string]any) {
	m.t.Helper()
	data := m.send(who, http.MethodPost, m.at(report)+"/editions", body, http.StatusCreated)["data"].(map[string]any)

	return data["report"].(map[string]any), data["draft"].(map[string]any)
}

func inPeriod(first, last string) map[string]any {
	return map[string]any{"starts_on": first, "ends_on": last}
}

// inOctober is a report that begins in October, with words and two actions, issued.
func (m *metering) inOctober(edit func(map[string]any)) (report, edition map[string]any) {
	m.t.Helper()
	body := november(m.definition(edit))
	body["starts_on"], body["ends_on"] = "2026-10-01", "2026-10-31"
	data := m.send(m.asha, http.MethodPost, m.path, body, http.StatusCreated)["data"].(map[string]any)
	report, draft := m.saves(m.asha, data["report"].(map[string]any), data["draft"].(map[string]any), func(body map[string]any) {
		body["texts"] = map[string]any{
			"total": map[string]any{"message": map[string]any{"text": "A warm month"}, "body": map[string]any{"text": "The curtain was torn."}},
			"next": map[string]any{"decision": "Approve a second curtain.", "actions": []any{
				map[string]any{"id": "a1", "what": "Fit the curtain", "who": "Maintenance", "by_date": "2026-11-15", "state": "open"},
				map[string]any{"id": "a2", "what": "Order a seal", "who": "Stores", "state": "done"}}},
		}
	})
	answer := m.issue(m.asha, report, draft, looked(m.opened(m.asha, report, draft)), http.StatusOK)["data"].(map[string]any)

	return answer["report"].(map[string]any), answer["draft"].(map[string]any)
}

func Test_v1_reports_the_next_period_is_prepared(t *testing.T) {
	m := newMetering(t, nil)
	report, october := m.inOctober(nil)
	if next := report["next_period"].(map[string]any); next["starts_on"] != "2026-11-01" || next["ends_on"] != "2026-11-30" || next["over"] != true {
		t.Fatalf("the next period is %v", next)
	}
	before := asText(t, m.opened(m.asha, report, october))
	m.reads()
	after, draft := m.prepares(m.asha, report, nil)
	m.reading("one 2026-10", "one 2026-11", "two 2026-10", "two 2026-11")
	if draft["starts_on"] != "2026-11-01" || draft["ends_on"] != "2026-11-30" || draft["state"] != "draft" || draft["version"] != 1.0 {
		t.Errorf("it prepares %v", draft)
	}
	// Whoever is editing another draft goes on: the report is as it was.
	if after["revision"] != report["revision"] || len(after["editions"].([]any)) != 2 || m.actions() != "report.created report.edition.issued report.edition.prepared" {
		t.Errorf("the report is %v after %s", after, m.actions())
	}
	opened := m.opened(m.asha, report, draft)
	if total := firstFigure(t, opened, "total"); total["value"] != 4500.0 || total["compared_text"] != "4,960 kWh in October" {
		t.Errorf("the total is %v", total)
	}
	// The open action came along with its person and date; no other text did.
	if texts := asText(t, opened["texts"]); texts != `{"next":{"actions":[{"by_date":"2026-11-15","id":"a1","note":null,"state":"open","what":"Fit the curtain","who":"Maintenance"}],"body":null,"decision":null,"marked_day":null,"message":null}}` &&
		(strings.Contains(texts, "seal") || strings.Contains(texts, "warm") || strings.Contains(texts, "second") || !strings.Contains(texts, `"by_date":"2026-11-15"`)) {
		t.Errorf("the texts are %s", texts)
	}
	// What was said last time is beside it, and in no document.
	reference := opened["for_reference"].(map[string]any)
	if got := asText(t, reference["texts"]); reference["uuid"] != october["uuid"] || got != `{"next":{"body":null,"decision":"Approve a second curtain.","message":null},"total":{"body":"The curtain was torn.","decision":null,"message":"A warm month"}}` {
		t.Errorf("for reference there is %v", reference)
	}
	if strings.Contains(asText(t, opened["content"]), "A warm month") {
		t.Error("the last message is in the new document")
	}
	// The edition before is as it was issued.
	if now := asText(t, m.opened(m.asha, report, october)); now != before {
		t.Errorf("October is now %s, not %s", now, before)
	}
	// The same period again is refused, and so is one that has not begun.
	again := m.send(m.asha, http.MethodPost, m.at(report)+"/editions", inPeriod("2026-11-01", "2026-11-30"), http.StatusConflict)
	if !strings.Contains(asText(t, again), "already") {
		t.Errorf("November again answers %v", again)
	}
	m.refused(http.MethodPost, m.at(report)+"/editions", inPeriod("2099-01-01", "2099-01-31"), "starts_on")
	m.refused(http.MethodPost, m.at(report)+"/editions", inPeriod("2026-09-02", "2026-09-30"), "starts_on")
	// An earlier one can be prepared, with nothing from later ones.
	_, september := m.prepares(m.asha, report, inPeriod("2026-09-01", "2026-09-30"))
	if texts := asText(t, m.opened(m.asha, report, september)["texts"]); texts != "{}" {
		t.Errorf("September begins with %s", texts)
	}
}

func Test_v1_reports_who_may_prepare(t *testing.T) {
	m := newMetering(t, nil)
	report, edition := m.inOctober(nil)
	path := m.at(report) + "/editions"
	m.vikMay("Device.view", "Report.view", "Report.create")
	m.send(m.vik, http.MethodPost, path, nil, http.StatusNotFound)
	m.send(m.vik, http.MethodPost, path+"/"+edition["uuid"].(string)+"/correction", nil, http.StatusNotFound)
	m.send(m.asha, http.MethodPost, strings.Replace(path, m.path, m.harbourPath, 1), nil, http.StatusNotFound)
}

// 12 drafts are a report's most (R9).
func Test_v1_reports_have_a_limit_of_drafts(t *testing.T) {
	m := newMetering(t, nil)
	report, _ := m.made(m.asha, func(definition map[string]any) {
		definition["pages"] = []any{map[string]any{"id": "words", "component": "text"}}
	})
	for month := 1; month <= 11; month++ {
		first := fmt.Sprintf("2025-%02d-01", month)
		last := value[string](t, m.client, `select to_char(?::date + interval '1 month - 1 day', 'YYYY-MM-DD')`, first)
		// Ten in a minute are all that may be asked for.
		if month > 9 {
			exec(t, m.client, `insert into public.report_editions (uuid, organization_id, report_id, starts_on, ends_on, timezone, version, state, texts, created_at, updated_at)
				select gen_random_uuid(), e.organization_id, e.report_id, ?::date, ?::date, e.timezone, 1, 'draft', '{}', now(), now() from public.report_editions e order by e.id limit 1`, first, last)

			continue
		}
		m.prepares(m.asha, report, inPeriod(first, last))
	}
	refused := m.send(m.asha, http.MethodPost, m.at(report)+"/editions", inPeriod("2024-01-01", "2024-01-31"), http.StatusUnprocessableEntity)
	if !strings.Contains(asText(t, refused), "12 drafts") {
		t.Errorf("the 13th draft answers %v", refused)
	}
}

func Test_v1_reports_of_longer_periods(t *testing.T) {
	m := newMetering(t, nil)
	of := func(unit, comparison, first, last string, target map[string]any) (map[string]any, map[string]any) {
		body := map[string]any{"starts_on": first, "ends_on": last, "definition": m.definition(func(definition map[string]any) {
			definition["period"] = map[string]any{"unit": unit, "comparison": comparison}
			definition["pages"] = definition["pages"].([]any)[:1]
			if target != nil {
				definition["targets"] = []any{target}
			}
		})}
		data := m.send(m.asha, http.MethodPost, m.path, body, http.StatusCreated)["data"].(map[string]any)

		return data["report"].(map[string]any), data["draft"].(map[string]any)
	}
	target := func(value float64, over string, days any) map[string]any {
		one := map[string]any{"measure": "energy", "figure": "total", "group": nil, "value": value, "better": "lower", "for": over}
		if days != nil {
			one["for_days"] = days
		}

		return one
	}
	// The runtime uses 150 kWh a day, and 160 in October.
	report, draft := of("quarter", "year_before", "2026-07-01", "2026-09-30", target(14000, "quarter", nil))
	opened := m.opened(m.asha, report, draft)
	if total := firstFigure(t, opened, "total"); total["text"] != "13,800 kWh" || total["compared_text"] != "13,800 kWh in the same quarter a year earlier" || total["target"].(map[string]any)["met"] != true {
		t.Errorf("a quarter is %v", total)
	}
	if label := opened["content"].(map[string]any)["period"].(map[string]any)["label"]; label != "July to September 2026" {
		t.Errorf("it is called %v", label)
	}
	if next := report["next_period"].(map[string]any); next["starts_on"] != "2026-10-01" || next["ends_on"] != "2026-12-31" {
		t.Errorf("after the quarter comes %v", next)
	}
	report, draft = of("year", "previous", "2025-01-01", "2025-12-31", nil)
	if total := firstFigure(t, m.opened(m.asha, report, draft), "total"); total["text"] != "54,750 kWh" || !strings.HasSuffix(total["compared_text"].(string), "kWh in 2024") {
		t.Errorf("a year is %v", total)
	}
	// Two weeks of the person's choice, with a target typed for 14 days.
	report, draft = of("dates", "previous", "2026-11-03", "2026-11-16", target(2000, "dates", 14))
	if total := firstFigure(t, m.opened(m.asha, report, draft), "total"); total["text"] != "2,100 kWh" || !strings.HasSuffix(total["compared_text"].(string), " kWh the 14 days before") || total["target"].(map[string]any)["met"] != false {
		t.Errorf("chosen dates are %v", total)
	}
	if next := report["next_period"].(map[string]any); next["starts_on"] != "2026-11-17" || next["ends_on"] != "2026-11-30" {
		t.Errorf("after the dates come %v", next)
	}
	// 21 days take no value typed for 14: it is asked again, never converted.
	_, longer := m.prepares(m.asha, report, inPeriod("2026-10-01", "2026-10-21"))
	opened = m.opened(m.asha, report, longer)
	if total := firstFigure(t, opened, "total"); total["target"] != nil && total["target"].(map[string]any)["value"] != nil || !strings.Contains(remarked(opened, "warnings"), "target") {
		t.Errorf("21 days show %v with %v", total["target"], opened["warnings"])
	}
	// A year and a day is too long.
	body := map[string]any{"starts_on": "2025-01-01", "ends_on": "2026-01-01", "definition": m.definition(func(definition map[string]any) {
		definition["period"] = map[string]any{"unit": "dates"}
	})}
	m.refused(http.MethodPost, m.path, body, "ends_on")
}

// A figure of October comes from its issued edition once its readings are gone (US4 scenario 3).
func Test_v1_reports_compare_with_an_earlier_edition(t *testing.T) {
	m := newMetering(t, nil)
	report, october := m.inOctober(nil)
	const nothingKept = `insert into public.telemetry_retention_settings (scope_key, days) values ('platform', 1) on conflict do nothing`
	exec(t, m.client, nothingKept)
	exec(t, m.client, `update public.telemetry_retention_settings set days = 1`)
	answer := m.runtime.answer
	m.runtime.answer = func(path string, q url.Values) (int, any) {
		if q.Get("to") < "2026-11-02" {
			if path == "summary" {
				return http.StatusOK, map[string]any{"data": nothingRead(q)}
			}

			return http.StatusOK, map[string]any{"data": map[string]any{"from": q.Get("from"), "to": q.Get("to"), "bucket": q.Get("bucket"), "timezone": q.Get("timezone"), "unit": nil, "points": []any{}}}
		}

		return answer(path, q)
	}
	_, draft := m.prepares(m.asha, report, nil)
	opened := m.opened(m.asha, report, draft)
	total := firstFigure(t, opened, "total")
	if total["compared_text"] != "4,960 kWh in October" || !strings.Contains(asText(t, total["marks"]), "from_edition") || total["from_edition"] != october["uuid"] {
		t.Errorf("the total is %v", total)
	}
	if notes := asText(t, opened["content"]); !strings.Contains(notes, "since their readings are no longer kept") {
		t.Errorf("the document does not say where October comes from: %s", notes)
	}
	// In another time zone the days are others, so October's figures say nothing about them.
	_, draft = m.saves(m.asha, report, draft, func(body map[string]any) {
		body["definition"].(map[string]any)["timezone"] = "Pacific/Auckland"
	})
	opened = m.opened(m.asha, report, draft)
	total = firstFigure(t, opened, "total")
	if total["compared_text"] != "Not compared with October" || total["value"] == nil || total["from_edition"] != nil || !strings.Contains(asText(t, opened["content"]), "another reading, limit, time zone or calculation") {
		t.Errorf("in another zone the total is %v", total)
	}
}

// A device that left is named, and asked about, until it is replaced or taken out.
func Test_v1_reports_name_a_device_that_left(t *testing.T) {
	m := newMetering(t, nil)
	report, october := m.inOctober(nil)
	before := asText(t, m.opened(m.asha, report, october)["content"])
	exec(t, m.client, `update public.devices set organization_id = (select id from public.organizations where slug = 'harbour-shop'), site_id = null where uuid = ?::uuid`, coldRoomTwo)
	_, draft := m.prepares(m.asha, report, nil)
	opened := m.opened(m.asha, report, draft)
	if blocks := asText(t, opened["blocks"]); !strings.Contains(blocks, "device_gone") || !strings.Contains(blocks, "Cold room 2 is no longer in the organization") {
		t.Errorf("it asks %s", blocks)
	}
	if now := asText(t, m.opened(m.asha, report, october)["content"]); now != before {
		t.Error("October changed with the device")
	}
}
