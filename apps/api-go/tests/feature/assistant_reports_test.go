package feature_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/queuetest"
	"go.laravel.com/webtest"

	"app/domain/reports"
	"app/tests"
)

// Reports drafted in the conversation (spec 046 US2, research R12): the platform checks what the
// assistant asks for as a save is checked, calculates the figures, holds the words against them,
// and saves nothing before the person says so. The readings are those of the calculation tests.

type reporter struct {
	*metering
	provider *scripted
	talk     string
}

func reportTalk(t *testing.T, readings bool) *reporter {
	t.Helper()
	runtime := &comparing{t: t}
	m := &metering{runtime: runtime, refuses: map[string]func() (int, any){}}
	runtime.answer = m.answer
	// A reply reads the figures of its draft while it waits, so jobs run where they are asked for.
	client, provider := scriptedTalks(t, runtime.serve(map[string]string{"QUEUE_CONNECTION": "sync"}))
	m.reportsTest = newReportsOn(t, client)
	exec(t, client, `update public.organizations set assistant_readings_enabled = ? where slug = 'acme-manufacturing'`, readings)

	return &reporter{metering: m, provider: provider, talk: talkTo(t, m.asha)}
}

// says is a message with the provider's steps, and what the reply left.
func (r *reporter) says(text string, steps ...said) replied {
	r.t.Helper()
	r.provider.steps, r.provider.asked, r.provider.raw = steps, nil, nil
	reply := ask(r.t, r.asha, r.talk, text, pageWith(map[string]any{"can_show": []any{"reports"}}))
	if reply.status != http.StatusAccepted {
		r.t.Fatalf("the message answered %d: %s", reply.status, reply.body)
	}
	if len(r.provider.steps) > 0 {
		r.t.Errorf("the provider was not asked for %d more steps", len(r.provider.steps))
	}
	left := r.provider.left(reply.id)
	if left.Status != "completed" {
		r.t.Fatalf("the reply is %+v", left)
	}

	return left
}

// calls has the assistant call tools in one reply, and is what the last of them was answered.
func (r *reporter) calls(text string, calls ...called) toolAnswer {
	r.t.Helper()
	steps := []said{}
	for _, one := range calls {
		steps = append(steps, said{calls: []called{one}, in: 10, out: 5})
	}
	r.says(text, append(steps, said{text: "Done. [guide:none]", in: 10, out: 5})...)
	results := r.provider.results(len(calls))

	return answerOf(r.t, results[len(results)-1])
}

func answerOf(t *testing.T, result string) toolAnswer {
	t.Helper()
	var read struct {
		Data    map[string]any
		Error   string
		Code    string
		Details map[string]any
	}
	if err := json.Unmarshal([]byte(result), &read); err != nil {
		t.Fatalf("%v: %s", err, result)
	}
	answer := toolAnswer{Data: read.Data, failed: read.Code != ""}
	answer.Error.Code, answer.Error.Message, answer.Error.Details = read.Code, read.Error, read.Details

	return answer
}

// asked is a draft of a new report, changed by edit.
func (r *reporter) asked(edit func(map[string]any)) map[string]any {
	arguments := inNovemberOnly(map[string]any{"left_out": []any{},
		"definition": r.definition(func(definition map[string]any) { definition["audience"] = "Plant management" }),
		"reasons":    map[string]any{"total": "The one figure they are asked for.", "days": "It shows when it was used.", "alerts": "What went wrong.", "next": "What they decide."}})
	if edit != nil {
		edit(arguments)
	}

	return arguments
}

func (r *reporter) drafts(text string, edit func(map[string]any)) toolAnswer {
	r.t.Helper()
	answer := r.calls(text, called{"draft_report", r.asked(edit)})
	if answer.failed {
		r.t.Fatalf("nothing was drafted: %+v", answer.Error)
	}

	return answer
}

func (r *reporter) declines(text string, arguments map[string]any, code, detail string) toolAnswer {
	r.t.Helper()
	answer := r.calls(text, called{"draft_report", arguments})
	if _, found := answer.Error.Details[detail]; answer.Error.Code != code || detail != "" && !found {
		r.t.Errorf("it answers %+v, not %s for %q", answer, code, detail)
	}

	return answer
}

type keptReport struct {
	ID          string
	Section     string
	Status      string
	Summary     string
	ContentHash string `json:"content_hash"`
	SubjectID   string `json:"subject_id"`
	Changes     map[string]any
	Result      map[string]any
}

