package reports

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/domain/authorization"
	"app/domain/branding"
	"app/domain/devices"
	"app/support/api"
	"app/support/figures"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// OpenEdition is an edition opened: what the list says of it, its texts, and for a draft its
// figures as far as they are read, with what keeps it from being issued.
type OpenEdition struct {
	Edition
	// Revision is the report's, which a save of the draft names.
	Revision int   `json:"revision"`
	Texts    Texts `json:"texts"`
	// Calculation is null before the figures were asked for.
	Calculation *ShownCalculation `json:"calculation"`
	Content     *Content          `json:"content"`
	// Blocks keep a draft from being issued, and Warnings are to be read first.
	Blocks   []Remark `json:"blocks"`
	Warnings []Remark `json:"warnings"`
	// ForReference are the last period's texts, for a draft of a new one.
	ForReference *Reference `json:"for_reference"`
	// FiguresHidden is for a person who may not see devices.
	FiguresHidden bool `json:"figures_hidden"`
}

// ShownCalculation is how far the figures of a draft are.
type ShownCalculation struct {
	UUID   string `json:"uuid"`
	Status string `json:"status"`
	// Done are the readings that are there, of all the report needs.
	Done       int     `json:"done"`
	Of         int     `json:"of"`
	FinishedAt *string `json:"finished_at"`
}

// Remark is a reason not to issue a draft, or a warning before it.
type Remark struct {
	Code    string  `json:"code"`
	PageID  *string `json:"page_id"`
	Message string  `json:"message"`
}

// opened is the edition as a person sees it.
func (e editionRow) opened(ctx context.Context, in *access.Context, report *reportRow) (*OpenEdition, error) {
	texts, err := e.texts()
	if err != nil {
		return nil, err
	}
	open := &OpenEdition{Edition: e.shown(), Revision: report.Revision, Texts: texts, Blocks: []Remark{}, Warnings: []Remark{}}
	if e.State != draft {
		open.Content, err = e.issuedContent(ctx)

		return open, err
	}
	if open.ForReference, err = e.reference(ctx, report); err != nil {
		return nil, err
	}
	if !in.Can(authorization.DeviceView) {
		open.FiguresHidden = true

		return open, nil
	}
	c, row, err := e.composer(ctx, in, report, date.Now(ctx))
	if err != nil {
		return nil, err
	}
	open.Content = c.compose()
	if row != nil {
		done, of := c.progress()
		open.Calculation = &ShownCalculation{UUID: row.ID, Status: row.Status, Done: done, Of: of, FinishedAt: api.TimeOrNull(row.FinishedAt)}
	}
	open.Blocks, open.Warnings, err = c.remarks(open.Content, row, date.Now(ctx))
	// With the numbers that match no figure, which remarks looked for.
	open.Texts = c.texts

	return open, err
}

// composer writes the draft from the report as it is now and the figures the draft has.
func (e editionRow) composer(ctx context.Context, in *access.Context, report *reportRow, now time.Time) (*composer, *calculationRow, error) {
	texts, err := e.texts()
	if err != nil {
		return nil, nil, err
	}
	definition, err := report.definition()
	if err != nil {
		return nil, nil, err
	}
	var row *calculationRow
	if e.CalculationID != nil {
		if row, err = calculationOf(ctx, *e.CalculationID); err != nil {
			return nil, nil, err
		}
	}
	c, err := composerFor(definition, texts, e.period(), e.Timezone, row, now)
	if err != nil {
		return nil, nil, err
	}

	if err := c.aboutOrganization(ctx, in.OrganizationID); err != nil {
		return nil, nil, err
	}
	if err := c.nameGone(ctx, report.ID); err != nil {
		return nil, nil, err
	}

	return c, row, c.useEarlier(ctx, report.ID)
}

// aboutOrganization reads the names a document has beside its figures.
func (c *composer) aboutOrganization(ctx context.Context, organization int64) error {
	name, err := db.SelectOne[string](ctx, `select name from public.organizations where id = ?`, organization)
	if err != nil {
		return err
	}
	logo, err := branding.LogoOf(ctx, organization)
	if err != nil {
		return err
	}
	c.organization, c.logo = name, logo != nil
	named, err := db.Select[struct{ UUID, Name string }](ctx, `select uuid::text as uuid, name from public.devices where organization_id = ? and uuid = any(?::uuid[])`,
		organization, c.definition.devices())
	if err != nil {
		return err
	}
	c.names = map[string]string{}
	for _, one := range named {
		c.names[one.UUID] = one.Name
	}

	return nil
}

