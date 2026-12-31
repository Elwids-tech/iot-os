package reports

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/audit"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The next period of a report, and corrections (US4). Both are drafts beside the issued editions,
// which stay as they are.

const (
	stillADraft    = "This edition is a draft. Change it as it is."
	correctionOpen = "A correction of this edition is already a draft."
)

// nextPeriod is the first period after the latest edition that the report has none for. The
// editions stand latest first.
func nextPeriod(editions []editionRow, unit string) span {
	next := editions[0].period().after(unit)
	for editionOver(editions, next) != nil {
		next = next.after(unit)
	}

	return next
}

// nextOf is the period that can be prepared, null while it has not begun.
func nextOf(ctx context.Context, editions []editionRow, unit string) (*NextPeriod, error) {
	if len(editions) == 0 {
		return nil, nil
	}
	zone, err := time.LoadLocation(editions[0].Timezone)
	if err != nil {
		return nil, err
	}
	next, now := nextPeriod(editions, unit), date.Now(ctx)
	if !next.begun(now, zone) {
		return nil, nil
	}
	_, to := next.moments(zone)

	return &NextPeriod{next.first.Format(day), next.last.Format(day), !to.After(now)}, nil
}

// editionOver is the newest version for exactly this period, or nil.
func editionOver(editions []editionRow, period span) *editionRow {
	at := slices.IndexFunc(editions, func(one editionRow) bool { return one.period() == period })
	if at < 0 {
		return nil
	}

	return &editions[at]
}

// editionBefore is the newest edition of an earlier period, or nil.
func editionBefore(editions []editionRow, period span) *editionRow {
	at := slices.IndexFunc(editions, func(one editionRow) bool { return one.StartsOn.Before(period.first) })
	if at < 0 {
		return nil
	}

	return &editions[at]
}

// actionsBefore is the newest edition of an earlier period that a person had in hand. One that was
// sent by itself has no actions, and those of the one before it are still open.
func actionsBefore(editions []editionRow, period span) *editionRow {
	return editionBefore(slices.DeleteFunc(slices.Clone(editions), func(one editionRow) bool { return one.IssuedAutomatically }), period)
}

// carried are the texts a new period begins with: the open actions of the one before, and nothing
// else (FR-039).
func (e *editionRow) carried(definition *Definition) (Texts, error) {
	carried := Texts{}
	if e == nil {
		return carried, nil
	}
	texts, err := e.texts()
	if err != nil {
		return nil, err
	}
	for id, page := range texts {
		if shown := definition.page(id); shown == nil || shown.Component != actionsPage {
			continue
		}
		open := []Action{}
		for _, action := range page.Actions {
			if action.State != "open" {
				continue
			}
			if e.State == issued {
				// Whoever issued it has read them.
				action.SetBy = ""
			}
			open = append(open, action)
		}
		if len(open) > 0 {
			carried[id] = PageTexts{Actions: open}
		}
	}

	return carried, nil
}

// Reference are the texts of the edition before, to compare with while writing. They are in no
// document.
type Reference struct {
	UUID     string                    `json:"uuid"`
	StartsOn string                    `json:"starts_on"`
	EndsOn   string                    `json:"ends_on"`
	Texts    map[string]ReferenceTexts `json:"texts"`
}

// ReferenceTexts are the words that stood on a page.
type ReferenceTexts struct {
	Message  *string `json:"message"`
	Body     *string `json:"body"`
	Decision *string `json:"decision"`
}

// reference is what was written for the period before a draft's, null when nothing was. A
// correction has its own texts.
func (e editionRow) reference(ctx context.Context, report *reportRow) (*Reference, error) {
	if e.Version > 1 {
		return nil, nil
	}
	before, err := edition(ctx, report.ID, `e.starts_on < ?::date`+latestFirst+` limit 1`, e.StartsOn.Format(day))
	if err != nil || before == nil {
		return nil, err
	}
	definition, err := report.definition()
	if err != nil {
		return nil, err
	}
	texts, err := before.texts()
	if err != nil {
		return nil, err
	}
	words := func(text *Text) *string {
		if text == nil {
			return nil
		}

		return &text.Text
	}
	shown := &Reference{UUID: before.UUID, StartsOn: before.StartsOn.Format(day), EndsOn: before.EndsOn.Format(day), Texts: map[string]ReferenceTexts{}}
	for id, page := range texts {
		one := ReferenceTexts{words(page.Message), words(page.Body), page.Decision}
		if definition.page(id) != nil && one != (ReferenceTexts{}) {
			shown.Texts[id] = one
		}
	}
	if len(shown.Texts) == 0 {
		return nil, nil
	}

	return shown, nil
}

// Prepare answers POST /v1/organizations/{organization}/reports/{report}/editions: the draft of
// another period, by default the one after the latest.
func Prepare(r *web.Request) *web.Response {
	in, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	if !can.Edit {
		return api.Message(http.StatusForbidden, "")
	}
	ctx, fields := r.Context(), input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"starts_on", "sometimes|nullable|string"}, {"ends_on", "sometimes|nullable|string"}}); invalid.Any() {
		return invalid.Response()
	}
	if fields.Values["starts_on"] == nil && fields.Values["ends_on"] == nil {
		fields = nil
	}
	var made int64
	err := db.Transaction(ctx, func(ctx context.Context) error {
		beside, err := lockedReport(ctx, report.ID)
		if err != nil {
			return err
		}
		made, err = beside.prepare(ctx, in, fields, nil)

		return err
	})

	return answered(ctx, in, report.ID, &made, err, http.StatusCreated)
}

