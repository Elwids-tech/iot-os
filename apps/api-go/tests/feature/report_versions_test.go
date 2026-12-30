package feature_test

import (
	"fmt"
	"net/http"
	"testing"
)

// The versions of a report (spec 046, FR-024): what each save left, whose it was, and an earlier
// one as the current one again.

func (s *reportsTest) versions(report map[string]any) []any {
	s.t.Helper()

	return s.send(s.asha, http.MethodGet, s.at(report)+"/revisions", nil, http.StatusOK)["data"].([]any)
}

func Test_report_versions_name_the_agent_and_come_back(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	report, draft := m.made(m.asha, nil)
	report, draft = m.saves(m.asha, report, draft, func(body map[string]any) {
		body["texts"] = map[string]any{"total": map[string]any{"message": map[string]any{"text": "My own words"}}}
	})
	read := agent.call("get_report", map[string]any{"report_uuid": report["uuid"]}).Data
	definition := object(t, read["definition"])
	definition["title"], definition["pages"] = "By the agent", list(t, definition["pages"])[:1]
	agent.saves(changing(read, map[string]any{"definition": definition, "texts": map[string]any{"total": map[string]any{"message": "The agent's words"}}}))
	read = agent.call("get_report", map[string]any{"report_uuid": report["uuid"]}).Data
	agent.saves(changing(read, map[string]any{"texts": map[string]any{"total": map[string]any{"message": "Its second try"}}}))

	kept := m.versions(report)
	if len(kept) != 3 {
		t.Fatalf("the versions are %v", kept)
	}
	newest, last := kept[0].(map[string]any), kept[2].(map[string]any)
	if newest["origin"] != "agent" || newest["title"] != "By the agent" || newest["pages"] != 2.0 || newest["current"] != true || newest["by"].(map[string]any)["name"] == nil ||
		last["origin"] != nil || last["title"] != "Cold rooms" || last["current"] != false || last["edition"].(map[string]any)["starts_on"] != "2026-11-01" {
		t.Errorf("the versions are %v", kept)
	}

	path := fmt.Sprintf("%s/revisions/%v/restore", m.at(report), last["revision"])
	m.send(m.asha, http.MethodPost, path, map[string]any{"revision": 1}, http.StatusConflict)
	m.refused(http.MethodPost, path, map[string]any{}, "revision")
	m.send(m.asha, http.MethodPost, m.at(report)+"/revisions/999/restore", map[string]any{"revision": newest["revision"]}, http.StatusNotFound)
	back := m.send(m.asha, http.MethodPost, path, map[string]any{"revision": newest["revision"]}, http.StatusOK)["data"].(map[string]any)
	now, words := back["report"].(map[string]any), back["draft"].(map[string]any)
	message := words["texts"].(map[string]any)["total"].(map[string]any)["message"].(map[string]any)
	if now["title"] != "Cold rooms" || now["revision"] != newest["revision"].(float64)+1 || message["text"] != "My own words" || message["by"] != "person" || len(now["definition"].(map[string]any)["pages"].([]any)) < 3 {
		t.Errorf("it is back as %v, saying %v", now, message)
	}
	// Going back is a version of its own, so that the agent's can come back too.
	kept = m.versions(report)
	if first := kept[0].(map[string]any); len(kept) != 4 || first["origin"] != nil || first["current"] != true {
		t.Errorf("after going back the versions are %v", kept)
	}
	if got := m.actions(); got != "report.created report.updated report.updated report.updated" {
		t.Errorf("recorded: %s", got)
	}
}

func Test_report_version_after_its_edition_was_issued(t *testing.T) {
	m := newMetering(t, nil)
	report, _ := m.issued(nil, "empty_page", "old_figures")
	kept := m.versions(report)
	first := kept[len(kept)-1].(map[string]any)
	path := fmt.Sprintf("%s/revisions/%v/restore", m.at(report), first["revision"])
	text := func() string {
		return value[string](t, m.client, `select content::text || texts::text from public.report_editions where state = 'issued'`)
	}
	before := text()
	back := m.send(m.asha, http.MethodPost, path, map[string]any{"revision": report["revision"]}, http.StatusOK)["data"].(map[string]any)
	if back["draft"] != nil {
		t.Errorf("without a draft it answers %v", back["draft"])
	}
	if text() != before {
		t.Error("the issued edition changed")
	}
}

func Test_report_versions_are_the_editors(t *testing.T) {
	s := newReports(t)
	report, draft := s.made(s.asha, nil)
	restore := fmt.Sprintf("%s/revisions/%v/restore", s.at(report), report["revision"])
	numbers := s.at(report) + "/editions/" + draft["uuid"].(string) + "/numbers"
	// Somebody else of the organization is not even told of the report.
	s.vikMay("Report.view", "Report.create")
	s.send(s.vik, http.MethodGet, s.at(report)+"/revisions", nil, http.StatusNotFound)
	s.send(s.vik, http.MethodPost, restore, map[string]any{"revision": report["revision"]}, http.StatusNotFound)
	s.send(s.vik, http.MethodPost, numbers, map[string]any{"page_id": "total", "text": "1 kWh"}, http.StatusNotFound)
	// Neither is the author who may no longer make reports.
	exec(t, s.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name in ('Report.create', 'Report.manage'))`)
	s.send(s.asha, http.MethodGet, s.at(report)+"/revisions", nil, http.StatusNotFound)
	s.send(s.asha, http.MethodPost, restore, map[string]any{"revision": report["revision"]}, http.StatusNotFound)
	s.send(s.asha, http.MethodPost, numbers, map[string]any{"page_id": "total", "text": "1 kWh"}, http.StatusNotFound)
}