// openQuestion is a question an AI left for the author.
var openQuestion = regexp.MustCompile(`\[\[[^\[\]]*\]\]`)

// remarks are what keeps the draft from being issued, and what its author should read first
// (data-model.md, "States of an edition").
func (c *composer) remarks(content *Content, row *calculationRow, now time.Time) (blocks, warnings []Remark, err error) {
	blocks, warnings = []Remark{}, []Remark{}
	block := func(code string, page *string, message string) {
		one := Remark{code, page, message}
		if !slices.ContainsFunc(blocks, func(other Remark) bool { return other.Code == code && other.Message == message }) {
			blocks = append(blocks, one)
		}
	}
	warn := func(code string, page *string, message string) {
		warnings = append(warnings, Remark{code, page, message})
	}

	c.texts = c.texts.matched(content, c.complete())
	known := sync.OnceValue(content.known)
	switch {
	case row != nil && row.active():
		block("calculating", nil, "The figures are still being read.")
	case row != nil && row.Status == calculationFailed:
		message := "The figures could not be read. Refresh them to try again."
		if row.Error != nil {
			message = *row.Error
		}
		block("figure_problem", nil, message)
	case row == nil || !c.complete():
		block("figures_changed", nil, "The figures are older than the report. Refresh them.")
	}
	for i := range content.Pages {
		page := &content.Pages[i]
		for _, problem := range page.problems() {
			switch problem.Code {
			case problemNoReadings, problemCalculating:
			case devices.ProblemDeviceGone:
				// A figure says it of its first device; the author has to know them all.
				for _, message := range c.gone() {
					block("device_gone", &page.ID, message)
				}
			default:
				block("figure_problem", &page.ID, problem.Message)
			}
		}
		texts := c.texts[page.ID]
		if texts.asks() {
			block("open_question", &page.ID, "Answer or remove the question on page "+strconv.Itoa(i+1)+".")
		}
		for _, number := range texts.unconfirmed() {
			block("unconfirmed_number", &page.ID, "Page "+strconv.Itoa(i+1)+" says “"+number+"”, which is no figure of this report. Confirm it or change the text.")
		}
		if c.complete() {
			for _, number := range texts.nobodys(known()) {
				block("unconfirmed_number", &page.ID, "An action or the decision on page "+strconv.Itoa(i+1)+" says “"+number+"”, which is no figure of this report. Confirm it or change it.")
			}
		}
		if chosen := texts.chosen(); chosen != "" {
			warn("actions_not_confirmed", &page.ID, "An AI wrote "+chosen+" on page "+strconv.Itoa(i+1)+". Confirm it or change it.")
		}
		if page.empty() {
			warn("empty_page", &page.ID, "Page "+strconv.Itoa(i+1)+" has nothing on it and is left out.")
		}
	}

	unprintable, err := content.unprintable()
	if err != nil {
		return nil, nil, err
	}
	for _, found := range unprintable {
		words := make([]string, min(len(found.words), 5))
		for i := range words {
			words[i] = "“" + found.words[i] + "”"
		}
		block("not_printable", found.page, "The PDF cannot print "+listedWords(words)+". It has Latin, Greek and Cyrillic letters.")
	}

	if c.at.open() {
		// Midnight of the last day counts as its end, so the day itself is not over before it.
		left := int(c.at.to.Sub(now).Hours()/24) + 1
		if now.Before(c.at.to) {
			warn("period_open", nil, content.Period.Label+" ends in "+counted(left, "day")+".")
		} else {
			warn("period_open", nil, "The figures stop before the end of "+content.Period.Label+". Refresh them.")
		}
	}
	if row != nil && row.FinishedAt != nil && now.Sub(*row.FinishedAt) > 24*time.Hour {
		warn("old_figures", nil, "The figures are from "+row.FinishedAt.In(c.at.zone).Format("2 January 2006, 15:04")+".")
	}
	for _, measure := range c.doubted {
		warn("limit_not_confirmed", nil, "The limit of "+measure.Name+" was chosen by an AI. Confirm it or change it.")
	}
	for _, measure := range c.definition.Measures {
		if measure.Price != nil && measure.Price.SetBy != "" {
			warn("price_not_confirmed", nil, "The price of "+measure.Name+" was set by an AI. Confirm it or change it.")
		}
	}
	doubted, said := map[string]bool{}, map[string]bool{}
	for _, target := range c.definition.Targets {
		if measure := c.definition.measure(target.Measure); target.SetBy != "" && measure != nil && !doubted[measure.ID] {
			doubted[measure.ID] = true
			warn("target_not_confirmed", nil, "A target of "+measure.Name+" was set by an AI. Confirm it or change it.")
		}
	}
	for _, target := range c.definition.Targets {
		measure := c.definition.measure(target.Measure)
		if measure == nil || said[measure.ID] || !target.forAnother(c.definition.Period.Unit, c.at.period.days()) {
			continue
		}
		said[measure.ID] = true
		warn("target_for_other_period", nil, "The targets of "+measure.Name+" are for "+lengthOf(target.For, target.ForDays)+". Set them for "+lengthOf(c.definition.Period.Unit, c.at.period.days())+".")
	}

	return blocks, warnings, nil
}