// CorrectEdition answers POST …/reports/{report}/editions/{edition}/correction: a draft of the next
// version of an issued edition, with its texts. The version before stays as it is.
func CorrectEdition(r *web.Request) *web.Response {
	in, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	found, err := editionOf(r, report, can)
	switch {
	case err != nil:
		return web.Fail(err)
	case found == nil:
		return api.Message(http.StatusNotFound, "")
	case !can.Edit:
		return api.Message(http.StatusForbidden, "")
	}
	var made int64
	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		beside, err := lockedReport(ctx, report.ID)
		if err != nil {
			return err
		}
		made, err = beside.correct(ctx, in, found.ID)

		return err
	})

	return answered(r.Context(), in, report.ID, &made, err, http.StatusCreated)
}

// heldReport is a report that nobody else changes until the transaction ends, with its editions,
// the latest first.
type heldReport struct {
	reportRow
	definition *Definition
	editions   []editionRow
}

func lockedReport(ctx context.Context, id int64) (*heldReport, error) {
	locked, err := db.Select[int64](ctx, `select id from public.reports where id = ? for update`, id)
	if err != nil {
		return nil, err
	}
	if len(locked) == 0 {
		return nil, input.Refuse(api.Message(http.StatusNotFound, ""))
	}

	return loadedReport(ctx, id)
}

func loadedReport(ctx context.Context, id int64) (*heldReport, error) {
	report, err := db.SelectOne[reportRow](ctx, selectReports+` where r.id = ?`, id)
	if err != nil {
		return nil, err
	}
	held := &heldReport{reportRow: report}
	if held.definition, err = report.definition(); err != nil {
		return nil, err
	}
	held.editions, err = db.Select[editionRow](ctx, selectEditions+` where e.report_id = ?`+latestFirst, id)

	return held, err
}

// prepare makes the draft of another period, and is its id. fields name the period, nil for the one
// after the latest.
func (h *heldReport) prepare(ctx context.Context, in *access.Context, fields *php.Object, origin *string) (int64, error) {
	zone, err := zoneOf(ctx, in.OrganizationID, h.definition)
	if err != nil {
		return 0, err
	}
	period, refused := h.periodAsked(ctx, fields, h.definition.Period.Unit, zone)
	if refused != nil {
		return 0, input.Refuse(refused)
	}
	texts, err := editionBefore(h.editions, period).carried(h.definition)
	if err != nil {
		return 0, err
	}

	return h.begin(ctx, in, period, zone, 1, texts, origin)
}

// periodAsked is a period the report has no edition for.
func (h *heldReport) periodAsked(ctx context.Context, fields *php.Object, unit, zone string) (span, *web.Response) {
	var period span
	var refused *web.Response
	if fields != nil {
		period, refused = periodOf(ctx, fields, unit, zone)
	} else {
		period, refused = within(ctx, nextPeriod(h.editions, unit), unit, zone)
	}
	if refused == nil && editionOver(h.editions, period) != nil {
		refused = api.Message(http.StatusConflict, periodTaken)
	}

	return period, refused
}

func (h *heldReport) correct(ctx context.Context, in *access.Context, id int64) (int64, error) {
	at := slices.IndexFunc(h.editions, func(one editionRow) bool { return one.ID == id })
	if at < 0 {
		return 0, input.Refuse(api.Message(http.StatusNotFound, ""))
	}
	one := &h.editions[at]
	newest := editionOver(h.editions, one.period())
	unit := h.definition.Period.Unit
	switch {
	case one.State == draft:
		return 0, input.Refuse(api.Message(http.StatusConflict, stillADraft))
	case newest.State == draft:
		return 0, input.Refuse(api.Message(http.StatusConflict, correctionOpen))
	case newest.ID != one.ID:
		return 0, input.Refuse(api.Message(http.StatusConflict, "This edition was replaced. Correct version "+strconv.Itoa(newest.Version)+" instead."))
	case !one.period().whole(unit):
		return 0, input.Refuse(api.Message(http.StatusConflict, "The report now has a "+unit+" for its period, and this edition has another. Set the report's period back to correct it."))
	}
	zone, err := zoneOf(ctx, in.OrganizationID, h.definition)
	if err != nil {
		return 0, err
	}
	texts, err := one.texts()
	if err != nil {
		return 0, err
	}

	return h.begin(ctx, in, one.period(), zone, one.Version+1, texts.fit(h.definition, one.period()), nil)
}

// drafts is how many editions wait to be issued.
func (h *heldReport) drafts() int {
	waiting := 0
	for _, one := range h.editions {
		if one.State == draft {
			waiting++
		}
	}

	return waiting
}

// begin writes a draft and asks for its figures. The report itself does not change, so whoever is
// editing another draft of it goes on.
func (h *heldReport) begin(ctx context.Context, in *access.Context, period span, zone string, version int, texts Texts, origin *string) (int64, error) {
	if drafts := h.drafts(); drafts >= maxDrafts {
		return 0, input.Refuse(api.Refused("starts_on", "This report has "+counted(drafts, "draft")+". Issue or delete one first."))
	}
	said, err := json.Marshal(texts)
	if err != nil {
		return 0, err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	made, err := db.SelectOne[int64](ctx, `insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, version, texts, created_by, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?::date, ?::date, ?, ?, ?::jsonb, ?, ?, ?) returning id`,
		h.ID, in.OrganizationID, period.first.Format(day), period.last.Format(day), zone, version, string(said), in.User.ID, now, now)
	if err != nil {
		return 0, err
	}
	if _, err := db.Exec(ctx, `update public.reports set updated_by = ?, updated_at = ? where id = ?`, in.User.ID, now, h.ID); err != nil {
		return 0, err
	}
	if err := calculate(ctx, in, h.definition, made, false); err != nil {
		return 0, err
	}

	return made, audit.Record(ctx, entry("report.edition.prepared", in, h.ID, h.UUID, h.Title, detailsOf(period, version, origin)))
}
