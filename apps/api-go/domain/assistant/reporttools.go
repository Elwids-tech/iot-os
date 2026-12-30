package assistant

import (
	"context"
	_ "embed"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/agents"
	"app/domain/authorization"
	"app/domain/devices"
	"app/domain/reports"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// Management reports drafted in the conversation (spec 046 US2, research R12). They work as
// drafted dashboards do (ADR-069): the model says what each page shows, the platform checks it as
// a save is checked and calculates the figures, and the person saves or discards the draft. The
// draft is the pending proposal of its report's subject.
//
// The tools are given only to a person who may make reports, in a portal that can show a draft.
// Their own agents have list_reports, get_report and save_report instead.

const (
	listReportsTool  = "list_reports"
	getReportTool    = "get_report"
	draftReportTool  = "draft_report"
	decideReportTool = "decide_report"
	// reportSection is a draft of a report to save.
	reportSection = "report_change"
)

//go:embed reports_prompt.txt
var reportsPrompt string

const (
	listReportsText = "List the management reports the person may open, the ones changed last first: title, author, may_edit and its editions, one for each period, a draft or issued. For questions about readings use the measuring tools: a report is what people made for their managers."
	getReportText   = "Read one management report, or a draft of this conversation, by its uuid: what it shows (definition), its revision, and one edition with its words and figures. When a draft of this conversation waits, it is that one. content is all you need to talk about the report: take figures from it as they are written. Read it before you change it."
	draftReportText = `Draft a new management report, or a change to one or to a draft. Nothing is saved: the person sees the pages with their figures, and saves or discards them. A further change goes onto the draft that waits.
New: give definition, period, reasons and left_out. Change: give report_uuid (of the report or the draft) and only what changes: the whole definition with your change, texts, or both. For a saved report give the revision you read; a draft that waits needs none. What you leave out stays. Another period of a saved report, such as next month: give report_uuid, revision and period.
It answers with what changed, the calculated figures in content and what is left to do.`
	decideReportText = "Save or discard a report draft of this conversation, only when the person's latest message tells you to, such as \"save it\" or \"discard that\". It must be a draft they have seen, from an earlier answer."
	reportMovedOn    = "This report changed after the draft was made, so the draft was not saved. Ask for the change again."
	reportLimitText  = "person when the person wrote this limit in the conversation. Leave out when you chose it: it is then marked until they confirm it."
	reportReasonText = "By page id: one sentence for each new page, why these readers need it, in the person's language."
	reportLeftText   = "Each part of what the person asked for that no page shows, and cost or figures left out for readers outside the organization, in their language. Required for a new one: an empty list when nothing is left out. For a change give it only when it differs, as the whole list."
)

// withReports adds what the assistant can do with reports: all of it for somebody who may change
// one, and reading them for somebody who may only open reports. Both only when the portal the message
// came from shows reports.
func (a *workspaceReply) withReports(ctx context.Context, in *access.Context, agent *workspaceAgent) error {
	may, err := reports.MayChange(ctx, in)
	if err != nil {
		return err
	}
	switch shown := slices.Contains(values(lookup(decoded(a.run.PageContext), "can_show")), php.Value("reports")); {
	case !shown || !may && !in.Can(authorization.ReportView):
	case may && in.Can(authorization.DeviceView):
		agent.Tools = append(agent.Tools, reportToolsOf(a)...)
		agent.Instructions = andAlso(agent.Instructions, reportsPrompt)
	default:
		agent.Tools = append(agent.Tools, reportToolsOf(a)[:2]...)
		agent.Instructions = andAlso(agent.Instructions, readReportsPrompt)
	}

	return nil
}

const readReportsPrompt = "Management reports. A report is what a manager presents to the people above them, issued as a fixed edition for one period. This person may read the reports shared with them and change none: find one with list_reports, read it with get_report, and take its figures as they are written. When they want a report made or changed, say that its author can do it, or somebody who manages roles can let them."

// reportFields are the parts of an agent's save_report that a draft takes too, each its own copy.
func reportFields() *php.Object {
	_, schema := agents.ToolSchema("save_report")
	copied, _ := php.Decode([]byte(php.EncodeFlags(schema.Values["properties"], true, true)))
	fields, _ := copied.(*php.Object)
	limit, _ := lookup(fields, "definition", "properties", "measures", "items", "properties", "limit", "properties").(*php.Object)
	limit.Set("set_by", described(reportLimitText, "enum", enumerated("person", reports.AssistantOrigin), "type", "string"))

	return fields
}

func reportToolsOf(a *workspaceReply) []tool {
	uuid := func(description string) *php.Object {
		return described(description, "type", "string", "format", "uuid")
	}
	fields := reportFields()

	return []tool{
		{Name: listReportsTool, Description: listReportsText, Required: php.List{},
			Properties: object("search", described("Part of the title or of the author's name.", "type", "string"), "limit", object("type", "integer", "minimum", 1, "maximum", 50)),
			Handle: a.onReports(listReportsTool, func(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
				return reports.AgentList(ctx, in, settings.From(ctx).Portal, arguments)
			})},
		{Name: getReportTool, Description: getReportText, Required: php.List{"report_uuid"},
			Properties: object("report_uuid", uuid("The report or the draft."), "edition_uuid", uuid("Another edition than the newest draft."),
				"page_id", described("One page, with every point of its chart.", "type", "string")),
			Handle: a.onReports(getReportTool, a.getReport)},
		{Name: draftReportTool, Description: draftReportText, Required: php.List{},
			Properties: object(
				"report_uuid", uuid("The report or draft to change. Leave out for a new one."),
				"revision", described("The revision you read of a saved report.", "type", "integer"),
				"edition_uuid", fields.Values["edition_uuid"], "period", fields.Values["period"], "definition", fields.Values["definition"], "texts", fields.Values["texts"],
				"reasons", object("description", reportReasonText, "type", "object", "additionalProperties", object("type", "string")),
				"left_out", described(reportLeftText, "type", "array", "maxItems", 10, "items", object("type", "string"))),
			Handle: a.onReports(draftReportTool, a.draftReport)},
		{Name: decideReportTool, Description: decideReportText, Required: php.List{"report_uuid", "decision"},
			Properties: object("report_uuid", uuid("The draft, or the report it changes."), "decision", object("enum", enumerated("save", "discard"), "type", "string")),
			Handle:     a.onReports(decideReportTool, a.decideReport)},
	}
}

// onReports is a report tool's handler. Whether figures may go to the provider is asked at each
// call, and a call that gave some is kept as one that did.
func (a *workspaceReply) onReports(name string, run reads) func(context.Context, php.Value) (string, error) {
	return func(ctx context.Context, given php.Value) (string, error) {
		on, err := readingsOn(ctx, a.conversation.OrganizationID)
		if err != nil {
			return "", a.reported(ctx, name, err)
		}
		a.reads = on
		answer, err := a.onDashboards(name, func(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
			result, refused, err := run(ctx, in, arguments)
			if err == nil && refused == nil && on && result.Data.Values["content"] != nil {
				err = a.used(ctx, name, arguments, result)
			}

			return result, refused, err
		})(ctx, given)

		return strings.Replace(answer, "The dashboard is too large", "The report is too large", 1), err
	}
}

/* --------------------------------------------------- what a change starts from */

// reportBasis is what a change of a report is made on.
type reportBasis struct {
	// saved is the report as it is saved, or nil for a draft of a new one.
	saved *reports.Opened
	// about is the subject its draft belongs to, or nil when none waits.
	about *conversation
	// waiting is that draft, or nil.
	waiting *reports.Proposal
	// dropped is whether the person discarded it: drafting it as it was brings it back.
	dropped bool
}

func (b *reportBasis) uuidKnown() bool { return b.saved != nil || b.about != nil }

func (b *reportBasis) uuid() string {
	if b.saved != nil {
		return b.saved.UUID
	}

	return b.about.SubjectID
}

func (k *keptDraft) report() *reports.Proposal {
	return reports.ProposalOf(lookup(decoded(k.Changes), "document"))
}

// reportBasisOf is the report or draft a tool names, once the person may open it.
func (a *workspaceReply) reportBasisOf(ctx context.Context, in *access.Context, named string) (*reportBasis, *devices.AgentRefusal, error) {
	views, err := throughEach(ctx, a.conversation.ID)
	if err != nil {
		return nil, nil, err
	}
	named = strings.ToLower(strings.TrimSpace(named))
	for i := range views {
		view := &views[i]
		if view.Scope != "report" || view.SubjectID != named {
			continue
		}
		if view.ReportUUID != nil {
			// It was saved since.
			named = *view.ReportUUID

			break
		}
		// One that was discarded can be taken up again.
		if kept, err := view.latestDraft(ctx, reportSection); err != nil || kept != nil && !view.HadTarget {
			if err != nil {
				return nil, nil, err
			}
			if waiting := kept.report(); waiting != nil {
				return &reportBasis{about: view, waiting: waiting, dropped: kept.Status != "pending"}, nil, nil
			}
		}

		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}
	saved, err := reports.Openable(ctx, in, named)
	if err != nil {
		return nil, nil, err
	}
	if saved == nil {
		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}
	found := &reportBasis{saved: saved}
	for i := range views {
		view := &views[i]
		if view.Scope != "report" || view.ReportID == nil || *view.ReportID != saved.ID {
			continue
		}
		kept, err := view.latestDraft(ctx, reportSection)
		if err != nil {
			return nil, nil, err
		}
		if kept != nil && kept.Status == "pending" && kept.DraftRevision != nil && *kept.DraftRevision == int64(saved.Revision) {
			if found.waiting = kept.report(); found.waiting != nil {
				found.about = view
			}
		}
	}

	return found, nil, nil
}

// getReport is a report, or the draft of it that waits.
func (a *workspaceReply) getReport(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"report_uuid", "required|uuid"}, {"edition_uuid", "nullable|uuid"}, {"page_id", "nullable|string|max:32"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	found, refused, err := a.reportBasisOf(ctx, in, rules.String(arguments.Values["report_uuid"]))
	if err != nil || refused != nil {
		return nil, refused, err
	}
	other := strings.ToLower(rules.String(arguments.Values["edition_uuid"]))
	if found.waiting == nil || other != "" && (found.waiting.Edition == nil || *found.waiting.Edition != other) {
		arguments.Set("report_uuid", found.uuid())
		result, refused, err := reports.AgentGet(ctx, in, settings.From(ctx).Portal, arguments)
		if err != nil || refused != nil {
			return nil, refused, err
		}
		result.Data.Set("draft_waits", found.waiting != nil)
		if !a.reads {
			reports.NamesOnly(result.Data)
		}

		return result, nil, nil
	}
	data, refused, err := found.waiting.Told(ctx, in, rules.String(arguments.Values["page_id"]), a.reads)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	shown := object("report", found.named(found.waiting), "draft_waits", true)
	for _, key := range data.Keys {
		shown.Set(key, data.Values[key])
	}

	return &devices.AgentResult{Data: shown, Targets: found.waiting.Devices()}, nil, nil
}

// named is what the report goes by.
func (b *reportBasis) named(draft *reports.Proposal) *php.Object {
	named := object("uuid", b.uuid(), "title", draft.Definition.Title, "saved", b.saved != nil)
	if b.saved != nil {
		named.Set("revision", php.Int(b.saved.Revision))
	}

	return named
}

/* ---------------------------------------------------------------- drafting */

// personSaid is everything the person wrote in the conversation: the numbers they gave.
func (a *workspaceReply) personSaid(ctx context.Context) ([]string, error) {
	return db.Select[string](ctx, `select prompt from public.assistant_runs where conversation_id = ?::uuid and prompt is not null order by created_at, id`, a.conversation.ID)
}

// draftReport drafts a report, or a change to one, and keeps it for the person to decide.
func (a *workspaceReply) draftReport(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	found := &reportBasis{}
	if named := textIn(arguments, "report_uuid"); named != "" {
		if !api.IsUUID(named) {
			return nil, invalidArgument("report_uuid", "Give the uuid of the report or of the draft."), nil
		}
		var (
			refused *devices.AgentRefusal
			err     error
		)
		if found, refused, err = a.reportBasisOf(ctx, in, named); err != nil || refused != nil {
			return nil, refused, err
		}
		arguments.Set("report_uuid", found.uuid())
	}
	said, err := a.personSaid(ctx)
	if err != nil {
		return nil, nil, err
	}
	drafted, refused, err := reports.Draft(ctx, in, &reports.Asked{Arguments: arguments, Waiting: found.waiting, Said: said, Reads: a.reads, Again: a.toldNumbers})
	if err != nil {
		return nil, nil, err
	}
	if refused != nil {
		a.toldNumbers = a.toldNumbers || refused.Code == reports.NobodysFigures

		return nil, refused, nil
	}
	if found.uuidKnown() && !found.dropped && len(drafted.Step) == 0 {
		return nil, conflict("Nothing changes: it has all of this already. Read it with get_report to see what it shows."), nil
	}

	return a.proposeReport(ctx, found, drafted)
}

// proposeReport keeps the draft in place of the one that waited.
func (a *workspaceReply) proposeReport(ctx context.Context, found *reportBasis, drafted *reports.Drafted) (*devices.AgentResult, *devices.AgentRefusal, error) {
	changes, err := drafted.Kept()
	if err != nil {
		return nil, nil, err
	}
	// Changed back, there is nothing left to save.
	same := found.saved != nil && len(drafted.Whole) == 0
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockConversation(ctx, a.conversation.ID); err != nil {
			return err
		}
		if err := a.running(ctx); err != nil {
			return err
		}
		var err error
		if found.about, err = a.aboutReport(ctx, found.saved, found.about); err != nil {
			return err
		}
		if _, err = found.about.supersede(ctx, reportSection); err != nil {
			return err
		}
		status, revision := "pending", int64(0)
		if same {
			status = "superseded"
		}
		if found.saved != nil {
			revision = int64(found.saved.Revision)
		}
		id, err := found.about.keepProposal(ctx, &a.run.ID, drafted.Proposal.Definition.Title, keptProposal{section: reportSection, status: status, revision: revision, changes: changes})
		if err != nil {
			return err
		}

		return emit(ctx, a.conversation.ID, &a.run.ID, "proposal", object("proposal_id", id))
	})
	if refused, err := notSaved(err); refused != nil || err != nil {
		return nil, refused, err
	}
	told, err := drafted.Told(a.reads)
	if err != nil {
		return nil, nil, err
	}
	answer := object("saved", false, "draft_waits", !same, "report", found.named(&drafted.Proposal))
	if same {
		answer.Set("shown_beside_your_answer", "Nothing: the draft came to what is saved already, so there is nothing to save.")
	} else {
		answer.Set("shown_beside_your_answer", "The pages of the report with their figures, and Save and Discard.")
	}
	for _, key := range told.Keys {
		answer.Set(key, told.Values[key])
	}

	return &devices.AgentResult{Data: answer, Targets: drafted.Proposal.Devices()}, nil, nil
}