// gone says of each device or reading the organization no longer has what the author can do.
func (c *composer) gone() []string {
	var said []string
	for _, q := range c.asked {
		answer := c.answers[q.Key()]
		if answer == nil || answer.Problem == nil || answer.Problem.Code != devices.ProblemDeviceGone {
			continue
		}
		message := answer.Problem.Message + " Choose another reading for it, or take it out of the report."
		if answer.Device == "" {
			name := c.names[q.Device]
			if name == "" {
				name = "A device of this report"
			}
			message = name + " is no longer in the organization. Choose another device for it, or take it out of the report."
		}
		if !slices.Contains(said, message) {
			said = append(said, message)
		}
	}

	return said
}

// problems are why figures of the page are missing.
func (p *ContentPage) problems() []*Problem {
	var found []*Problem
	add := func(problem *Problem) {
		if problem != nil {
			found = append(found, problem)
		}
	}
	for _, figure := range p.Figures {
		add(figure.Problem)
	}
	if p.Comparison != nil {
		for _, row := range p.Comparison.Rows {
			for _, cell := range row.Cells {
				if cell != nil {
					add(cell.Problem)
				}
			}
		}
	}
	if p.Trend != nil {
		add(p.Trend.Problem)
	}
	if p.Times != nil {
		for _, row := range p.Times.Rows {
			add(row.Problem)
		}
	}

	return found
}

// empty is whether the page has nothing to show. A day without alerts is a result.
func (p *ContentPage) empty() bool {
	switch p.Component {
	case textPage:
		return p.Body == nil && p.Message == nil
	case actionsPage:
		return len(p.Actions) == 0 && p.Decision == nil && p.Body == nil
	}

	return false
}

// asks is whether a text still holds a question for its author.
func (t PageTexts) asks() bool {
	words := []string{}
	for _, text := range []*Text{t.Message, t.Body} {
		if text != nil {
			words = append(words, text.Text)
		}
	}
	if t.Decision != nil {
		words = append(words, *t.Decision)
	}
	for _, action := range t.Actions {
		words = append(words, action.What)
		if action.Note != nil {
			words = append(words, *action.Note)
		}
	}

	return slices.ContainsFunc(words, openQuestion.MatchString)
}

// unconfirmed are the numbers of an agent's text that are no figure and that nobody confirmed.
func (t PageTexts) unconfirmed() []string {
	var found []string
	for _, text := range []*Text{t.Message, t.Body} {
		if text == nil {
			continue
		}
		for _, number := range text.Unmatched {
			if number.ConfirmedBy == nil && !slices.Contains(found, number.Text) {
				found = append(found, number.Text)
			}
		}
	}

	return found
}

// chosen says what an AI wrote of the actions and the decision that no person has confirmed.
func (t PageTexts) chosen() string {
	actions := 0
	for _, action := range t.Actions {
		if action.SetBy != "" {
			actions++
		}
	}
	switch {
	case actions > 0 && t.DecisionBy != "":
		return counted(actions, "action") + " and the decision"
	case actions > 0:
		return counted(actions, "action")
	case t.DecisionBy != "":
		return "the decision"
	}

	return ""
}

// nobodys are the numbers in an own agent's actions and decision that are no figure, while no
// person has confirmed them. The assistant's are held against the figures before it drafts them.
func (t PageTexts) nobodys(known *figures.Known) []string {
	var found []string
	look := func(by setBy, words string) {
		if by != AgentOrigin {
			return
		}
		for _, one := range figures.In(words, known.Units, true) {
			if !known.Holds(one) && !slices.Contains(found, one.Text) {
				found = append(found, one.Text)
			}
		}
	}
	for _, action := range t.Actions {
		look(action.SetBy, action.What)
		if action.Note != nil {
			look(action.SetBy, *action.Note)
		}
	}
	if t.Decision != nil {
		look(t.DecisionBy, *t.Decision)
	}

	return found
}

