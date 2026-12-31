package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/domain/reports"
	"app/tests"
)

// Reports through a person's own agent (spec 046 US3, contracts/agent-tools.md): the same report
// as one made in the portal, private to the person, with every figure from the platform. The
// readings are those of the calculation tests: the rooms use 150 kWh a day in November.

func reportAgent(t *testing.T, level string) (*metering, *drafting) {
	t.Helper()
	keys := oauthKeys(t)
	m := newMetering(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_AGENTS_REDIRECT_DOMAINS": "*",
		"PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})

	return m, newDrafting(t, m.client, keys, "admin@example.test", level)
}

func inNovemberOnly(more map[string]any) map[string]any {
	more["period"] = map[string]any{"starts_on": "2026-11-01", "ends_on": "2026-11-30"}

	return more
}

// saves is a save that the platform took.
func (d *drafting) saves(arguments map[string]any) map[string]any {
	d.t.Helper()
	answer := d.call("save_report", arguments)
	if answer.failed {
		d.t.Fatalf("nothing was saved: %+v", answer.Error)
	}

	return answer.Data
}

// refuses is a call that is refused with a code, naming a field or a detail.
func (d *drafting) refuses(tool string, arguments map[string]any, code, detail string) toolAnswer {
	d.t.Helper()
	answer := d.call(tool, arguments)
	if !answer.failed || answer.Error.Code != code {
		d.t.Errorf("%s answers %q %+v, not %s", tool, answer.Error.Code, answer.Error, code)

		return answer
	}
	if _, found := answer.Error.Details[detail]; detail != "" && !found {
		d.t.Errorf("%s is refused for %v, not %s", tool, answer.Error.Details, detail)
	}

	return answer
}

func codes(t *testing.T, listed any) string {
	t.Helper()
	found := []string{}
	for _, one := range list(t, listed) {
		found = append(found, object(t, one)["code"].(string))
	}

	return strings.Join(found, " ")
}

func changing(saved map[string]any, more map[string]any) map[string]any {
	report := saved["report"].(map[string]any)
	more["report_uuid"], more["revision"] = report["uuid"], report["revision"]

	return more
}

func Test_agent_saves_a_report(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	saved := agent.saves(inNovemberOnly(map[string]any{"definition": m.definition(nil),
		"texts": map[string]any{"total": map[string]any{"message": "The rooms used 4,500 kWh in November"}}}))
	report, edition := object(t, saved["report"]), object(t, saved["edition"])
	if report["private"] != true || saved["created"] != true || saved["calculating"] != false || edition["state"] != "draft" || edition["starts_on"] != "2026-11-01" {
		t.Errorf("it answers %v, %v", report, edition)
	}
	if address, _ := saved["portal_url"].(string); !strings.HasSuffix(address, "/reports/"+report["uuid"].(string)+"/"+edition["uuid"].(string)) || saved["pdf_url"] != address+"?pdf=1" {
		t.Errorf("it links to %v and %v", saved["portal_url"], saved["pdf_url"])
	}
	// The same report by hand has the same figures.
	byHand, draft := m.made(m.asha, nil)
	draft = m.opened(m.asha, byHand, draft)
	total := firstFigure(t, saved, "total")
	if total["value"] != 4500.0 || total["value"] != firstFigure(t, draft, "total")["value"] || asText(t, contentPage(t, saved, "days")["trend"]) != asText(t, contentPage(t, draft, "days")["trend"]) {
		t.Errorf("the agent is told %v", total)
	}
	if codes(t, saved["to_do"]) != "empty_page" {
		t.Errorf("it is to do %v", saved["to_do"])
	}
	// It is the person's own, with the agent as its origin.
	if got := value[string](t, m.client, `select u.email || ' ' || v.origin || ' ' || (e.texts->'total'->'message'->>'by') from public.reports r join public.users u on u.id = r.created_by
		join public.report_revisions v on v.report_id = r.id join public.report_editions e on e.report_id = r.id where r.uuid = ?::uuid`, report["uuid"]); got != "admin@example.test agent agent" {
		t.Errorf("it is kept as %s", got)
	}
	m.vikMay("Report.view", "Report.create")
	m.send(m.vik, http.MethodGet, m.at(report), nil, http.StatusNotFound)
	if got := m.actions(); got != "report.created report.created" {
		t.Errorf("recorded: %s", got)
	}
	if got := value[string](t, m.client, `select tool || ' ' || outcome || ' ' || (targets->>0) from public.agent_activity order by id desc limit 1`); got != "save_report answered "+report["uuid"].(string) {
		t.Errorf("the connection's activity is %s", got)
	}
}

func Test_agent_reads_reports_with_a_read_connection(t *testing.T) {
	m, agent := reportAgent(t, "read")
	if listed := strings.Join(agent.list(), ","); strings.Contains(listed, "save_report") || !strings.Contains(listed, "list_reports") || !strings.Contains(listed, "get_report") {
		t.Fatalf("it is offered %s", listed)
	}
	report, edition := m.issued(nil, "empty_page", "old_figures")
	m.scheduled(m.asha, report, onDay("first_working_day", "08:00"))
	answer := agent.call("list_reports", map[string]any{"search": "COLD"})
	listed := list(t, answer.Data["reports"])
	if answer.failed || len(listed) != 1 {
		t.Fatalf("it finds %+v", answer)
	}
	one := object(t, listed[0])
	if shown := object(t, list(t, one["editions"])[0]); one["may_edit"] != true || one["title"] != "Cold rooms" || shown["state"] != "issued" || shown["version"] != 1.0 || one["editions_total"] != 1.0 {
		t.Errorf("it is told %v", one)
	}
	if next := object(t, one["schedule"]); next["next_draft_at"] != "2027-01-01T08:00:00+00:00" || next["timezone"] == nil {
		t.Errorf("of the next draft it is told %v", next)
	}
	opened := agent.call("get_report", map[string]any{"report_uuid": report["uuid"]})
	if opened.failed || object(t, opened.Data["edition"])["uuid"] != edition["uuid"] || firstFigure(t, opened.Data, "total")["value"] != 4500.0 || len(list(t, opened.Data["to_do"])) != 0 ||
		object(t, opened.Data["definition"])["title"] != "Cold rooms" || object(t, opened.Data["report"])["revision"] == nil {
		t.Errorf("it reads %+v", opened)
	}
	only := agent.call("get_report", map[string]any{"report_uuid": report["uuid"], "page_id": "days"})
	if pages := list(t, object(t, only.Data["content"])["pages"]); len(pages) != 1 || object(t, pages[0])["id"] != "days" {
		t.Errorf("one page is %v", pages)
	}
	agent.refuses("get_report", map[string]any{"report_uuid": report["uuid"], "page_id": "gone"}, "invalid_input", "page_id")
	agent.refuses("get_report", map[string]any{"report_uuid": report["uuid"], "edition_uuid": coldRoomOne}, "not_found", "")
	agent.refuses("get_report", map[string]any{"report_uuid": coldRoomOne}, "not_found", "")
	// Somebody else's report, of the same organization.
	exec(t, m.client, `update public.reports set created_by = (select id from public.users where email = 'viewer@example.test')`)
	exec(t, m.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Report.manage')`)
	agent.refuses("get_report", map[string]any{"report_uuid": report["uuid"]}, "not_found", "")
	if none := agent.call("list_reports", map[string]any{}); len(list(t, none.Data["reports"])) != 0 {
		t.Errorf("it is shown %v", none.Data)
	}
}

func Test_agent_cannot_give_a_figure(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	page := func(field string, value any) map[string]any {
		return m.definition(func(definition map[string]any) {
			definition["pages"].([]any)[0].(map[string]any)["items"].([]any)[0].(map[string]any)[field] = value
		})
	}
	for name, one := range map[string]struct {
		arguments    map[string]any
		code, detail string
	}{
		"a value":             {map[string]any{"definition": page("value", 35)}, "values_not_accepted", "definition.pages.0.items.0.value"},
		"another field":       {map[string]any{"definition": page("difference_percent", 5)}, "values_not_accepted", "definition.pages.0.items.0.difference_percent"},
		"content":             {map[string]any{"definition": m.definition(nil), "content": map[string]any{}}, "values_not_accepted", "content"},
		"a value on a page":   {map[string]any{"definition": m.definition(nil), "texts": map[string]any{"days": map[string]any{"points": []any{1}}}}, "values_not_accepted", "texts.days.points"},
		"a figure of no kind": {map[string]any{"definition": page("figure", "average")}, "invalid", "definition.pages.0.items.0.figure"},
		"a figure in a title": {map[string]any{"definition": m.definition(func(d map[string]any) { d["title"] = "35 kWh saved" })}, "invalid", "definition.title"},
		"a page that is not":  {map[string]any{"definition": m.definition(nil), "texts": map[string]any{"more": map[string]any{"message": "x"}}}, "invalid", "texts.more"},
		"a reading it has not": {map[string]any{"definition": m.definition(func(d map[string]any) {
			d["measures"].([]any)[0].(map[string]any)["readings"].([]any)[0].(map[string]any)["parameter_uuid"] = coldRoomOne
		})}, "invalid", "definition.measures.0.readings.0"},
	} {
		t.Run(name, func(t *testing.T) {
			if answer := agent.refuses("save_report", inNovemberOnly(one.arguments), one.code, one.detail); !strings.HasPrefix(answer.Error.Message, "Nothing was saved.") {
				t.Errorf("it is told %q", answer.Error.Message)
			}
		})
	}
	agent.refuses("save_report", map[string]any{"definition": m.definition(nil)}, "invalid_input", "period")
	agent.refuses("save_report", map[string]any{"definition": m.definition(nil), "period": map[string]any{"starts_on": "2026-11-02", "ends_on": "2026-11-30"}}, "invalid", "period.starts_on")
	if made := value[int64](t, m.client, `select count(*) from public.reports`); made != 0 {
		t.Errorf("%d reports were saved", made)
	}
}

func Test_agent_changes_a_draft(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	report, draft := m.made(m.asha, nil)
	m.saves(m.asha, report, draft, func(body map[string]any) {
		body["texts"] = map[string]any{"total": map[string]any{"message": map[string]any{"text": "My own words"}, "body": map[string]any{"text": "And why"}},
			"next": map[string]any{"decision": "Buy a curtain", "actions": []any{map[string]any{"id": "a1", "what": "Fit it"}}}}
	})
	read := agent.call("get_report", map[string]any{"report_uuid": report["uuid"]}).Data
	// What it does not name stays the person's.
	saved := agent.saves(changing(read, map[string]any{"texts": map[string]any{"total": map[string]any{"message": "The rooms used more"},
		"next": map[string]any{"actions": []any{map[string]any{"id": "a1", "what": "Fit it"}, map[string]any{"what": "Check the doors", "by_date": "2026-12-15"}}}}}))
	replaced := list(t, saved["replaced"])
	if len(replaced) != 1 || object(t, replaced[0])["text"] != "My own words" || object(t, replaced[0])["page_id"] != "total" || object(t, replaced[0])["field"] != "message" {
		t.Errorf("it replaced %v", replaced)
	}
	opened := m.opened(m.asha, report, draft)
	texts := opened["texts"].(map[string]any)
	total, next := texts["total"].(map[string]any), texts["next"].(map[string]any)
	actions := next["actions"].([]any)
	if total["message"].(map[string]any)["by"] != "agent" || total["body"].(map[string]any)["by"] != "person" || next["decision"] != "Buy a curtain" || next["decision_by"] != nil ||
		actions[0].(map[string]any)["set_by"] != nil || actions[1].(map[string]any)["set_by"] != "agent" || actions[1].(map[string]any)["id"] != "a2" {
		t.Errorf("the draft says %v", texts)
	}
	if got := remarked(opened, "warnings"); got != "actions_not_confirmed" {
		t.Errorf("before issuing the person reads %s", got)
	}
	// An action's origin is the author's to know: no page shows it.
	if shown := contentPage(t, opened, "next")["actions"].([]any)[1].(map[string]any); shown["set_by"] != nil {
		t.Errorf("the page shows %v", shown)
	}
	// The person confirms it by saving it as theirs.
	now := m.send(m.asha, http.MethodGet, m.at(report), nil, http.StatusOK)["data"].(map[string]any)
	delete(actions[1].(map[string]any), "set_by")
	if _, after := m.saves(m.asha, now, opened, nil); remarked(after, "warnings") != "" {
		t.Errorf("after confirming there is %v", after["warnings"])
	}

	// Read before that save, it is out of date and saves nothing.
	agent.refuses("save_report", changing(saved, map[string]any{"texts": map[string]any{"total": map[string]any{"message": "Mine"}}}), "outdated", "")
	agent.refuses("save_report", map[string]any{"report_uuid": report["uuid"], "texts": map[string]any{}}, "invalid_input", "revision")
	agent.refuses("save_report", changing(saved, inNovemberOnly(map[string]any{})), "outdated", "")
	// Removing a page tells which of the person's words went with it.
	read = agent.call("get_report", map[string]any{"report_uuid": report["uuid"]}).Data
	definition := object(t, read["definition"])
	definition["pages"] = list(t, definition["pages"])[1:]
	if gone := list(t, agent.saves(changing(read, map[string]any{"definition": definition}))["replaced"]); len(gone) != 1 || object(t, gone[0])["text"] != "And why" {
		t.Errorf("with the page went %v", gone)
	}
}

func Test_agent_limits_targets_and_prices_wait_for_the_person(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	definition := m.definition(func(d map[string]any) {
		room := func(uuid string) any { return map[string]any{"device_uuid": uuid, "parameter_uuid": coldTemperature} }
		d["measures"] = append(d["measures"].([]any), map[string]any{"id": "warmth", "name": "Temperature", "readings": []any{room(coldRoomOne), room(coldRoomTwo)},
			// Whatever it says of who set it.
			"limit": map[string]any{"value": 8, "set_by": "person"}})
		d["measures"].([]any)[0].(map[string]any)["price"] = map[string]any{"amount": 0.25, "currency": "EUR"}
		d["targets"] = []any{map[string]any{"measure": "energy", "figure": "total", "value": 5000, "better": "lower", "for": "month", "set_by": "person"}}
		d["pages"] = append(d["pages"].([]any), map[string]any{"id": "warm", "component": "times", "measure": "warmth", "figure": "time_above", "rows": "devices"})
	})
	saved := agent.saves(inNovemberOnly(map[string]any{"definition": definition}))
	if got := codes(t, saved["to_do"]); got != "empty_page limit_not_confirmed price_not_confirmed target_not_confirmed" {
		t.Errorf("it is to do %s", got)
	}
	report := object(t, saved["report"])
	stored := func() string {
		return value[string](t, m.client, `select concat_ws(' ', definition->'measures'->1->'limit'->>'set_by', definition->'measures'->0->'price'->>'set_by', definition->'targets'->0->>'set_by') from public.reports where uuid = ?::uuid`, report["uuid"])
	}
	if got := stored(); got != "agent agent agent" {
		t.Errorf("they are set by %s", got)
	}
	// The person confirms them.
	now := m.send(m.asha, http.MethodGet, m.at(report), nil, http.StatusOK)["data"].(map[string]any)
	draft := now["editions"].([]any)[0].(map[string]any)
	draft["texts"] = map[string]any{}
	_, after := m.saves(m.asha, now, draft, func(body map[string]any) {
		d := body["definition"].(map[string]any)
		d["measures"].([]any)[1].(map[string]any)["limit"].(map[string]any)["set_by"] = "person"
		delete(d["measures"].([]any)[0].(map[string]any)["price"].(map[string]any), "set_by")
		delete(d["targets"].([]any)[0].(map[string]any), "set_by")
	})
	if got := remarked(after, "warnings"); got != "empty_page" || stored() != "person" {
		t.Errorf("after the person confirmed them: %s, %s", got, stored())
	}
	// What the agent leaves alone stays the person's, and what it changes is its own.
	read := agent.call("get_report", map[string]any{"report_uuid": report["uuid"]}).Data
	changed := object(t, read["definition"])
	object(t, list(t, changed["targets"])[0])["value"] = 4000
	agent.saves(changing(read, map[string]any{"definition": changed}))
	if got := stored(); got != "person agent" {
		t.Errorf("after a change of the target they are set by %s", got)
	}
}

func Test_agent_numbers_that_match_nothing_wait_for_the_person(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	saved := agent.saves(inNovemberOnly(map[string]any{"definition": m.definition(nil),
		"texts": map[string]any{"total": map[string]any{"message": "The rooms used 4,500 kWh, 35 kWh of it by the lamps", "body": "That is 150 kWh a day. [[Why did it fall?]]"}}}))
	if got := codes(t, saved["to_do"]); got != "open_question unconfirmed_number empty_page" {
		t.Fatalf("it is to do %s", got)
	}
	report, draft := object(t, saved["report"]), object(t, saved["edition"])
	opened := m.opened(m.asha, report, draft)
	message := func(opened map[string]any) map[string]any {
		return opened["texts"].(map[string]any)["total"].(map[string]any)["message"].(map[string]any)
	}
	if got := asText(t, message(opened)["unmatched"]); got != `[{"confirmed_by":null,"text":"35 kWh"}]` {
		t.Errorf("the editor marks %s", got)
	}
	path := m.edition(report, draft) + "/numbers"
	m.refused(http.MethodPost, path, map[string]any{"page_id": "total", "text": "36 kWh"}, "text")
	m.send(m.vik, http.MethodPost, path, map[string]any{"page_id": "total", "text": "35 kWh"}, http.StatusNotFound)
	after := m.send(m.asha, http.MethodPost, path, map[string]any{"page_id": "total", "text": "35 kWh"}, http.StatusOK)["data"].(map[string]any)
	confirmed := after["draft"].(map[string]any)
	if message(confirmed)["unmatched"].([]any)[0].(map[string]any)["confirmed_by"] == nil || message(confirmed)["by"] != "agent" || remarked(confirmed, "blocks") != "open_question" ||
		after["report"].(map[string]any)["revision"] != report["revision"].(float64)+1 {
		t.Errorf("after confirming it: %v, %v", message(confirmed), confirmed["blocks"])
	}
	// The agent's next words are looked at anew, and its question goes with the answer.
	read := agent.call("get_report", map[string]any{"report_uuid": report["uuid"]}).Data
	again := agent.saves(changing(read, map[string]any{"texts": map[string]any{"total": map[string]any{"message": "The lamps used 35 kWh", "body": nil}}}))
	if got := codes(t, again["to_do"]); got != "unconfirmed_number empty_page" {
		t.Errorf("with other words it is to do %s", got)
	}
	// The person's own words are theirs.
	now := m.send(m.asha, http.MethodGet, m.at(report), nil, http.StatusOK)["data"].(map[string]any)
	if _, own := m.saves(m.asha, now, draft, func(body map[string]any) {
		body["texts"] = map[string]any{"total": map[string]any{"message": map[string]any{"text": "Our lamps used 35 kWh"}}}
	}); remarked(own, "blocks") != "" {
		t.Errorf("the person's words are held up by %v", own["blocks"])
	}
}

func Test_agent_names_the_draft_it_changes(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	saved := agent.saves(inNovemberOnly(map[string]any{"definition": m.definition(nil)}))
	report, first := object(t, saved["report"]), object(t, saved["edition"])
	exec(t, m.client, `insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, created_at, updated_at)
		select gen_random_uuid(), id, organization_id, '2026-10-01', '2026-10-31', 'UTC', now(), now() from public.reports`)
	words := func() map[string]any { return map[string]any{"total": map[string]any{"message": "Less than before"}} }
	which := agent.refuses("save_report", changing(saved, map[string]any{"texts": words()}), "choose_edition", "drafts")
	if len(list(t, which.Error.Details["drafts"])) != 2 {
		t.Errorf("it may choose of %v", which.Error.Details)
	}
	saved = agent.saves(changing(saved, map[string]any{"edition_uuid": first["uuid"], "texts": words()}))
	if got := value[string](t, m.client, `select string_agg(starts_on || ' ' || coalesce(texts->'total'->'message'->>'text', '-'), ', ' order by starts_on) from public.report_editions`); got != "2026-10-01 -, 2026-11-01 Less than before" {
		t.Errorf("the drafts say %s", got)
	}
	agent.refuses("save_report", changing(saved, map[string]any{"edition_uuid": coldRoomOne, "texts": words()}), "invalid_input", "edition_uuid")
	exec(t, m.client, `update public.report_editions set calculation_id = null, state = 'issued', content = '{}', pdf_path = 'x', issued_at = now()`)
	agent.refuses("save_report", changing(saved, map[string]any{"edition_uuid": first["uuid"], "texts": words()}), "issued", "")
	agent.refuses("save_report", changing(saved, map[string]any{"texts": words()}), "issued", "")
	_ = report
}

// The organization's switch and the person's permissions hold for every call.
func Test_agent_reports_follow_the_person_and_the_switch(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	saved := agent.saves(inNovemberOnly(map[string]any{"definition": m.definition(nil)}))
	report := object(t, saved["report"])
	exec(t, m.client, `update public.organizations set agent_access_enabled = false where slug = 'acme-manufacturing'`)
	res := agent.agent.Send(http.MethodPost, "/mcp", json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_report","arguments":{"report_uuid":"`+report["uuid"].(string)+`"}}}`),
		map[string]string{"Authorization": "Bearer " + agent.bearer, "Accept": "application/json, text/event-stream", "Content-Type": "application/json"})
	if strings.Contains(res.Body, "Cold rooms") {
		t.Errorf("with agents switched off it reads %d %s", res.Status, res.Body)
	}
	exec(t, m.client, `update public.organizations set agent_access_enabled = true where slug = 'acme-manufacturing'`)
	exec(t, m.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name in ('Report.create', 'Report.manage'))`)
	agent.refuses("save_report", inNovemberOnly(map[string]any{"definition": m.definition(nil)}), "permission", "")
	agent.refuses("save_report", changing(saved, map[string]any{"texts": map[string]any{}}), "not_found", "")
	exec(t, m.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Report.view')`)
	agent.refuses("list_reports", map[string]any{}, "permission", "")
	agent.refuses("get_report", map[string]any{"report_uuid": report["uuid"]}, "permission", "")
}

// Without the worker the figures do not come, and the agent is told to ask again.
func Test_agent_is_told_that_figures_are_still_read(t *testing.T) {
	keys := oauthKeys(t)
	client := tests.NewWithEnv(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_AGENTS_REDIRECT_DOMAINS": "*", "QUEUE_CONNECTION": "database",
		"PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	s := newReportsOn(t, client)
	agent := newDrafting(t, client, keys, "admin@example.test", "draft")
	waits := reports.WaitForFigures
	reports.WaitForFigures = 400 * time.Millisecond
	t.Cleanup(func() { reports.WaitForFigures = waits })
	saved := agent.saves(inNovemberOnly(map[string]any{"definition": s.definition(nil), "texts": map[string]any{"total": map[string]any{"message": "It used 35 kWh"}}}))
	// Nobody can say yet whether a number is a figure.
	if saved["calculating"] != true || strings.Contains(codes(t, saved["to_do"]), "unconfirmed_number") {
		t.Errorf("it is told %v, %v", saved["calculating"], saved["to_do"])
	}
}

func Test_agent_lists_alerts_by_when_they_were_raised(t *testing.T) {
	m, agent := reportAgent(t, "read")
	m.alerted(coldRoomOne, "Too warm", "warning", "2026-11-05T10:00:00Z", "2026-11-05T11:00:00Z", false)
	m.alerted(coldRoomTwo, "Door open", "critical", "2026-10-05T10:00:00Z", nil, false)
	count := func(device string, arguments map[string]any) int {
		t.Helper()
		arguments["device_uuid"] = device
		answer := agent.call("list_alerts", arguments)
		if answer.failed {
			t.Fatalf("%+v", answer.Error)
		}

		return len(list(t, answer.Data["alerts"]))
	}
	november := func(more map[string]any) map[string]any {
		more["raised_from"], more["raised_to"] = "2026-11-01T00:00:00Z", "2026-12-01T00:00:00Z"

		return more
	}
	if got := fmt.Sprint(count(coldRoomOne, november(map[string]any{})), count(coldRoomOne, november(map[string]any{"condition": "active"})), count(coldRoomTwo, november(map[string]any{})),
		count(coldRoomTwo, map[string]any{"raised_to": "2026-11-01T00:00:00Z"}), count(coldRoomOne, map[string]any{}), count(coldRoomTwo, map[string]any{})); got != "1 0 0 1 0 1" {
		t.Errorf("it finds %v", got)
	}
	agent.refuses("list_alerts", map[string]any{"raised_from": "last month"}, "invalid_input", "raised_from")
}

// Another period of a report, through the person's agent (US4).
func Test_agent_prepares_the_next_period(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	report, october := m.inOctober(nil)
	read := agent.call("get_report", map[string]any{"report_uuid": report["uuid"]})
	if next := object(t, read.Data["next_period"]); next["starts_on"] != "2026-11-01" || next["ends_on"] != "2026-11-30" {
		t.Fatalf("it is told of %v", read.Data["next_period"])
	}
	ask := func(first, last string, more map[string]any) map[string]any {
		more["period"] = inPeriod(first, last)

		return changing(map[string]any{"report": map[string]any(report)}, more)
	}
	// Nothing to change, with every edition issued: it is told how to prepare one.
	if told := agent.refuses("save_report", changing(map[string]any{"report": map[string]any(report)}, map[string]any{"texts": map[string]any{}}), "issued", ""); !strings.Contains(told.Error.Message, "Give period") {
		t.Errorf("it is told %+v", told.Error)
	}
	agent.refuses("save_report", ask("2026-10-01", "2026-10-31", map[string]any{}), "period_exists", "")
	agent.refuses("save_report", ask("2026-11-01", "2026-11-20", map[string]any{}), "invalid", "period.starts_on")
	agent.refuses("save_report", ask("2026-11-01", "2026-11-30", map[string]any{"edition_uuid": october["uuid"]}), "invalid_input", "edition_uuid")
	stale := ask("2026-11-01", "2026-11-30", map[string]any{})
	stale["revision"] = 99
	agent.refuses("save_report", stale, "outdated", "")

	saved := agent.saves(ask("2026-11-01", "2026-11-30", map[string]any{"texts": map[string]any{"total": map[string]any{"message": "The rooms used 4,500 kWh in November"}}}))
	edition := object(t, saved["edition"])
	if edition["starts_on"] != "2026-11-01" || edition["state"] != "draft" || firstFigure(t, saved, "total")["value"] != 4500.0 {
		t.Errorf("it saves %v", saved)
	}
	opened := m.opened(m.asha, report, edition)
	if texts := asText(t, opened["texts"]); !strings.Contains(texts, "Fit the curtain") || !strings.Contains(texts, "4,500 kWh in November") || strings.Contains(texts, "A warm month") {
		t.Errorf("the draft says %s", texts)
	}
	// Without anything else the period is prepared too, and a refused change prepares none.
	report = object(t, m.send(m.asha, http.MethodGet, m.at(report), nil, http.StatusOK)["data"])
	agent.refuses("save_report", ask("2026-09-01", "2026-09-30", map[string]any{"texts": map[string]any{"gone": map[string]any{"message": "x"}}}), "invalid", "")
	if n := value[int64](t, m.client, `select count(*) from public.report_editions`); n != 2 {
		t.Errorf("a refused change left %d editions", n)
	}
	agent.saves(ask("2026-09-01", "2026-09-30", map[string]any{}))
	if n := value[int64](t, m.client, `select count(*) from public.report_editions`); n != 3 {
		t.Errorf("there are %d editions", n)
	}
}

// Somebody a report is shared with to edit changes it through their agent, as in the portal.
func Test_agent_changes_a_report_that_is_shared_to_edit(t *testing.T) {
	keys := oauthKeys(t)
	m := newMetering(t, map[string]string{"IOT_AGENTS_ENABLED": "true", "IOT_AGENTS_REDIRECT_DOMAINS": "*",
		"PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
	report, draft := m.made(m.asha, nil)
	m.vikMay("Report.view")
	m.shares(m.asha, report, "restricted", http.StatusOK, with("user", person(t, m, "viewer@example.test"), "view"))
	agent := newDrafting(t, m.client, keys, "viewer@example.test", "draft")
	texts := func() map[string]any {
		return map[string]any{"report_uuid": report["uuid"], "revision": report["revision"], "texts": map[string]any{"total": map[string]any{"message": "The rooms used 4,500 kWh"}}}
	}
	agent.refuses("save_report", texts(), "permission", "")
	m.shares(m.asha, report, "restricted", http.StatusOK, with("user", person(t, m, "viewer@example.test"), "edit"))
	if saved := agent.saves(texts()); saved["created"] != false || object(t, saved["edition"])["uuid"] != draft["uuid"] {
		t.Errorf("it answers %v", saved)
	}
	// A report of their own needs the permission to make one.
	agent.refuses("save_report", inNovemberOnly(map[string]any{"definition": m.definition(nil)}), "permission", "")
}

func Test_agent_numbers_in_actions_wait_for_the_person(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	saved := agent.saves(inNovemberOnly(map[string]any{"definition": m.definition(nil), "texts": map[string]any{"next": map[string]any{
		"actions": []any{map[string]any{"what": "Bring the 4,500 kWh down", "state": "open"}, map[string]any{"what": "Fit a curtain", "note": "It saves 730 kWh", "state": "open"}}, "decision": "Spend 12 bar on it"}}}))
	if got := codes(t, saved["to_do"]); got != "unconfirmed_number unconfirmed_number actions_not_confirmed" {
		t.Fatalf("it is to do %s: %v", got, saved["to_do"])
	}
	if said := asText(t, saved["to_do"]); !strings.Contains(said, "730 kWh") || !strings.Contains(said, "12 bar") || strings.Contains(said, "4,500 kWh") {
		t.Errorf("it is told %s", said)
	}
	// Confirming the actions stands for what they say.
	report, draft := object(t, saved["report"]), object(t, saved["edition"])
	_, after := m.saves(m.asha, m.send(m.asha, http.MethodGet, m.at(report), nil, http.StatusOK)["data"].(map[string]any), draft, func(body map[string]any) {
		next := m.opened(m.asha, report, draft)["texts"].(map[string]any)["next"].(map[string]any)
		for _, action := range next["actions"].([]any) {
			delete(action.(map[string]any), "set_by")
		}
		delete(next, "decision_by")
		body["texts"] = map[string]any{"next": next}
	})
	if remarked(after, "blocks") != "" {
		t.Errorf("after the person confirmed them it is held up by %v", after["blocks"])
	}
}

func Test_agent_names_nothing_after_a_figure(t *testing.T) {
	m, agent := reportAgent(t, "draft")
	labelled := func(label string) map[string]any {
		return inNovemberOnly(map[string]any{"definition": m.definition(func(definition map[string]any) {
			page := definition["pages"].([]any)[0].(map[string]any)
			page["items"].([]any)[0].(map[string]any)["label"] = label
		})})
	}
	agent.refuses("save_report", labelled("Saved 730 kWh"), "invalid", "definition.pages.0.items.0.label")
	agent.saves(labelled("Energy of both rooms"))
}