// aboutReport is the conversation through the subject for a report, made when it has none. A
// report that is not saved yet has the subject of its draft, or gets a new one.
func (a *workspaceReply) aboutReport(ctx context.Context, saved *reports.Opened, draft *conversation) (*conversation, error) {
	about := &conversation{ID: a.conversation.ID, OrganizationID: a.conversation.OrganizationID, UserID: a.conversation.UserID, Scope: "report"}
	views, err := throughEach(ctx, a.conversation.ID)
	if err != nil {
		return nil, err
	}
	known := slices.IndexFunc(views, func(view conversation) bool {
		if saved != nil {
			return view.Scope == "report" && view.ReportID != nil && *view.ReportID == saved.ID
		}

		return draft != nil && view.SubjectID == draft.SubjectID
	})
	if known >= 0 {
		about = &views[known]
		err = about.used(ctx)
	} else {
		if saved != nil {
			about.ReportID = &saved.ID
		}
		err = begin(ctx, about, false)
	}
	if err != nil {
		return nil, err
	}

	return about, a.conversation.used(ctx)
}

/* ------------------------------------------------------------ the decision */

// applyReport saves the draft the person approved. The caller holds the conversation's lock.
func applyReport(ctx context.Context, in *access.Context, c *conversation, proposal *proposalRow, run *string) (*php.Object, error) {
	if c.removed() {
		return nil, refuse(api.Message(http.StatusNotFound, "This report was deleted."))
	}
	draft := reports.ProposalOf(lookup(decoded(proposal.Changes), "document"))
	if draft == nil {
		return nil, refuse(api.Message(http.StatusConflict, "This draft can no longer be saved. Ask for it again."))
	}
	saved, refused, err := draft.Save(ctx, in)
	switch {
	case err != nil:
		return nil, err
	case refused == nil:
	case refused.Code == "outdated":
		return nil, errMoved
	case refused.Denied || refused.NotFound:
		return nil, refuse(api.Message(http.StatusForbidden, "You may no longer save this report."))
	default:
		return nil, refuse(api.Message(refused.Status, refusedWords(refused)))
	}
	if saved.Created {
		// The draft's subject is about the report from now on.
		if _, err := db.Exec(ctx, `update public.assistant_subjects set report_id = (select id from public.reports where uuid = ?::uuid), had_target = true, updated_at = ? where id = ?::uuid`,
			saved.Report, date.Now(ctx).UTC().Truncate(time.Second), c.SubjectID); err != nil {
			return nil, err
		}
	}
	if err := emit(ctx, c.ID, run, "report", object("uuid", saved.Report, "revision", php.Int(saved.Revision), "created", saved.Created)); err != nil {
		return nil, err
	}

	return object("report_uuid", saved.Report, "edition_uuid", saved.Edition, "name", saved.Title, "revision", php.Int(saved.Revision), "created", saved.Created, "prepared", saved.Prepared), nil
}