func (r *reporter) kept() (proposals []keptReport, conversation map[string]any) {
	r.t.Helper()
	conversation = r.send(r.asha, http.MethodGet, acmeTalks+"/"+r.talk, nil, http.StatusOK)["data"].(map[string]any)
	encoded, _ := json.Marshal(conversation["proposals"])
	if err := json.Unmarshal(encoded, &proposals); err != nil {
		r.t.Fatal(err)
	}

	return proposals, conversation
}

func (r *reporter) latest() keptReport {
	r.t.Helper()
	proposals, _ := r.kept()
	if len(proposals) == 0 {
		r.t.Fatal("nothing is proposed")
	}

	return proposals[len(proposals)-1]
}

func (r *reporter) decides(proposal keptReport, decision string) *webtest.Response {
	r.t.Helper()
	asks++

	return r.asha.Send(http.MethodPost, acmeTalks+"/"+r.talk+"/proposals/"+proposal.ID+"/decision",
		map[string]any{"decision": decision, "content_hash": proposal.ContentHash, "request_id": fmt.Sprintf("a5c0ffee-0000-4000-8000-d%011d", asks)}, nil)
}

func (r *reporter) saved() (report, edition map[string]any) {
	r.t.Helper()
	res := r.decides(r.latest(), "approve")
	answers(r.t, res, http.StatusOK)
	var got struct {
		Data struct{ Result map[string]any }
	}
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil || got.Data.Result["report_uuid"] == nil {
		r.t.Fatalf("saving answered %s", res.Body)
	}

	return map[string]any{"uuid": got.Data.Result["report_uuid"]}, map[string]any{"uuid": got.Data.Result["edition_uuid"]}
}

func (r *reporter) reports() int {
	return value[int](r.t, r.client, `select count(*)::int from public.reports`)
}

func (s *reportsTest) previews() string {
	return strings.Replace(s.path, "/reports", "/report-previews", 1)
}

func (r *reporter) preview(who *tests.Browser, calculation any, want int) map[string]any {
	r.t.Helper()
	shown, _ := r.send(who, http.MethodGet, r.previews()+"/"+calculation.(string), nil, want)["data"].(map[string]any)

	return shown
}

func reportOf(answer toolAnswer) string {
	return answer.Data["report"].(map[string]any)["uuid"].(string)
}

func Test_assistant_drafts_a_report(t *testing.T) {
	r := reportTalk(t, true)
	made := r.drafts("How did the rooms do in November? It is for the plant manager.", func(asked map[string]any) {
		asked["texts"] = map[string]any{"total": map[string]any{"message": "The rooms used 4,500 kWh in November"}}
		asked["left_out"] = []any{"The same month last year"}
	})
	if made.Data["saved"] != false || made.Data["draft_waits"] != true || r.reports() != 0 {
		t.Fatalf("it answers %+v, with %d reports", made.Data, r.reports())
	}
	if firstFigure(t, made.Data, "total")["value"] != 4500.0 || made.Data["calculating"] != false || codes(t, made.Data["to_do"]) != "empty_page" {
		t.Errorf("it is told %v, %v", made.Data["content"], made.Data["to_do"])
	}
	draft, kept := reportOf(made), r.latest()
	document := object(t, kept.Changes["document"])
	if kept.Section != "report_change" || kept.Status != "pending" || kept.SubjectID != draft || kept.Summary != "Cold rooms" || asText(t, kept.Changes["left_out"]) != `["The same month last year"]` ||
		object(t, kept.Changes["report"])["uuid"] != nil || object(t, document["reasons"])["days"] != "It shows when it was used." {
		t.Errorf("the conversation keeps %+v", kept)
	}
	// Nothing was cut, which is an empty list for the portal and not null.
	if got := asText(t, kept.Changes["sentences_left_out"]); got != "[]" {
		t.Errorf("the sentences left out are %s", got)
	}

	// The person sees its figures, and nobody else does.
	shown := r.preview(r.asha, document["calculation_uuid"], http.StatusOK)
	if object(t, shown["calculation"])["status"] != "ready" || firstFigure(t, shown, "total")["value"] != 4500.0 || remarked(shown, "warnings") != "empty_page" {
		t.Errorf("they see %v", shown)
	}
	r.vikMay("Device.view", "Report.create", "Report.manage")
	r.preview(r.vik, document["calculation_uuid"], http.StatusNotFound)

	// The next change goes onto the draft and reads nothing twice.
	r.reads()
	next := r.calls("Show each room, and leave the alerts out", called{"draft_report", map[string]any{"report_uuid": draft,
		"definition": r.definition(func(definition map[string]any) {
			definition["audience"] = "Plant management"
			pages := definition["pages"].([]any)
			definition["pages"] = []any{pages[0], pages[1], map[string]any{"id": "rooms", "component": "comparison", "rows": "devices", "columns": []any{map[string]any{"measure": "energy", "figure": "total"}}, "draw": "doughnut"}, pages[3]}
		}), "reasons": map[string]any{"rooms": "They compare the rooms."}}})
	if next.failed || reportOf(next) != draft {
		t.Fatalf("the change answers %+v", next)
	}
	if got := changed(t, next.Data["changes"]); got != "added page rooms, removed page alerts" {
		t.Errorf("it says that %s", got)
	}
	r.reading()
	if work, _ := json.Marshal(r.provider.added(0)["work"]); !strings.Contains(string(work), "a draft that waits") || !strings.Contains(string(work), draft) || !strings.Contains(string(work), `"name":"Cold rooms"`) {
		t.Errorf("the next message was told %s", work)
	}
	proposals, _ := r.kept()
	if len(proposals) != 2 || proposals[0].Status != "superseded" || proposals[0].Changes["document"] != nil || proposals[1].Status != "pending" {
		t.Fatalf("the conversation keeps %+v", proposals)
	}
	if same := r.declines("Again", map[string]any{"report_uuid": draft, "texts": map[string]any{"total": map[string]any{"message": "The rooms used 4,500 kWh in November"}}}, "conflict", ""); !strings.Contains(same.Error.Message, "Nothing changes") {
		t.Errorf("the same again answers %+v", same)
	}

	// Saved, it is theirs alone, made by the assistant, and shows the figures it had.
	report, edition := r.saved()
	r.reading()
	if got := value[string](t, r.client, `select r.title || ' ' || u.email || ' ' || v.origin || ' ' || (e.texts->'total'->'message'->>'by') from public.reports r join public.users u on u.id = r.created_by
		join public.report_revisions v on v.report_id = r.id join public.report_editions e on e.report_id = r.id where r.uuid = ?::uuid`, report["uuid"]); got != "Cold rooms admin@example.test assistant assistant" {
		t.Errorf("it is saved as %s", got)
	}
	opened := r.opened(r.asha, report, edition)
	if firstFigure(t, opened, "total")["value"] != 4500.0 || remarked(opened, "blocks") != "" {
		t.Errorf("it opens as %v", opened)
	}
	_, conversation := r.kept()
	subjects := list(t, conversation["subjects"])
	if about := object(t, subjects[len(subjects)-1]); len(subjects) != 2 || about["kind"] != "report" || about["id"] != draft || object(t, about["target"])["uuid"] != report["uuid"] {
		t.Errorf("the conversation works on %v", subjects)
	}
}