// draftToChange is the path's draft, for somebody who may change it.
func draftToChange(r *web.Request) (*access.Context, *reportRow, *editionRow, *web.Response) {
	in, report, can, refused := opened(r)
	if refused != nil {
		return nil, nil, nil, refused
	}
	found, err := editionOf(r, report, can)
	switch {
	case err != nil:
		return nil, nil, nil, web.Fail(err)
	case found == nil:
		return nil, nil, nil, api.Message(http.StatusNotFound, "")
	case !can.Edit:
		return nil, nil, nil, api.Message(http.StatusForbidden, "")
	case found.State != draft:
		return nil, nil, nil, api.Message(http.StatusConflict, alreadyIssued)
	}

	return in, report, found, nil
}

// Recalculate answers POST …/reports/{report}/editions/{edition}/calculation: every figure of the
// draft is read again.
func Recalculate(r *web.Request) *web.Response {
	in, report, found, refused := draftToChange(r)
	if refused != nil {
		return refused
	}
	if refused := access.Authorize(r.Context(), authorization.DeviceView); refused != nil {
		return refused
	}
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		// The report is locked as for a save, which may start a calculation too.
		locked, err := db.Select[string](ctx, `select definition::text from public.reports where id = ? for update`, report.ID)
		if err != nil {
			return err
		}
		if len(locked) == 0 {
			return input.Refuse(api.Message(http.StatusNotFound, ""))
		}
		definition := &Definition{}
		if err := json.Unmarshal([]byte(locked[0]), definition); err != nil {
			return err
		}

		return calculate(ctx, in, definition, found.ID, true)
	})

	return answered(r.Context(), in, report.ID, &found.ID, err, http.StatusAccepted)
}

// WriteMessages answers POST …/reports/{report}/editions/{edition}/messages: the platform writes
// the message and the text of some pages. What stood there is in the report's versions.
func WriteMessages(r *web.Request) *web.Response {
	in, report, found, refused := draftToChange(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"page_ids", "required|array|min:1|max:20"}, {"page_ids.*", "required|string"}}); invalid.Any() {
		return invalid.Response()
	}
	definition, err := report.definition()
	if err != nil {
		return web.Fail(err)
	}
	pages, invalid := []string{}, &api.Invalid{}
	listed, _ := php.ObjectOf(fields.Values["page_ids"])
	for i, key := range listed.Keys {
		id := rules.String(listed.Values[key])
		if definition.page(id) == nil {
			invalid.Add("page_ids."+strconv.Itoa(i), "The report has no such page.")
		}
		pages = append(pages, id)
	}
	if invalid.Any() {
		return invalid.Response()
	}
	err = db.Transaction(r.Context(), func(ctx context.Context) error { return writeMessages(ctx, in, report, found.ID, pages) })

	return answered(r.Context(), in, report.ID, &found.ID, err, http.StatusOK)
}

// writeMessages takes the texts of the pages away, so that they show the platform's, as a save.
func writeMessages(ctx context.Context, in *access.Context, report *reportRow, draftID int64, pages []string) error {
	if _, err := db.Exec(ctx, `select id from public.reports where id = ? for update`, report.ID); err != nil {
		return err
	}
	now, err := edition(ctx, report.ID, `e.id = ? and e.state = 'draft'`, draftID)
	if err != nil {
		return err
	}
	if now == nil {
		return input.Refuse(api.Message(http.StatusNotFound, ""))
	}
	texts, err := now.texts()
	if err != nil {
		return err
	}
	changed := false
	for _, id := range pages {
		one := texts[id]
		changed = changed || one.Message != nil || one.Body != nil
		one.Message, one.Body = nil, nil
		if texts[id] = one; one.empty() {
			delete(texts, id)
		}
	}
	if !changed {
		return nil
	}
	written, err := json.Marshal(texts)
	if err != nil {
		return err
	}
	at := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.report_editions set texts = ?::jsonb, updated_at = ? where id = ?`, string(written), at, draftID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `update public.reports set revision = revision + 1, updated_by = ?, updated_at = ? where id = ?`, in.User.ID, at, report.ID); err != nil {
		return err
	}
	isNew, err := keep(ctx, in, report.ID, &draftID, nil, true, at)
	if err != nil || !isNew {
		return err
	}

	return audit.Record(ctx, entry("report.updated", in, report.ID, report.UUID, report.Title, detailsOf(now.period(), now.Version, nil)))
}
