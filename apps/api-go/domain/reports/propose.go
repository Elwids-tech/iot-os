package reports

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/devices"
	"app/support/api"
	"app/support/figures"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// Reports drafted in a conversation (spec 046 US2, research R12). The portal's assistant says what
// to show and writes the words; the platform checks both as a save is checked, calculates every
// figure, and saves nothing before the person says so.
//
// The platform knows here what the person wrote, so it is stricter than with their own agent: a
// number that is neither a figure of the report nor the person's goes back once, and is then cut
// with its sentence (research R8). A target or a price must be the person's.

// AssistantOrigin is the origin of a version the portal's assistant drafted, and of what it set.
const AssistantOrigin = "assistant"

// NobodysFigures is the code of a draft refused once for numbers that nobody gave.
const NobodysFigures = "figures_nobody_gave"

// Proposal is a report as it was drafted. Nothing has saved it.
type Proposal struct {
	Definition *Definition `json:"definition"`
	Texts      Texts       `json:"texts,omitempty"`
	StartsOn   string      `json:"starts_on"`
	EndsOn     string      `json:"ends_on"`
	// Reasons say of each page why it is there.
	Reasons map[string]string `json:"reasons,omitempty"`
	// LeftOut is what the person asked for that no page shows.
	LeftOut []string `json:"left_out"`
	// Report, Edition and Revision are the saved draft that this changes, null for a new report.
	// A report without an edition is one whose next period this prepares.
	Report   *string `json:"report_uuid"`
	Edition  *string `json:"edition_uuid"`
	Revision int     `json:"revision"`
	// Calculation has its figures, for a day.
	Calculation string `json:"calculation_uuid"`
}

// Asked is what the assistant asks for.
type Asked struct {
	Arguments *php.Object
	// Waiting is the draft it changes, null for a new report or a saved one.
	Waiting *Proposal
	// Said is everything the person wrote in the conversation.
	Said []string
	// Reads is whether the assistant may read figures.
	Reads bool
	// Again is whether this reply was already told of numbers that nobody gave.
	Again bool
}

// Drafted is what came of it.
type Drafted struct {
	Proposal Proposal
	// Step is what differs from before this call, and Whole from what is saved.
	Step, Whole []Difference
	// Cut are the sentences left out for a number that nobody gave.
	Cut []Cut
	// Replaced are a person's own words that went.
	Replaced []Replaced
	Shown    *Previewed
}

// Cut is a sentence that was left out.
type Cut struct {
	PageID   string `json:"page_id"`
	Field    string `json:"field"`
	Sentence string `json:"sentence"`
}

func (p *Proposal) period() span {
	first, _ := dayOf(p.StartsOn)
	last, _ := dayOf(p.EndsOn)

	return span{first, last}
}

// prepares is whether the proposal is a new period of a saved report.
func (p *Proposal) prepares() bool { return p.Report != nil && p.Edition == nil }