// changed are the differences an answer names.
func changed(t *testing.T, listed any) string {
	t.Helper()
	said := []string{}
	for _, one := range list(t, listed) {
		one := object(t, one)
		what := fmt.Sprint(one["change"], " ", one["what"])
		if one["id"] != nil {
			what += " " + one["id"].(string)
		}
		if one["fields"] != nil {
			what += " (" + strings.Trim(asText(t, one["fields"]), `[]`) + ")"
		}
		said = append(said, what)
	}

	return strings.Join(said, ", ")
}

func Test_assistant_asks_who_a_report_is_for(t *testing.T) {
	r := reportTalk(t, true)
	r.declines("Make a report about November", r.asked(func(asked map[string]any) { delete(asked["definition"].(map[string]any), "audience") }), "invalid_input", "definition.audience")
	r.declines("For the plant manager", r.asked(func(asked map[string]any) { delete(asked, "reasons") }), "invalid_input", "reasons")
	r.declines("For the plant manager", r.asked(func(asked map[string]any) { delete(asked, "left_out") }), "invalid_input", "left_out")
	r.declines("For the plant manager", r.asked(func(asked map[string]any) { delete(asked, "period") }), "invalid_input", "period")
	r.declines("For the plant manager", r.asked(func(asked map[string]any) {
		object(t, list(t, asked["definition"].(map[string]any)["pages"])[0])["value"] = 12
	}), "values_not_accepted", "definition.pages.0.value")
	if proposals, _ := r.kept(); len(proposals) != 0 || r.reports() != 0 {
		t.Errorf("%d drafts wait", len(proposals))
	}
	// What the assistant is told to do is with the tools, and only for a portal that shows a draft.
	if told := r.provider.raw[0]; !strings.Contains(told, "Management reports. A report is") || !strings.Contains(r.provider.tools(0), "list_reports get_report draft_report decide_report") {
		t.Errorf("it is not told how to make a report, with %s", r.provider.tools(0))
	}
	// Nothing it has issues, shares or deletes one.
	for _, name := range strings.Fields(r.provider.tools(0)) {
		if strings.Contains(name, "issue") || strings.Contains(name, "share") || strings.Contains(name, "delete") {
			t.Errorf("it is offered %s", name)
		}
	}
	r.provider.writesPlain(r, "What can you do?")
	if told := r.provider.raw[0]; strings.Contains(told, "Management reports. A report is") || strings.Contains(r.provider.tools(0), "draft_report") {
		t.Error("a portal that cannot show a draft is offered one")
	}
	exec(t, r.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name in ('Report.create', 'Report.manage'))`)
	r.says("Make a report", said{text: "You may not. [guide:none]", in: 10, out: 5})
	if tools := r.provider.tools(0); !strings.Contains(tools, "list_reports get_report") || strings.Contains(tools, "draft_report") || strings.Contains(tools, "decide_report") ||
		!strings.Contains(r.provider.raw[0], "may read the reports shared with them") {
		t.Errorf("somebody who may only read them is offered %s", tools)
	}
	exec(t, r.client, `delete from public.role_has_permissions where permission_id in (select id from public.permissions where name = 'Report.view')`)
	r.says("Make a report", said{text: "You may not. [guide:none]", in: 10, out: 5})
	if strings.Contains(r.provider.tools(0), "report") {
		t.Errorf("somebody who may open none is offered %s", r.provider.tools(0))
	}
}

// writesPlain is a message from a portal that shows no reports.
func (s *scripted) writesPlain(r *reporter, text string) {
	s.t.Helper()
	s.steps, s.asked, s.raw = []said{{text: "This. [guide:none]", in: 10, out: 5}}, nil, nil
	if reply := ask(s.t, r.asha, r.talk, text, nil); reply.status != http.StatusAccepted {
		s.t.Fatal(reply.body)
	}
}

func Test_assistant_gives_no_number_that_nobody_gave(t *testing.T) {
	r := reportTalk(t, true)
	written := func(body string) map[string]any {
		return r.asked(func(asked map[string]any) { asked["texts"] = map[string]any{"total": map[string]any{"body": body}} })
	}
	// Told once, it writes it again.
	refused := r.declines("November, for the plant manager", written("The rooms used 4,500 kWh. That saved 8,200 kWh."), "figures_nobody_gave", "numbers")
	if got := asText(t, refused.Error.Details["numbers"]); got != `["8,200 kWh"]` {
		t.Errorf("it is told of %s", got)
	}
	answer := r.calls("November, for the plant manager", called{"draft_report", written("They used 4,500 kWh. That saved 8,200 kWh.")}, called{"draft_report", written("They used 4,500 kWh. That saved 8,200 kWh. It was approx. 150 kWh a day.")})
	if answer.failed || asText(t, answer.Data["sentences_left_out"]) != `[{"field":"body","page_id":"total","sentence":"That saved 8,200 kWh."}]` {
		t.Fatalf("the second time it answers %+v", answer)
	}
	kept := r.latest()
	if got := object(t, object(t, object(t, object(t, kept.Changes["document"])["texts"])["total"])["body"])["text"]; got != "They used 4,500 kWh. It was approx. 150 kWh a day." {
		t.Errorf("it keeps %q", got)
	}
	if list(t, kept.Changes["sentences_left_out"]) == nil {
		t.Error("the person is not told what was left out")
	}
	// A number the person wrote is theirs, and keeps no edition from being issued.
	own := r.calls("It is for the plant manager. We expect to save 8,200 kWh next year.", called{"draft_report", written("They expect to save 8,200 kWh next year.")})
	if own.failed || codes(t, own.Data["to_do"]) != "empty_page" {
		t.Fatalf("their own number answers %+v", own)
	}
	report, edition := r.saved()
	if opened := r.opened(r.asha, report, edition); remarked(opened, "blocks") != "" || !strings.Contains(asText(t, opened["texts"]), `"unmatched":[{"confirmed_by":`) {
		t.Errorf("it opens with %v and %s", opened["blocks"], asText(t, opened["texts"]))
	}
}

// While the figures are on their way nobody can say that a number is one of them, so it is left out.
func Test_assistant_gives_no_number_before_the_figures_are_there(t *testing.T) {
	r := reportTalk(t, true)
	waits := reports.WaitForFigures
	reports.WaitForFigures = 200 * time.Millisecond
	t.Cleanup(func() { reports.WaitForFigures = waits })
	queuetest.New(r.client, queuetest.Only(reports.Calculate{}))
	written := func(body string) map[string]any {
		return r.asked(func(asked map[string]any) { asked["texts"] = map[string]any{"total": map[string]any{"body": body}} })
	}
	refused := r.declines("November, for the plant manager", written("They used 9,900 kWh. The curtain helped."), "figures_nobody_gave", "numbers")
	if !strings.Contains(refused.Error.Message, "still being read") {
		t.Errorf("it is told %s", refused.Error.Message)
	}
	answer := r.calls("November, for the plant manager", called{"draft_report", written("They used 9,900 kWh.")}, called{"draft_report", written("They used 9,900 kWh. The curtain helped.")})
	if answer.failed || asText(t, answer.Data["sentences_left_out"]) != `[{"field":"body","page_id":"total","sentence":"They used 9,900 kWh."}]` {
		t.Errorf("the second time it answers %+v", answer)
	}
}

func Test_assistant_asks_for_what_is_the_persons(t *testing.T) {
	r := reportTalk(t, true)
	with := func(price, target any, limit map[string]any) map[string]any {
		return r.asked(func(asked map[string]any) {
			definition := asked["definition"].(map[string]any)
			measures := definition["measures"].([]any)
			if price != nil {
				measures[0].(map[string]any)["price"] = map[string]any{"amount": price, "currency": "EUR"}
			}
			if limit != nil {
				definition["measures"] = append(measures, map[string]any{"id": "cold", "name": "Temperature", "readings": []any{map[string]any{"device_uuid": coldRoomOne, "parameter_uuid": coldTemperature}}, "limit": limit})
				definition["pages"] = append(definition["pages"].([]any), map[string]any{"id": "limits", "component": "figures", "items": []any{map[string]any{"measure": "cold", "figure": "time_above"}}})
				asked["reasons"].(map[string]any)["limits"] = "Food spoils above it."
			}
			definition["targets"] = []any{map[string]any{"measure": "energy", "figure": "total", "value": target, "better": "lower", "for": "month"}}
		})
	}
	r.declines("For the plant manager", with(0.21, nil, nil), "not_given", "definition.measures.0.price")
	r.declines("For the plant manager", with(nil, 4000, nil), "not_given", "definition.targets.0.value")
	// Theirs once they wrote it, whatever its unit. A limit is the assistant's until they did.
	answer := r.calls("For the plant manager. We pay 0,21 a kWh and want at most 4 MWh.", called{"draft_report", with(0.21, 4000, map[string]any{"value": 8, "set_by": "person"})})
	if answer.failed || asText(t, answer.Data["limits_you_chose"]) != `[{"measure":"Temperature","value":8}]` || codes(t, answer.Data["to_do"]) != "empty_page limit_not_confirmed" {
		t.Fatalf("it answers %s, %s, %+v", asText(t, answer.Data["limits_you_chose"]), asText(t, answer.Data["to_do"]), answer.Error)
	}
	confirmed := r.calls("8 °C is right", called{"draft_report", map[string]any{"report_uuid": reportOf(answer), "definition": with(0.21, 4000, map[string]any{"value": 8, "set_by": "person"})["definition"]}})
	if confirmed.failed || confirmed.Data["limits_you_chose"] != nil || changed(t, confirmed.Data["changes"]) != `changed measure cold ("limit")` {
		t.Errorf("confirming it answers %+v", confirmed)
	}
	// An action and a decision wait for the person, and a question keeps the edition open.
	acted := r.calls("Add that the seals are to be replaced", called{"draft_report", map[string]any{"report_uuid": reportOf(answer), "texts": map[string]any{
		"next": map[string]any{"actions": []any{map[string]any{"what": "Replace the seals"}}}, "days": map[string]any{"body": "It rose on 12 November. [[Do you know why?]]"}}}})
	if codes(t, acted.Data["to_do"]) != "open_question actions_not_confirmed" {
		t.Errorf("it is to do %v", acted.Data["to_do"])
	}
}

func Test_assistant_changes_a_saved_report(t *testing.T) {
	r := reportTalk(t, true)
	report, draft := r.made(r.asha, nil)
	report, draft = r.saves(r.asha, report, draft, func(body map[string]any) {
		body["texts"] = map[string]any{"total": map[string]any{"message": map[string]any{"text": "We did well"}}}
	})
	uuid := report["uuid"].(string)
	r.declines("Change it", map[string]any{"report_uuid": uuid, "texts": map[string]any{}}, "invalid_input", "revision")
	read := r.calls("What does it show?", called{"get_report", map[string]any{"report_uuid": uuid}})
	if read.failed || read.Data["draft_waits"] != false || !strings.Contains(asText(t, read.Data["content"]), "We did well") {
		t.Fatalf("it reads as %+v", read)
	}
	revision := object(t, read.Data["report"])["revision"]
	r.declines("Change it", map[string]any{"report_uuid": uuid, "revision": 99, "texts": map[string]any{}}, "outdated", "")
	change := func(more map[string]any) map[string]any {
		more["report_uuid"], more["revision"] = uuid, revision

		return more
	}
	changedTo := r.calls("Explain the days", called{"draft_report", change(map[string]any{"texts": map[string]any{"days": map[string]any{"body": "They used 4,500 kWh."}}})})
	if changedTo.failed || changed(t, changedTo.Data["changes"]) != `changed words days ("explanation")` || changedTo.Data["replaced_words_of_the_person"] != nil {
		t.Fatalf("the change answers %+v", changedTo)
	}
	// Their own words went only because it sent that text, and it is told so.
	replaced := r.calls("Say it better", called{"draft_report", map[string]any{"report_uuid": uuid, "texts": map[string]any{"total": map[string]any{"message": "The rooms used 4,500 kWh"}}}})
	if !strings.Contains(asText(t, replaced.Data["replaced_words_of_the_person"]), "We did well") {
		t.Errorf("replacing them answers %+v", replaced)
	}
	if whole := changed(t, r.latest().Changes["changes"]); whole != `changed words total ("message"), changed words days ("explanation")` {
		t.Errorf("the person is told that %s", whole)
	}
	// It is not saved in the reply that drafted it, nor by anyone's word but theirs.
	early := r.calls("Save it", called{"draft_report", map[string]any{"report_uuid": uuid, "texts": map[string]any{"days": map[string]any{"body": "They used 4,500 kWh in all."}}}}, called{"decide_report", map[string]any{"report_uuid": uuid, "decision": "save"}})
	if early.Error.Code != "conflict" {
		t.Errorf("saving what they have not seen answers %+v", early)
	}
	done := r.calls("Save it", called{"decide_report", map[string]any{"report_uuid": uuid, "decision": "save"}})
	if done.failed || done.Data["saved"] != true || object(t, done.Data["report"])["revision"] != revision.(float64)+1 {
		t.Fatalf("saving answers %+v", done)
	}
	opened := r.opened(r.asha, report, draft)
	if !strings.Contains(asText(t, opened["texts"]), "They used 4,500 kWh in all.") || r.latest().Status != "applied" {
		t.Errorf("it is saved as %v", opened["texts"])
	}

	// Changed by the person meanwhile, the draft is not saved.
	revision = revision.(float64) + 1
	r.calls("Another", called{"draft_report", change(map[string]any{"texts": map[string]any{"days": map[string]any{"body": "Another."}}})})
	waits := r.latest()
	exec(t, r.client, `update public.reports set revision = revision + 1 where uuid = ?::uuid`, uuid)
	res := r.decides(waits, "approve")
	answers(t, res, http.StatusConflict)
	if !strings.Contains(res.Body, "This report changed after the draft was made") || r.latest().Status != "superseded" {
		t.Errorf("it answers %s and is %s", res.Body, r.latest().Status)
	}
	// Discarded, nothing is saved; a report that is gone is said to be.
	revision = revision.(float64) + 1
	r.calls("Another", called{"draft_report", change(map[string]any{"texts": map[string]any{"days": map[string]any{"body": "Yet another."}}})})
	answers(t, r.decides(r.latest(), "reject"), http.StatusOK)
	r.send(r.asha, http.MethodDelete, r.at(report), nil, http.StatusNoContent)
	if gone := r.calls("Read it", called{"get_report", map[string]any{"report_uuid": uuid}}); gone.Error.Code != "not_found" {
		t.Errorf("a deleted one answers %+v", gone)
	}
	r.says("And now?", said{text: "It is gone. [guide:none]", in: 10, out: 5})
	if work, _ := json.Marshal(r.provider.added(0)["work"]); !strings.Contains(string(work), "a report that was deleted") {
		t.Errorf("it is told of %s", work)
	}
}

// With reading data off nothing that a reading went into reaches the provider (FR-019, SC-005).
func Test_assistant_drafts_reports_without_reading_data(t *testing.T) {
	r := reportTalk(t, false)
	report, draft := r.made(r.asha, nil)
	r.saves(r.asha, report, draft, func(body map[string]any) {
		body["texts"] = map[string]any{"total": map[string]any{"message": map[string]any{"text": "A secret of the author"}}}
	})
	r.alerted(coldRoomTwo, "The door stood open", "critical", "2026-11-20T10:00:00Z", nil, false)
	refused := r.asked(func(asked map[string]any) {
		asked["texts"] = map[string]any{"total": map[string]any{"message": "They used 77 kWh"}}
	})
	uuid := report["uuid"].(string)
	var sent []string
	keep := func(answer toolAnswer) toolAnswer {
		sent = append(sent, r.provider.raw...)

		return answer
	}
	if answer := keep(r.calls("November, for the plant manager", called{"draft_report", refused})); answer.Error.Code != "figures_nobody_gave" {
		t.Errorf("an invented number answers %+v", answer)
	}
	made := keep(r.calls("November, for the plant manager", called{"draft_report", r.asked(nil)}))
	if made.failed || made.Data["content"] != nil || made.Data["figures"] == nil || made.Data["draft_waits"] != true {
		t.Fatalf("it answers %+v", made)
	}
	keep(r.calls("What does it show?", called{"get_report", map[string]any{"report_uuid": reportOf(made)}}))
	read := keep(r.calls("And the other?", called{"get_report", map[string]any{"report_uuid": uuid}}, called{"list_reports", map[string]any{}}))
	if read.failed {
		t.Fatalf("listing answers %+v", read)
	}
	replaced := keep(r.calls("Change it", called{"draft_report", map[string]any{"report_uuid": uuid, "revision": object(t, answerOf(t, r.provider.results(1)[len(r.provider.results(1))-1]).Data["report"])["revision"],
		"texts": map[string]any{"total": map[string]any{"message": "A quiet month"}}}}))
	if replaced.failed || asText(t, replaced.Data["replaced_words_of_the_person_on"]) != `["total"]` {
		t.Errorf("replacing words answers %+v", replaced)
	}
	for _, request := range sent {
		for _, secret := range []string{"4500", "4,500", "4800", "A secret of the author", "The door stood open", "150 kWh", `covered_percent\":`, "3,000"} {
			if strings.Contains(request, secret) {
				t.Errorf("the provider was sent %q in %s", secret, request[max(0, strings.Index(request, secret)-300):min(len(request), strings.Index(request, secret)+100)])
			}
		}
	}
	// The person has every figure all the same.
	proposals, _ := r.kept()
	at := slices.IndexFunc(proposals, func(one keptReport) bool { return one.SubjectID == reportOf(made) })
	shown := r.preview(r.asha, object(t, proposals[at].Changes["document"])["calculation_uuid"], http.StatusOK)
	if firstFigure(t, shown, "total")["value"] != 4500.0 {
		t.Errorf("they see %v", firstFigure(t, shown, "total"))
	}
}

