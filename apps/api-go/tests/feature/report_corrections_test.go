package feature_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Corrections (spec 046 US4 scenario 5): a new version of an issued edition, with its own number
// and date. The one before stays exactly as it was issued.
func Test_v1_reports_an_edition_is_corrected(t *testing.T) {
	m := newMetering(t, nil)
	report, first := m.inOctober(nil)
	issued := m.opened(m.asha, report, first)
	correct := func(edition map[string]any, want int) map[string]any {
		return m.send(m.asha, http.MethodPost, m.edition(report, edition)+"/correction", nil, want)
	}
	// Late readings arrived meanwhile.
	answer := m.runtime.answer
	m.runtime.answer = func(path string, q url.Values) (int, any) {
		status, body := answer(path, q)
		if path != "summary" && q.Get("device_uuid") == coldRoomOne && strings.HasPrefix(q.Get("from"), "2026-10") {
			body.(map[string]any)["data"].(map[string]any)["points"].([]any)[0].(map[string]any)["increase"] = 210.0
		}

		return status, body
	}
	data := correct(first, http.StatusCreated)["data"].(map[string]any)
	report = data["report"].(map[string]any)
	draft := data["draft"].(map[string]any)
	if draft["version"] != 2.0 || draft["state"] != "draft" || draft["starts_on"] != "2026-10-01" || draft["uuid"] == first["uuid"] {
		t.Fatalf("the correction is %v", draft)
	}
	opened := m.opened(m.asha, report, draft)
	if firstFigure(t, opened, "total")["value"] != 5060.0 || !strings.Contains(asText(t, opened["texts"]), "A warm month") || opened["for_reference"] != nil {
		t.Errorf("it opens as %v", opened)
	}
	correct(first, http.StatusConflict)
	correct(draft, http.StatusConflict)
	// It stays with its period.
	m.refused(http.MethodPut, m.at(report), saving(report, opened, func(body map[string]any) {
		body["starts_on"], body["ends_on"] = "2026-09-01", "2026-09-30"
	}), "starts_on")

	second := m.issue(m.asha, report, draft, looked(opened), http.StatusOK)["data"].(map[string]any)
	report = second["report"].(map[string]any)
	if shown := second["draft"].(map[string]any); shown["version"] != 2.0 || shown["state"] != "issued" || shown["replaced"] != false {
		t.Errorf("issued, it is %v", shown)
	}
	old := m.opened(m.asha, report, first)
	if old["replaced"] != true || asText(t, old["content"]) != asText(t, issued["content"]) || old["issued_at"] != issued["issued_at"] {
		t.Errorf("the first version is now %v", old)
	}
	refused := correct(first, http.StatusConflict)
	if !strings.Contains(asText(t, refused), "Correct version 2 instead") {
		t.Errorf("correcting the first again answers %v", refused)
	}
	// November is prepared from the version that counts, and October stays one period.
	if next := report["next_period"].(map[string]any); next["starts_on"] != "2026-11-01" {
		t.Errorf("the next period is %v", next)
	}
	// Kept as it is even by whoever reaches the database.
	if got := value[string](t, m.client, `select string_agg(version || ' ' || state || ' ' || (answers is not null), ', ' order by version) from public.report_editions`); got != "1 issued true, 2 issued true" {
		t.Errorf("the editions are %s", got)
	}
}