// savedDraft is a saved draft as a proposal to change, with the calculation it shows. With a period
// it is the draft that preparing that period would make.
func savedDraft(ctx context.Context, in *access.Context, arguments *php.Object) (*Proposal, *string, *devices.AgentRefusal, error) {
	report, can, err := reportFor(ctx, in, strings.ToLower(rules.String(arguments.Values["report_uuid"])))
	switch {
	case err != nil:
		return nil, nil, nil, err
	case report == nil:
		return nil, nil, &devices.AgentRefusal{NotFound: true}, nil
	case !can.Edit:
		return nil, nil, &devices.AgentRefusal{Denied: true}, nil
	case report.Revision != int(rules.Whole(arguments.Values["revision"])):
		return nil, nil, refusal(http.StatusConflict, "outdated", "The report changed since you read it. Read it again with get_report, then make your change on what it says now."), nil
	}
	editions, err := db.Select[editionRow](ctx, selectEditions+` where e.report_id = ?`+latestFirst, report.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	if arguments.Values["period"] != nil {
		next, refused, err := preparedFor(report, editions, arguments)

		return next, nil, refused, err
	}
	named, refused := draftFor(editions, arguments)
	if refused != nil {
		return nil, nil, refused, nil
	}
	one := editions[slices.IndexFunc(editions, func(one editionRow) bool { return one.UUID == named })]
	if one.State != draft {
		return nil, nil, refusal(http.StatusConflict, "issued", "This edition is issued and does not change. The person can correct it in the portal."), nil
	}
	definition, err := report.definition()
	if err != nil {
		return nil, nil, nil, err
	}
	texts, err := one.texts()
	if err != nil {
		return nil, nil, nil, err
	}

	return &Proposal{Definition: definition, Texts: texts, StartsOn: one.StartsOn.Format(day), EndsOn: one.EndsOn.Format(day), Reasons: map[string]string{}, LeftOut: []string{},
		Report: &report.UUID, Edition: &one.UUID, Revision: report.Revision}, one.CalculationID, nil, nil
}

// preparedFor is a report as preparing the asked period makes it. Whether that is a period of the
// report is checked with what the report will show.
func preparedFor(report *reportRow, editions []editionRow, arguments *php.Object) (*Proposal, *devices.AgentRefusal, error) {
	first, hasFirst := dayOf(rules.String(at(arguments.Values["period"], "starts_on")))
	last, hasLast := dayOf(rules.String(at(arguments.Values["period"], "ends_on")))
	period := span{first, last}
	switch {
	case !hasFirst || !hasLast:
		return nil, invalidAt("period", "Name the period with starts_on and ends_on."), nil
	case arguments.Values["edition_uuid"] != nil:
		return nil, invalidAt("edition_uuid", "Leave this out with period, which makes a new draft."), nil
	case editionOver(editions, period) != nil:
		return nil, refusal(http.StatusConflict, "period_exists", "This report already has an edition for this period. Leave period out and name that edition with edition_uuid, or name another period."), nil
	}
	definition, err := report.definition()
	if err != nil {
		return nil, nil, err
	}
	texts, err := editionBefore(editions, period).carried(definition)
	if err != nil {
		return nil, nil, err
	}

	return &Proposal{Definition: definition, Texts: texts, StartsOn: first.Format(day), EndsOn: last.Format(day), Reasons: map[string]string{}, LeftOut: []string{},
		Report: &report.UUID, Revision: report.Revision}, nil, nil
}

// Draft drafts a new report, or a change to a saved draft or to the draft that waits.
func Draft(ctx context.Context, in *access.Context, asked *Asked) (*Drafted, *devices.AgentRefusal, error) {
	arguments := asked.Arguments
	if may, err := MayChange(ctx, in); err != nil || !may || !in.Can(authorization.DeviceView) {
		return nil, &devices.AgentRefusal{Denied: true}, err
	}
	if refused := unknownArguments(arguments, "report_uuid", "revision", "edition_uuid", "period", "definition", "texts", "reasons", "left_out"); refused != nil {
		return nil, refused, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{{"report_uuid", "nullable|uuid"}, {"revision", "nullable|integer|min:1"}, {"edition_uuid", "nullable|uuid"},
		{"period", "nullable|array"}, {"definition", "nullable|array"}, {"texts", "nullable|array"}, {"reasons", "nullable|array|max:20"}, {"reasons.*", "string|max:300"},
		{"left_out", "nullable|array|max:10"}, {"left_out.*", "required|string|max:300"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	before, saved, figuresOf := asked.Waiting, (*Proposal)(nil), (*string)(nil)
	switch {
	case before != nil && before.Report != nil || before == nil && arguments.Values["report_uuid"] != nil:
		look := arguments
		if before != nil && before.prepares() {
			look = ordered("report_uuid", *before.Report, "revision", php.Int(before.Revision), "period", ordered("starts_on", before.StartsOn, "ends_on", before.EndsOn))
			if arguments.Values["period"] != nil {
				look.Set("period", arguments.Values["period"])
			}
		} else if before != nil {
			if arguments.Values["period"] != nil {
				return nil, invalidAt("period", "A change of a saved draft waits, and it keeps its period. Another period can be prepared once the person has saved or discarded that change."), nil
			}
			look = ordered("report_uuid", *before.Report, "revision", php.Int(before.Revision), "edition_uuid", *before.Edition)
		} else if arguments.Values["revision"] == nil {
			return nil, invalidAt("revision", "Read the report with get_report first and give its revision."), nil
		}
		var (
			refused *devices.AgentRefusal
			err     error
		)
		if saved, figuresOf, refused, err = savedDraft(ctx, in, look); refused != nil || err != nil {
			return nil, refused, err
		}
		if before == nil {
			before = saved
		}
	case before == nil && !in.Can(authorization.ReportCreate):
		return nil, &devices.AgentRefusal{Denied: true}, nil
	case before == nil && arguments.Values["definition"] == nil:
		return nil, invalidAt("definition", "Say what the report shows."), nil
	case before == nil && arguments.Values["left_out"] == nil:
		return nil, invalidAt("left_out", "Give left_out: what of their request no page shows, or an empty list."), nil
	}
	fresh := before == nil
	if fresh {
		before = &Proposal{Definition: &Definition{}, Texts: Texts{}, Reasons: map[string]string{}, LeftOut: []string{}}
	}
	next := &Drafted{Proposal: Proposal{Report: before.Report, Edition: before.Edition, Revision: before.Revision}, Cut: []Cut{}}
	period, zone, refused, err := next.show(ctx, in, asked, before, fresh)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	if refused, err := next.say(ctx, in, asked, before, period); err != nil || refused != nil {
		return nil, refused, err
	}
	if refused, err := next.figures(ctx, in, asked, period, zone, figuresOf); err != nil || refused != nil {
		return nil, refused, err
	}
	next.Replaced = replacedIn(before.Texts, next.Proposal.Texts)
	next.Step = differences(before, &next.Proposal)
	next.Whole = next.Step
	if saved != nil {
		next.Whole = differences(saved, &next.Proposal)
	}
	if next.Proposal.prepares() {
		// The new period is a change by itself, also when nothing else is.
		prepared := Difference{Change: "added", What: "period"}
		next.Whole = append([]Difference{prepared}, slices.DeleteFunc(next.Whole, func(one Difference) bool { return one.What == "period" })...)
		if before == saved {
			next.Step = next.Whole
		}
	}

	return next, nil, nil
}

// show reads what the report shows, its period and the reasons of its pages.
func (d *Drafted) show(ctx context.Context, in *access.Context, asked *Asked, before *Proposal, fresh bool) (period span, zone string, refused *devices.AgentRefusal, err error) {
	arguments, document := asked.Arguments, asked.Arguments.Values["definition"]
	if document == nil {
		if document, err = decoded(before.Definition); err != nil {
			return period, "", nil, err
		}
	}
	known := before.Definition
	if fresh {
		known = nil
	}
	definition, answer, err := checked(ctx, in, document, known)
	if err != nil {
		return period, "", nil, err
	}
	if answer != nil {
		return period, "", refusedBy(answer), nil
	}
	if refused, err := claims(ctx, in, definition, known); err != nil || refused != nil {
		return period, "", refused, err
	}
	if fresh && definition.Audience == nil {
		return period, "", invalidAt("definition.audience", "Ask the person who the report is for, with two to four answers to choose from, and draft it when they have said."), nil
	}
	if refused := definition.given(document, asked.Said, before.Definition); refused != nil {
		return period, "", refused, nil
	}
	if zone, err = zoneOf(ctx, in.OrganizationID, definition); err != nil {
		return period, "", nil, err
	}
	switch sent, isObject := php.ObjectOf(arguments.Values["period"]); {
	case isObject:
		if period, answer = periodOf(ctx, sent, definition.Period.Unit, zone); answer != nil {
			return period, "", refusedBy(answer), nil
		}
	case fresh:
		return period, "", invalidAt("period", "Name the period of the first edition with starts_on and ends_on."), nil
	default:
		if period, answer = within(ctx, before.period(), definition.Period.Unit, zone); answer != nil {
			return period, "", refusedBy(answer), nil
		}
	}
	d.Proposal.Definition, d.Proposal.StartsOn, d.Proposal.EndsOn = definition, period.first.Format(day), period.last.Format(day)

	// A page of a saved report had its reason when it was made.
	d.Proposal.Reasons = map[string]string{}
	missing := []string{}
	reasons, _ := php.ObjectOf(arguments.Values["reasons"])
	for _, page := range definition.Pages {
		if page.Component == aboutPage {
			continue
		}
		reason := before.Reasons[page.ID]
		if reasons != nil && reasons.Values[page.ID] != nil {
			reason = strings.TrimSpace(rules.String(reasons.Values[page.ID]))
		}
		if reason != "" {
			d.Proposal.Reasons[page.ID] = reason
		} else if before.Definition.page(page.ID) == nil {
			missing = append(missing, page.ID)
		}
	}
	if len(missing) > 0 {
		return period, "", invalidAt("reasons", "Say in one sentence for each new page why these readers need it: "+strings.Join(missing, ", ")+"."), nil
	}
	d.Proposal.LeftOut = before.LeftOut
	if sent, isList := listIn(arguments.Values["left_out"]); isList {
		d.Proposal.LeftOut = []string{}
		for _, one := range sent {
			d.Proposal.LeftOut = append(d.Proposal.LeftOut, rules.String(one))
		}
	}

	return period, zone, nil, nil
}

// listIn is a list, however the arguments hold it.
func listIn(value php.Value) (php.List, bool) {
	if value == nil {
		return nil, false
	}
	fields, isArray := php.ObjectOf(value)
	if !isArray {
		return nil, false
	}
	items := php.List{}
	for _, key := range fields.Keys {
		items = append(items, fields.Values[key])
	}

	return items, true
}

// given marks what the assistant set, and refuses a target or a price that nobody gave. What it
// says the person gave is theirs when they wrote that number.
func (d *Definition) given(sent php.Value, said []string, before *Definition) *devices.AgentRefusal {
	d.setBy(AssistantOrigin, before)
	wrote := func(value float64) bool {
		for _, words := range said {
			for _, number := range figures.Values(words) {
				// "16 MWh" for 16,000 kWh, and "minus 18" for -18.
				for _, scale := range []float64{1, 1000, 0.001} {
					if math.Abs(math.Abs(number)*scale-math.Abs(value)) <= 1e-9*max(1, math.Abs(value)) {
						return true
					}
				}
			}
		}

		return false
	}
	measures, _ := listIn(at(sent, "measures"))
	invalid := refusal(http.StatusUnprocessableEntity, "not_given", "")
	fields := php.NewObject()
	for i := range d.Measures {
		measure, place := &d.Measures[i], "definition.measures."+strconv.Itoa(i)
		asked := php.Value(nil)
		if i < len(measures) {
			asked = measures[i]
		}
		if measure.Limit != nil && measure.Limit.SetBy == AssistantOrigin && at(asked, "limit", "set_by") == php.Value("person") && wrote(measure.Limit.Value) {
			measure.Limit.SetBy = "person"
		}
		if measure.Price != nil && measure.Price.SetBy == AssistantOrigin {
			if !wrote(measure.Price.Amount) {
				fields.Set(place+".price", php.List{"The person gave no such price."})
			}
			measure.Price.SetBy = ""
		}
	}
	for i := range d.Targets {
		target := &d.Targets[i]
		if target.SetBy != AssistantOrigin {
			continue
		}
		if target.Value != nil && !wrote(*target.Value) {
			fields.Set("definition.targets."+strconv.Itoa(i)+".value", php.List{"The person gave no such target."})
		}
		target.SetBy = ""
	}
	if len(fields.Keys) == 0 {
		return nil
	}
	invalid.Message = "Nothing was drafted. A target or a price is the person's to give: leave it out, or a target's value empty, and ask them for it."
	invalid.Details = fields

	return invalid
}

// say reads the words, over those that stay.
func (d *Drafted) say(ctx context.Context, in *access.Context, asked *Asked, before *Proposal, period span) (*devices.AgentRefusal, error) {
	kept := before.Texts.fit(d.Proposal.Definition, period)
	d.Proposal.Texts = kept
	if asked.Arguments.Values["texts"] == nil {
		return nil, nil
	}
	sent, err := kept.with(asked.Arguments.Values["texts"])
	if err != nil {
		return nil, err
	}
	texts, invalid := textsFrom(sent, d.Proposal.Definition, period, before.Texts)
	if !invalid.Any() {
		if err := listedHere(ctx, in.OrganizationID, d.Proposal.Definition, texts, before.Texts, invalid); err != nil {
			return nil, err
		}
	}
	if invalid.Any() {
		return refusedFor(invalid), nil
	}
	texts.setBy(AssistantOrigin, before.Texts)
	d.Proposal.Texts = texts

	return nil, nil
}

// figures asks for the figures and holds the words against them.
func (d *Drafted) figures(ctx context.Context, in *access.Context, asked *Asked, period span, zone string, before *string) (*devices.AgentRefusal, error) {
	p := &d.Proposal
	look := func() (*composer, error) {
		err := db.Transaction(ctx, func(ctx context.Context) (err error) {
			p.Calculation, err = preview(ctx, in, p.Definition, p.Texts, period, zone, before)

			return err
		})
		if err != nil {
			return nil, err
		}
		if asked.Reads {
			if err := whileReading(ctx, `c.id = ?::uuid`, p.Calculation); err != nil {
				return nil, err
			}
		}
		row, err := calculationOf(ctx, p.Calculation)
		if err != nil || row == nil {
			return nil, err
		}
		shown, c, err := row.shown(ctx, in)
		d.Shown = shown

		return c, err
	}
	if _, err := look(); err != nil {
		return nil, err
	}
	known := &figures.Known{Units: slices.Clone(figures.CommonUnits)}
	if asked.Reads && d.Shown != nil {
		known = d.Shown.Content.known()
	}
	theirs := &figures.Known{Units: known.Units}
	for _, words := range asked.Said {
		theirs.Numbers = append(theirs.Numbers, figures.Values(words)...)
		for _, one := range figures.In(words, theirs.Units, true) {
			if one.Seconds != nil {
				theirs.Seconds = append(theirs.Seconds, one.Seconds.Value)
			}
		}
	}
	// While figures are on their way, a number that is none of those there are is nobody's yet.
	waiting := asked.Reads && (d.Shown == nil || d.Shown.Calculation.Status != calculationReady)
	checked, cut, numbers := p.Texts.held(known, theirs, in.User.ID)
	if len(cut) == 0 {
		if !p.Texts.same(checked) {
			p.Texts = checked
			_, err := look()

			return nil, err
		}

		return nil, nil
	}
	if !asked.Again {
		told := "Nothing was drafted. These numbers are no figure of the report, and the person did not write them: " + strings.Join(numbers, ", ") +
			". Use the figures in content as they are written there, or write the sentence without a number."
		switch {
		case waiting:
			told = "Nothing was drafted. The figures are still being read, so nobody can say yet that these numbers are right: " + strings.Join(numbers, ", ") +
				". Leave those sentences out: the platform writes a message with the figures for every page."
		case !asked.Reads:
			told = "Nothing was drafted. You may not read figures here, and the person did not write these numbers: " + strings.Join(numbers, ", ") +
				". Leave those sentences out: the platform writes a message with the figures for every page."
		}
		refused := refusal(http.StatusUnprocessableEntity, NobodysFigures, told)
		refused.Details = ordered("numbers", listOfText(numbers))

		return refused, nil
	}
	p.Texts, d.Cut = checked, cut
	_, err := look()

	return nil, err
}

func listOfText(words []string) php.List {
	listed := php.List{}
	for _, one := range words {
		listed = append(listed, one)
	}

	return listed
}

func (t Texts) same(other Texts) bool {
	one, _ := json.Marshal(t)
	two, _ := json.Marshal(other)

	return string(one) == string(two)
}

// held are the texts without the assistant's sentences that have a number which is neither a figure
// of the report nor the person's, with those sentences and numbers. A number of the person's that
// is no figure is noted as theirs, so that it keeps no edition from being issued.
func (t Texts) held(known, theirs *figures.Known, person int64) (kept Texts, cut []Cut, numbers []string) {
	kept = Texts{}
	look := func(words string) (own, nobodys []string) {
		for _, one := range figures.In(words, known.Units, true) {
			switch {
			case known.Holds(one):
			case theirs.Holds(one):
				own = append(own, one.Text)
			default:
				nobodys = append(nobodys, one.Text)
			}
		}

		return own, nobodys
	}
	note := func(nobodys []string) {
		for _, one := range nobodys {
			if !slices.Contains(numbers, one) {
				numbers = append(numbers, one)
			}
		}
	}
	for id, page := range t {
		for _, one := range []struct {
			field string
			text  **Text
		}{{"message", &page.Message}, {"body", &page.Body}} {
			if *one.text == nil || (*one.text).By != AssistantOrigin {
				continue
			}
			text := **one.text
			var whole strings.Builder
			text.Unmatched = []Unmatched{}
			for _, sentence := range sentences(text.Text) {
				own, nobodys := look(sentence)
				if len(nobodys) > 0 {
					note(nobodys)
					cut = append(cut, Cut{id, one.field, strings.TrimSpace(sentence)})

					continue
				}
				whole.WriteString(sentence)
				for _, number := range own {
					if !slices.ContainsFunc(text.Unmatched, func(other Unmatched) bool { return other.Text == number }) {
						text.Unmatched = append(text.Unmatched, Unmatched{Text: number, ConfirmedBy: &person})
					}
				}
			}
			if text.Text = strings.TrimSpace(whole.String()); text.Text == "" {
				*one.text = nil
			} else {
				*one.text = &text
			}
		}
		if page.Decision != nil && page.DecisionBy == AssistantOrigin {
			if _, nobodys := look(*page.Decision); len(nobodys) > 0 {
				note(nobodys)
				cut = append(cut, Cut{id, "decision", *page.Decision})
				page.Decision, page.DecisionBy = nil, ""
			}
		}
		var actions []Action
		for _, action := range page.Actions {
			words := action.What
			if action.Note != nil {
				words += "\n" + *action.Note
			}
			if _, nobodys := look(words); action.SetBy == AssistantOrigin && len(nobodys) > 0 {
				note(nobodys)
				cut = append(cut, Cut{id, "actions", action.What})

				continue
			}
			actions = append(actions, action)
		}
		page.Actions = actions
		if !page.empty() {
			kept[id] = page
		}
	}

	return kept, cut, numbers
}

// sentences are the parts of a text that end with a stop, each with the space after it. A stop
// before a small letter or a digit ends none: "approx. 35 kWh".
func sentences(text string) []string {
	var found []string
	begins := 0
	for i, r := range text {
		if r != '.' && r != '!' && r != '?' && r != '…' && r != '\n' {
			continue
		}
		rest := strings.TrimLeft(text[i+utf8.RuneLen(r):], `"”')`)
		next := strings.TrimLeftFunc(rest, unicode.IsSpace)
		if first, _ := utf8.DecodeRuneInString(next); next == "" || r != '\n' && (len(next) == len(rest) || unicode.IsLower(first) || unicode.IsDigit(first)) {
			continue
		}
		if ends := len(text) - len(next); ends > begins {
			found = append(found, text[begins:ends])
			begins = ends
		}
	}
	if begins < len(text) {
		found = append(found, text[begins:])
	}

	return found
}

/* ------------------------------------------------------------- saving it */

// Saved is a report that a proposal became.
type Saved struct {
	Report, Edition, Title string
	Revision               int
	Created                bool
	// Prepared is whether it is a new period of a report that was there.
	Prepared bool
}

// ErrMoved is a proposal for a report that has changed since.
var errMovedOn = refusal(http.StatusConflict, "outdated", "This report changed after the draft was made, so the draft was not saved. Ask for the change again.")

// Save saves a proposal the person approved, in the caller's transaction: a new report that is
// private to them, or a new version of the one it changes.
func (p *Proposal) Save(ctx context.Context, in *access.Context) (*Saved, *devices.AgentRefusal, error) {
	document, err := decoded(p.Definition)
	if err != nil {
		return nil, nil, err
	}
	origin, report, one := AssistantOrigin, int64(0), int64(0)
	if p.Report == nil {
		if !in.Can(authorization.ReportCreate) || !in.Can(authorization.DeviceView) {
			return nil, &devices.AgentRefusal{Denied: true}, nil
		}
		definition, answer, err := checked(ctx, in, document, nil)
		if err != nil {
			return nil, nil, err
		}
		if answer != nil {
			return nil, refusedBy(answer), nil
		}
		zone, err := zoneOf(ctx, in.OrganizationID, definition)
		if err != nil {
			return nil, nil, err
		}
		report, one, err = create(ctx, in, definition, p.period(), zone, p.Texts, &origin)
		if answer := input.AnswerOf(err); answer != nil {
			return nil, refusedBy(answer), nil
		} else if err != nil {
			return nil, nil, err
		}
	} else {
		row, can, err := reportFor(ctx, in, *p.Report)
		switch {
		case err != nil:
			return nil, nil, err
		case row == nil:
			return nil, &devices.AgentRefusal{NotFound: true}, nil
		case !can.Edit:
			return nil, &devices.AgentRefusal{Denied: true}, nil
		}
		change := &change{revision: p.Revision, document: document, edition: p.Edition, fields: php.NewObject(), origin: &origin, ready: &p.Texts}
		if p.prepares() {
			change.edition, err = p.prepare(ctx, in, row.ID)
		}
		var saved *int64
		if err == nil {
			saved, err = save(ctx, in, row.ID, change)
		}
		if answer := input.AnswerOf(err); answer != nil {
			if answer.Status == http.StatusConflict {
				return nil, errMovedOn, nil
			}

			return nil, refusedBy(answer), nil
		} else if err != nil {
			return nil, nil, err
		}
		report, one = row.ID, *saved
	}
	made, err := db.SelectOne[Saved](ctx, `select r.uuid::text as report, e.uuid::text as edition, r.title, r.revision from public.reports r
		join public.report_editions e on e.report_id = r.id where r.id = ? and e.id = ?`, report, one)
	made.Created, made.Prepared = p.Report == nil, p.prepares()

	return &made, nil, err
}

// prepare makes the draft of the period the proposal is for, and is its uuid.
func (p *Proposal) prepare(ctx context.Context, in *access.Context, report int64) (*string, error) {
	held, err := lockedReport(ctx, report)
	if err != nil {
		return nil, err
	}
	if held.Revision != p.Revision {
		return nil, input.Refuse(api.Message(http.StatusConflict, stale))
	}
	held.definition = p.Definition
	origin := AssistantOrigin
	made, err := held.prepare(ctx, in, ordered("starts_on", p.StartsOn, "ends_on", p.EndsOn), &origin)
	if err != nil {
		return nil, err
	}
	one, err := edition(ctx, report, `e.id = ?`, made)
	if err != nil {
		return nil, err
	}

	return &one.UUID, nil
}

/* ------------------------------------------- what the assistant is told of it */

// Opened is a report as the assistant finds it by its uuid.
type Opened struct {
	ID          int64
	UUID, Title string
	Revision    int
	CanEdit     bool
}

// Openable is a report the person may open, or nil.
func Openable(ctx context.Context, in *access.Context, uuid string) (*Opened, error) {
	row, can, err := reportFor(ctx, in, uuid)
	if err != nil || row == nil {
		return nil, err
	}

	return &Opened{ID: row.ID, UUID: row.UUID, Title: row.Title, Revision: row.Revision, CanEdit: can.Edit}, nil
}

// ProposalOf reads a proposal as Document wrote it, or is nil.
func ProposalOf(kept php.Value) *Proposal {
	proposal := &Proposal{Texts: Texts{}, Reasons: map[string]string{}}
	if kept == nil || json.Unmarshal([]byte(php.EncodeFlags(kept, true, true)), proposal) != nil || proposal.Definition == nil {
		return nil
	}

	return proposal
}

// Document is the proposal as it is kept.
func (p *Proposal) Document() (php.Value, error) { return decoded(p) }

// Devices are the devices the report names.
func (p *Proposal) Devices() []string { return p.Definition.devices() }

// Kept is what the conversation keeps of a draft, for the person's card: what it does to the
// report, and the whole of it to save.
func (d *Drafted) Kept() (*php.Object, error) {
	p := &d.Proposal
	document, err := decoded(p)
	if err != nil {
		return nil, err
	}
	changes, err := decoded(d.Whole)
	if err != nil {
		return nil, err
	}
	cut, err := decoded(d.Cut)
	if err != nil {
		return nil, err
	}
	report := ordered("uuid", nil, "title", p.Definition.Title)
	if p.Report != nil {
		report.Set("uuid", *p.Report)
	}

	return ordered("report", report, "starts_on", p.StartsOn, "ends_on", p.EndsOn, "changes", changes, "left_out", listOfText(p.LeftOut), "sentences_left_out", cut,
		"document", document), nil
}

// NamesOnly takes everything a reading went into out of what `get_report` answers.
func NamesOnly(data *php.Object) {
	for _, key := range []string{"content", "to_do", "calculating", "figures_hidden", "portal_url", "pdf_url"} {
		data.Delete(key)
	}
	data.Set("figures", figuresWithheld)
}

const figuresWithheld = "The person sees every figure in the report. You are not given them, nor the words of its pages, because stored readings may not go to the AI provider here. The platform writes each page's message itself."

// namesOnly are the remarks that say nothing of a reading or of how much there was of it.
var namesOnly = []string{"open_question", "actions_not_confirmed", "limit_not_confirmed", "price_not_confirmed", "target_not_confirmed", "empty_page"}

// told adds the figures, the words and what is left to do to an answer, or only what is left to do
// while no reading may go to the provider.
func (s *Previewed) told(data *php.Object, page string, reads bool) (*devices.AgentRefusal, error) {
	toDo := php.List{}
	for _, remark := range slices.Concat(s.Blocks, s.Warnings) {
		if remark.Code == "calculating" || !reads && !slices.Contains(namesOnly, remark.Code) {
			continue
		}
		var at php.Value
		if remark.PageID != nil {
			at = *remark.PageID
		}
		toDo = append(toDo, ordered("code", remark.Code, "page_id", at, "message", remark.Message))
	}
	data.Set("to_do", toDo)
	if !reads {
		data.Set("figures", figuresWithheld)

		return nil, nil
	}
	data.Set("calculating", s.Calculation.Status == calculationQueued || s.Calculation.Status == calculationRunning)
	content := *s.Content
	if page != "" {
		at := slices.IndexFunc(content.Pages, func(one ContentPage) bool { return one.ID == page })
		if at < 0 {
			return invalidAt("page_id", "The report has no such page."), nil
		}
		content.Pages = content.Pages[at : at+1]
	}
	shown, err := content.within(page != "", mostCharacters-len(php.EncodeFlags(data, true, true)))
	if err != nil {
		return nil, err
	}
	data.Set("content", shown)

	return nil, nil
}

// Told is what the assistant is told of what it drafted.
func (d *Drafted) Told(reads bool) (*php.Object, error) {
	p := &d.Proposal
	data := ordered("starts_on", p.StartsOn, "ends_on", p.EndsOn)
	parts := []struct {
		name  string
		value any
		given bool
	}{{"changes", d.Step, true}, {"left_out", p.LeftOut, true}, {"sentences_left_out", d.Cut, len(d.Cut) > 0 && reads}}
	if reads {
		parts = append(parts, struct {
			name  string
			value any
			given bool
		}{"replaced_words_of_the_person", d.Replaced, len(d.Replaced) > 0})
	} else if len(d.Replaced) > 0 {
		pages := []string{}
		for _, one := range d.Replaced {
			if !slices.Contains(pages, one.PageID) {
				pages = append(pages, one.PageID)
			}
		}
		data.Set("replaced_words_of_the_person_on", listOfText(pages))
	}
	for _, one := range parts {
		if !one.given {
			continue
		}
		value, err := decoded(one.value)
		if err != nil {
			return nil, err
		}
		data.Set(one.name, value)
	}
	if chosen := p.Definition.limitsChosen(); len(chosen) > 0 {
		data.Set("limits_you_chose", chosen)
	}
	if d.Shown != nil {
		if _, err := d.Shown.told(data, "", reads); err != nil {
			return nil, err
		}
	}

	return data, nil
}

// limitsChosen are the limits the assistant chose and nobody confirmed.
func (d *Definition) limitsChosen() php.List {
	chosen := php.List{}
	for _, measure := range d.Measures {
		if measure.Limit != nil && measure.Limit.SetBy == AssistantOrigin {
			chosen = append(chosen, ordered("measure", measure.Name, "value", php.Float(measure.Limit.Value)))
		}
	}

	return chosen
}

// Told is a draft that waits, as the assistant reads it again.
func (p *Proposal) Told(ctx context.Context, in *access.Context, page string, reads bool) (*php.Object, *devices.AgentRefusal, error) {
	row, err := previewOf(ctx, in, p.Calculation)
	if err != nil {
		return nil, nil, err
	}
	if row == nil {
		// Its figures went after a day.
		zone, err := zoneOf(ctx, in.OrganizationID, p.Definition)
		if err != nil {
			return nil, nil, err
		}
		if err := db.Transaction(ctx, func(ctx context.Context) error {
			id, err := preview(ctx, in, p.Definition, p.Texts, p.period(), zone, nil)
			if err == nil {
				row, err = previewOf(ctx, in, id)
			}

			return err
		}); err != nil {
			return nil, nil, err
		}
	}
	if row != nil && reads {
		if err := whileReading(ctx, `c.id = ?::uuid`, row.ID); err != nil {
			return nil, nil, err
		}
		if row, err = previewOf(ctx, in, row.ID); err != nil {
			return nil, nil, err
		}
	}
	if row == nil {
		return nil, nil, errors.New("the figures of a draft are gone again")
	}
	shown, _, err := row.shown(ctx, in)
	if err != nil {
		return nil, nil, err
	}
	definition, err := decoded(p.Definition)
	if err != nil {
		return nil, nil, err
	}
	reasons, err := decoded(p.Reasons)
	if err != nil {
		return nil, nil, err
	}
	data := ordered("starts_on", p.StartsOn, "ends_on", p.EndsOn, "definition", definition, "reasons", reasons, "left_out", listOfText(p.LeftOut))
	refused, err := shown.told(data, page, reads)

	return data, refused, err
}