// What a reply read of a report is not said again once reading data is turned off (ADR-068).
func Test_assistant_forgets_a_reports_figures(t *testing.T) {
	r := reportTalk(t, true)
	r.drafts("November, for the plant manager", nil)
	if !strings.Contains(strings.Join(r.provider.raw, ""), "4500") {
		t.Fatal("it was given no figure")
	}
	exec(t, r.client, `update public.organizations set assistant_readings_enabled = false where slug = 'acme-manufacturing'`)
	r.says("Thank you", said{text: "You are welcome. [guide:none]", in: 10, out: 5})
	if strings.Contains(strings.Join(r.provider.raw, ""), "4500") {
		t.Error("the figure is sent again")
	}
}

func Test_v1_reports_preview(t *testing.T) {
	m := newMetering(t, nil)
	asking := november(m.definition(nil))
	asking["texts"] = map[string]any{"total": map[string]any{"message": map[string]any{"text": "They used 9,999 kWh", "by": "assistant"}}}
	first := m.send(m.asha, http.MethodPost, m.previews(), asking, http.StatusAccepted)["data"].(map[string]any)
	id := object(t, first["calculation"])["uuid"]
	shown := m.send(m.asha, http.MethodGet, m.previews()+"/"+id.(string), nil, http.StatusOK)["data"].(map[string]any)
	if firstFigure(t, shown, "total")["value"] != 4500.0 || remarked(shown, "blocks") != "unconfirmed_number" {
		t.Errorf("it shows %v, %v", firstFigure(t, shown, "total"), shown["blocks"])
	}
	// The same again is the same, and a change reads only what is new.
	m.reads()
	if again := m.send(m.asha, http.MethodPost, m.previews(), asking, http.StatusAccepted)["data"].(map[string]any); object(t, again["calculation"])["uuid"] != id {
		t.Error("the same report is calculated twice")
	}
	delete(asking, "texts")
	if other := m.send(m.asha, http.MethodPost, m.previews(), asking, http.StatusAccepted)["data"].(map[string]any); object(t, other["calculation"])["uuid"] == id {
		t.Error("another report is the same calculation")
	}
	m.reading()
	if got := value[int64](t, m.client, `select count(*) from public.reports`); got != 0 {
		t.Errorf("%d reports are saved", got)
	}
	// Refused as a save is, and closed to who may not make reports or see devices.
	m.refused(http.MethodPost, m.previews(), map[string]any{"definition": m.definition(func(d map[string]any) { d["pages"].([]any)[0].(map[string]any)["value"] = 1 }), "starts_on": "2026-11-01", "ends_on": "2026-11-30"}, "definition.pages.0.value")
	m.refused(http.MethodPost, m.previews(), map[string]any{"definition": m.definition(nil), "starts_on": "2026-11-02", "ends_on": "2026-11-30"}, "starts_on")
	m.send(m.vik, http.MethodPost, m.previews(), asking, http.StatusForbidden)
	m.vikMay("Report.create", "Report.manage")
	m.send(m.vik, http.MethodGet, m.previews()+"/"+id.(string), nil, http.StatusNotFound)
	m.send(m.asha, http.MethodGet, m.previews()+"/"+coldRoomOne, nil, http.StatusNotFound)
	m.send(m.asha, http.MethodGet, m.previews()+"/nonsense", nil, http.StatusNotFound)
	m.send(m.asha, http.MethodGet, strings.Replace(m.harbourPath, "/reports", "/report-previews", 1)+"/"+id.(string), nil, http.StatusNotFound)
	// The calculation of a draft is opened with its report only.
	report, draft := m.made(m.asha, nil)
	own := object(t, m.opened(m.asha, report, draft)["calculation"])["uuid"]
	m.send(m.asha, http.MethodGet, m.previews()+"/"+own.(string), nil, http.StatusNotFound)
}