// refusedWords are the first thing that is wrong, for the person.
func refusedWords(refused *devices.AgentRefusal) string {
	if refused.Details != nil {
		for _, field := range refused.Details.Keys {
			if messages := values(refused.Details.Values[field]); len(messages) > 0 {
				return rules.String(messages[0])
			}
		}
	}

	return refused.Message
}

// decideReport saves or discards a draft because the person said so in the chat.
func (a *workspaceReply) decideReport(ctx context.Context, in *access.Context, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if invalid := rules.Validate(arguments, [][2]string{{"report_uuid", "required|uuid"}, {"decision", "required|in:save,discard"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	found, refused, err := a.reportBasisOf(ctx, in, rules.String(arguments.Values["report_uuid"]))
	if err != nil || refused != nil {
		return nil, refused, err
	}

	return a.settle(ctx, in, found.about, rules.String(arguments.Values["decision"]) == "save", settlement{
		section: reportSection,
		none:    "No draft of this report waits. What is saved stays as it is.",
		gone:    "This draft does not wait any more. Read it with get_report; draft it again if the person still wants it.",
		moved:   reportMovedOn,
		apply:   applyReport,
		saved: func(done *php.Object) *php.Object {
			return object("saved", true, "report", object("uuid", done.Values["report_uuid"], "title", done.Values["name"], "revision", done.Values["revision"]),
				"opens_for", "only this person, and those who manage every report")
		},
	})
}