// "Prepare November" in a conversation: a draft of the next period, saved when the person says so.
func Test_assistant_prepares_the_next_period(t *testing.T) {
	r := reportTalk(t, true)
	report, october := r.inOctober(nil)
	uuid := report["uuid"].(string)
	read := r.calls("What does it show?", called{"get_report", map[string]any{"report_uuid": uuid}})
	if next := object(t, read.Data["next_period"]); next["starts_on"] != "2026-11-01" {
		t.Fatalf("it is told of %v", read.Data["next_period"])
	}
	of := func(first, last string, more map[string]any) map[string]any {
		more["report_uuid"], more["revision"], more["period"] = uuid, report["revision"], inPeriod(first, last)

		return more
	}
	r.declines("Prepare October", of("2026-10-01", "2026-10-31", map[string]any{}), "period_exists", "")
	made := r.calls("Prepare November", called{"draft_report", of("2026-11-01", "2026-11-30", map[string]any{})})
	if made.failed || made.Data["draft_waits"] != true || changed(t, made.Data["changes"]) != "added period" || firstFigure(t, made.Data, "total")["value"] != 4500.0 {
		t.Fatalf("it answers %+v", made)
	}
	if n := value[int64](t, r.client, `select count(*) from public.report_editions`); n != 1 {
		t.Errorf("%d editions are saved before they say so", n)
	}
	kept := object(t, r.latest().Changes["document"])
	if kept["edition_uuid"] != nil || kept["report_uuid"] != uuid || !strings.Contains(asText(t, kept["texts"]), "Fit the curtain") || strings.Contains(asText(t, kept["texts"]), "A warm month") {
		t.Errorf("the draft is %v", kept)
	}
	// A further change goes onto it, with the period it has.
	next := r.calls("Say how much", called{"draft_report", map[string]any{"report_uuid": uuid, "texts": map[string]any{"total": map[string]any{"message": "The rooms used 4,500 kWh in November"}}}})
	if next.failed || changed(t, next.Data["changes"]) != `changed words total ("message")` {
		t.Fatalf("the change answers %+v", next)
	}
	if whole := changed(t, r.latest().Changes["changes"]); whole != `added period, changed words total ("message")` {
		t.Errorf("they are told that %s", whole)
	}
	done := r.calls("Save it", called{"decide_report", map[string]any{"report_uuid": uuid, "decision": "save"}})
	if done.failed || done.Data["saved"] != true {
		t.Fatalf("saving answers %+v", done)
	}
	after := object(t, r.send(r.asha, http.MethodGet, r.at(report), nil, http.StatusOK)["data"])
	editions := list(t, after["editions"])
	newest := object(t, editions[0])
	if len(editions) != 2 || newest["starts_on"] != "2026-11-01" || newest["state"] != "draft" || object(t, editions[1])["uuid"] != october["uuid"] {
		t.Fatalf("the editions are %v", editions)
	}
	opened := r.opened(r.asha, report, newest)
	if texts := asText(t, opened["texts"]); !strings.Contains(texts, "4,500 kWh in November") || !strings.Contains(texts, "Fit the curtain") || firstFigure(t, opened, "total")["value"] != 4500.0 {
		t.Errorf("November opens as %v", opened["texts"])
	}
}
