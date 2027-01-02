package reports

import (
	"bytes"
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
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/domain/devices"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

const (
	stale         = "This report was changed by someone else. Reload it and try again."
	alreadyIssued = "This edition is issued and does not change."
	onlyEdition   = "This is the report's only edition. Delete the report instead."
	periodTaken   = "This report already has an edition for this period."
)

// factsOf is what is known of the definition's readings (check).
func factsOf(ctx context.Context, organization int64, definition *Definition) (map[Reading]fact, error) {
	var asked []dashboards.Reading
	for _, reading := range definition.readings() {
		asked = append(asked, dashboards.Reading{Device: reading.DeviceUUID, Parameter: reading.ParameterUUID})
	}
	found, _, err := dashboards.Candidates(ctx, organization, asked)
	if err != nil {
		return nil, err
	}
	facts := map[Reading]fact{}
	for _, one := range found {
		if about := factOf(one); about.kind != "" {
			facts[Reading{one.Device, one.UUID()}] = about
		}
	}

	return facts, nil
}

func factOf(one dashboards.Candidate) fact {
	about := fact{device: one.DeviceName, label: one.Label(), unit: one.Unit(), kind: one.Kind()}
	switch {
	case one.Boolean():
		about.states = []string{"true", "false"}
	case about.kind == kindState:
		about.states = one.States()
	}

	return about
}

// checked reads a definition and checks it against the organization's devices. before is the
// saved report, nil for a new one.
func checked(ctx context.Context, in *access.Context, value php.Value, before *Definition) (*Definition, *web.Response, error) {
	definition, invalid := parse(value, "definition")
	if invalid.Any() {
		return nil, invalid.Response(), nil
	}
	facts, err := factsOf(ctx, in.OrganizationID, definition)
	if err != nil {
		return nil, nil, err
	}
	check := &checker{definition: definition, facts: facts, before: before, mayAdd: in.Can(authorization.DeviceView), path: "definition"}
	if invalid := check.check(); invalid.Any() {
		return nil, invalid.Response(), nil
	}

	return definition, nil, nil
}

// periodOf reads a period, which is a whole one of the unit and has begun.
func periodOf(ctx context.Context, fields *php.Object, unit, zone string) (span, *web.Response) {
	invalid, days := &api.Invalid{}, [2]time.Time{}
	for i, name := range []string{"starts_on", "ends_on"} {
		text, _ := fields.Values[name].(string)
		on, valid := dayOf(text)
		if !valid {
			invalid.Add(name, "Choose a day.")
		}
		days[i] = on
	}
	if invalid.Any() {
		return span{}, invalid.Response()
	}

	return within(ctx, span{days[0], days[1]}, unit, zone)
}

// within refuses a period that is not one of the unit, or has not begun in the zone.
func within(ctx context.Context, period span, unit, zone string) (span, *web.Response) {
	if !period.whole(unit) {
		switch {
		case unit == oneDay:
			return period, api.Refused("ends_on", "A report of one day has the same first and last day.")
		case unit == "week":
			return period, api.Refused("starts_on", "Choose a whole week, from Monday to Sunday.")
		case unit == chosenDates && period.last.Before(period.first):
			return period, api.Refused("ends_on", "Choose a last day that is not before the first.")
		case unit == chosenDates:
			return period, api.Refused("ends_on", "Choose at most a year.")
		case unit == "quarter":
			return period, api.Refused("starts_on", "Choose a whole quarter, such as January to March.")
		}

		return period, api.Refused("starts_on", "Choose a whole "+unit+", from its first to its last day.")
	}
	at, err := time.LoadLocation(zone)
	if err != nil {
		return period, web.Fail(err)
	}
	if !period.begun(date.Now(ctx), at) {
		return period, api.Refused("starts_on", "This period has not begun.")
	}

	return period, nil
}

// Create answers POST /v1/organizations/{organization}/reports: a report with the draft of its
// first period.
func Create(r *web.Request) *web.Response {
	ctx := r.Context()
	for _, permission := range []string{authorization.ReportCreate, authorization.DeviceView} {
		if refused := access.Authorize(ctx, permission); refused != nil {
			return refused
		}
	}
	in, fields := access.In(ctx), input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"definition", "required|array"}, {"starts_on", "required|string"}, {"ends_on", "required|string"}}); invalid.Any() {
		return invalid.Response()
	}
	definition, refused, err := checked(ctx, in, fields.Values["definition"], nil)
	if err != nil {
		return web.Fail(err)
	}
	if refused != nil {
		return refused
	}
	zone, err := zoneOf(ctx, in.OrganizationID, definition)
	if err != nil {
		return web.Fail(err)
	}
	period, refused := periodOf(ctx, fields, definition.Period.Unit, zone)
	if refused != nil {
		return refused
	}

	var report, first int64
	err = db.Transaction(ctx, func(ctx context.Context) error {
		report, first, err = create(ctx, in, definition, period, zone, Texts{}, nil)

		return err
	})

	return answered(ctx, in, report, &first, err, http.StatusCreated)
}

// create writes the report and its first draft. origin is `agent` or `assistant`, nil for a person.
func create(ctx context.Context, in *access.Context, definition *Definition, period span, zone string, texts Texts, origin *string) (report, first int64, err error) {
	if _, err := db.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended(?, 0))`, "reports:"+strconv.FormatInt(in.OrganizationID, 10)); err != nil {
		return 0, 0, err
	}
	total, err := db.SelectOne[int](ctx, `select count(*) from public.reports where organization_id = ?`, in.OrganizationID)
	if err != nil {
		return 0, 0, err
	}
	if total >= maxReports {
		return 0, 0, input.Refuse(api.Refused("definition", "An organization has at most "+counted(maxReports, "report")+". Delete one that nobody uses."))
	}
	written, err := json.Marshal(definition)
	if err != nil {
		return 0, 0, err
	}
	said, err := json.Marshal(texts)
	if err != nil {
		return 0, 0, err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	made, err := db.SelectOne[struct {
		ID   int64
		UUID string
	}](ctx, `insert into public.reports (uuid, organization_id, title, definition, created_by, updated_by, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?::jsonb, ?, ?, ?, ?) returning id, uuid::text as uuid`,
		in.OrganizationID, definition.Title, string(written), in.User.ID, in.User.ID, now, now)
	if err != nil {
		return 0, 0, err
	}
	first, err = db.SelectOne[int64](ctx, `insert into public.report_editions (uuid, report_id, organization_id, starts_on, ends_on, timezone, texts, created_by, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?::date, ?::date, ?, ?::jsonb, ?, ?, ?) returning id`,
		made.ID, in.OrganizationID, period.first.Format(day), period.last.Format(day), zone, string(said), in.User.ID, now, now)
	if err != nil {
		return 0, 0, err
	}
	if _, err := keep(ctx, in, made.ID, &first, origin, false, now); err != nil {
		return 0, 0, err
	}
	if err := calculate(ctx, in, definition, first, false); err != nil {
		return 0, 0, err
	}

	return made.ID, first, audit.Record(ctx, entry("report.created", in, made.ID, made.UUID, definition.Title, detailsOf(period, 1, origin)))
}

// entry is the activity log's entry for a report. It never has a figure.
func entry(action string, in *access.Context, id int64, uuid, title string, details map[string]any) audit.Entry {
	return audit.Entry{Action: action, Organization: &in.OrganizationID, Actor: &in.User.ID,
		Subject: &audit.Subject{Type: reportClass, ID: id, UUID: uuid, Name: title}, Details: details}
}

func detailsOf(period span, version int, origin *string) map[string]any {
	details := map[string]any{"starts_on": period.first.Format(day), "ends_on": period.last.Format(day), "version": version}
	if origin != nil {
		details["origin"] = *origin
	}

	return details
}

// keep writes the report as it is now, with the draft saved with it, as a version. A person's
// saves within ten minutes of the first are one version, unless somebody else, another draft or
// an issued edition came between; folds is whether this save may be one of those. It says whether
// this is a new one.
func keep(ctx context.Context, in *access.Context, report int64, edition *int64, origin *string, folds bool, now time.Time) (bool, error) {
	folded, err := false, error(nil)
	if folds {
		folded, err = changes(ctx, `update public.report_revisions kept
			set revision = r.revision, definition = r.definition, texts = (select e.texts from public.report_editions e where e.id = kept.edition_id)
		  from public.reports r
		 where r.id = ? and kept.id = (select id from public.report_revisions where report_id = r.id order by revision desc limit 1)
		   and kept.created_by = ? and kept.edition_id is not distinct from ? and kept.origin is not distinct from ? and kept.created_at > ?
		   and not exists (select 1 from public.report_editions e where e.report_id = r.id and e.issued_at >= kept.created_at)`,
			report, in.User.ID, edition, origin, now.Add(-oneVersion))
	}
	if err != nil {
		return false, err
	}
	if folded {
		return false, nil
	}
	if _, err := db.Exec(ctx, `insert into public.report_revisions (report_id, revision, definition, edition_id, texts, origin, created_by, created_at)
		select r.id, r.revision, r.definition, e.id, e.texts, ?, ?, ? from public.reports r left join public.report_editions e on e.id = ? where r.id = ?`,
		origin, in.User.ID, now, edition, report); err != nil {
		return false, err
	}
	// The last one an AI saved stays longer: automatic sending asks whether a person has issued an
	// edition since (reasonToWait).
	_, err = db.Exec(ctx, `delete from public.report_revisions where report_id = ?
		and id not in (select id from public.report_revisions where report_id = ? order by revision desc limit ?)
		and id not in (select id from public.report_revisions where report_id = ? and origin is not null order by revision desc limit 1)`, report, report, keptRevisions, report)

	return true, err
}

// changes is whether a statement changed a row.
func changes(ctx context.Context, statement string, args ...any) (bool, error) {
	done, err := db.Exec(ctx, statement, args...)
	if err != nil {
		return false, err
	}
	rows, err := done.RowsAffected()

	return rows > 0, err
}

// change is what a save asks for: the definition, and one draft's period and texts if it names one.
type change struct {
	revision int
	// document is the definition, nil for the one the report has.
	document php.Value
	edition  *string
	fields   *php.Object
	// origin is `agent` or `assistant`, nil for a person. What an AI does not name of the texts
	// stays, and what it sets is marked until a person confirms it.
	origin *string
	// restores is a version of the report that is saved again.
	restores *version
	// ready are the texts of the draft as they were proposed, with their marks, and the document
	// has its own. The person approved both.
	ready *Texts
	// replaced are a person's own words that this save took away from the draft.
	replaced []Replaced
}

// Save answers PUT /v1/organizations/{organization}/reports/{report}: the report and one draft
// of it are saved together, under one revision.
func Save(r *web.Request) *web.Response {
	in, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	if !can.Edit {
		return api.Message(http.StatusForbidden, "")
	}
	ctx, fields := r.Context(), input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"revision", "required|integer|min:1"}, {"definition", "required|array"}, {"edition_uuid", "sometimes|nullable|uuid"},
		{"starts_on", "sometimes|nullable|string"}, {"ends_on", "sometimes|nullable|string"}, {"texts", "sometimes|nullable|array"}}); invalid.Any() {
		return invalid.Response()
	}
	asked := change{revision: int(rules.Whole(fields.Values["revision"])), document: fields.Values["definition"], fields: fields}
	if named, valid := uuid(fields.Values["edition_uuid"]); valid {
		asked.edition = &named
	} else if fields.Values["starts_on"] != nil || fields.Values["ends_on"] != nil || fields.Values["texts"] != nil {
		return api.Refused("edition_uuid", "Name the draft that the period and the texts belong to.")
	}
	var saved *int64
	err := db.Transaction(ctx, func(ctx context.Context) (err error) {
		saved, err = save(ctx, in, report.ID, &asked)

		return err
	})

	return answered(ctx, in, report.ID, saved, err, http.StatusOK)
}

// answered is the report as it is now, with the draft that was saved with it.
func answered(ctx context.Context, in *access.Context, report int64, saved *int64, err error, status int) *web.Response {
	if err != nil {
		return failed(err)
	}
	row, err := db.SelectOne[reportRow](ctx, selectReports+` where r.id = ?`, report)
	if err != nil {
		return web.Fail(err)
	}
	can, err := abilitiesOf(ctx, in, &row)
	if err != nil {
		return web.Fail(err)
	}
	shown, err := row.shown(ctx, can)
	if err != nil {
		return web.Fail(err)
	}
	var open *OpenEdition
	if saved != nil {
		found, err := edition(ctx, report, `e.id = ?`, *saved)
		if err != nil {
			return web.Fail(err)
		}
		if found != nil {
			if open, err = found.opened(ctx, in, &row); err != nil {
				return web.Fail(err)
			}
		}
	}

	return web.JSON(map[string]any{"data": map[string]any{"report": shown, "draft": open}}).WithStatus(status)
}

// save writes a change of the report in a transaction, and returns the draft saved with it.
func save(ctx context.Context, in *access.Context, id int64, asked *change) (*int64, error) {
	locked, err := db.Select[int64](ctx, `select id from public.reports where id = ? for update`, id)
	if err != nil {
		return nil, err
	}
	if len(locked) == 0 {
		return nil, input.Refuse(api.Message(http.StatusNotFound, ""))
	}
	report, err := db.SelectOne[reportRow](ctx, selectReports+` where r.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if report.Revision != asked.revision {
		return nil, input.Refuse(api.Message(http.StatusConflict, stale))
	}
	before, err := report.definition()
	if err != nil {
		return nil, err
	}
	known := before
	if asked.restores != nil {
		// A version may name a device that has gone, as the report may.
		known = asked.restores.definition
	}
	if asked.document == nil {
		asked.document, _ = php.Decode([]byte(report.Definition))
	}
	definition, refused, err := checked(ctx, in, asked.document, known)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return nil, input.Refuse(refused)
	}
	if asked.origin != nil && asked.ready == nil {
		definition.setBy(setBy(*asked.origin), before)
	}
	zone, err := zoneOf(ctx, in.OrganizationID, definition)
	if err != nil {
		return nil, err
	}
	drafts, err := db.Select[editionRow](ctx, selectEditions+` where e.report_id = ? and e.state = 'draft'`+latestFirst, id)
	if err != nil {
		return nil, err
	}
	var target *editionRow
	if asked.edition != nil {
		at := slices.IndexFunc(drafts, func(one editionRow) bool { return one.UUID == *asked.edition })
		if at < 0 {
			return nil, input.Refuse(notADraft(ctx, id, *asked.edition))
		}
		target = &drafts[at]
	} else if len(drafts) > 0 && definition.Period.Unit != before.Period.Unit {
		return nil, input.Refuse(api.Refused("edition_uuid", "Name the draft, and choose its "+periodWord(definition.Period.Unit)+"."))
	}

	written, err := json.Marshal(definition)
	if err != nil {
		return nil, err
	}
	previous, err := json.Marshal(before)
	if err != nil {
		return nil, err
	}
	changed := !bytes.Equal(written, previous)
	now := date.Now(ctx).UTC().Truncate(time.Second)
	for i := range drafts {
		one := &drafts[i]
		period, texts, refused, err := drafted(ctx, in, definition, one, one == target, asked, zone)
		if err != nil {
			return nil, err
		}
		if refused != nil {
			return nil, input.Refuse(refused)
		}
		said, err := json.Marshal(texts)
		if err != nil {
			return nil, err
		}
		stored, err := one.texts()
		if err != nil {
			return nil, err
		}
		was, err := json.Marshal(stored)
		if err != nil {
			return nil, err
		}
		if one == target {
			asked.replaced = replacedIn(stored, texts)
		}
		if period == one.period() && zone == one.Timezone && bytes.Equal(said, was) {
			continue
		}
		changed = true
		if _, err := db.Exec(ctx, `update public.report_editions set starts_on = ?::date, ends_on = ?::date, timezone = ?, texts = ?::jsonb, updated_at = ? where id = ?`,
			period.first.Format(day), period.last.Format(day), zone, string(said), now, one.ID); err != nil {
			return nil, err
		}
		one.StartsOn, one.EndsOn = period.first, period.last
	}
	var saved *int64
	if target != nil {
		saved = &target.ID
	}
	if !changed {
		return saved, nil
	}
	for _, one := range drafts {
		if err := calculate(ctx, in, definition, one.ID, false); err != nil {
			return nil, err
		}
	}
	if _, err := db.Exec(ctx, `update public.reports set title = ?, definition = ?::jsonb, revision = revision + 1, updated_by = ?, updated_at = ? where id = ?`,
		definition.Title, string(written), in.User.ID, now, id); err != nil {
		return nil, err
	}
	if err := replan(ctx, in.OrganizationID, id, before.Period.Unit); err != nil {
		return nil, err
	}
	isNew, err := keep(ctx, in, id, saved, asked.origin, asked.origin == nil && asked.restores == nil, now)
	if err != nil || !isNew {
		return saved, err
	}
	details := map[string]any{}
	if target != nil {
		details = detailsOf(target.period(), target.Version, asked.origin)
	} else if asked.origin != nil {
		details["origin"] = *asked.origin
	}
	if asked.restores != nil {
		details["restored"] = asked.restores.revision
	}

	return saved, audit.Record(ctx, entry("report.updated", in, id, report.UUID, definition.Title, details))
}

// notADraft says why an edition that a save names cannot be saved.
func notADraft(ctx context.Context, report int64, named string) *web.Response {
	found, err := edition(ctx, report, `e.uuid = ?::uuid`, named)
	switch {
	case err != nil:
		return web.Fail(err)
	case found != nil:
		return api.Message(http.StatusConflict, alreadyIssued)
	}

	return api.Refused("edition_uuid", "This report has no such draft.")
}

// drafted is a draft's period and texts after the save. Only the named one takes what was sent;
// the others lose the texts of pages that are gone.
func drafted(ctx context.Context, in *access.Context, definition *Definition, one *editionRow, named bool, asked *change, zone string) (span, Texts, *web.Response, error) {
	period := one.period()
	stored, err := one.texts()
	if err != nil {
		return period, nil, nil, err
	}
	if !named {
		return period, stored.fit(definition, period), nil, nil
	}
	var refused *web.Response
	fields := asked.fields
	if asked.restores != nil {
		// A version of a report by the week, for one that is by the month now.
		if !period.whole(definition.Period.Unit) {
			period = around(period.first, definition.Period.Unit)
		}
	}
	if fields.Values["starts_on"] != nil || fields.Values["ends_on"] != nil {
		period, refused = periodOf(ctx, fields, definition.Period.Unit, zone)
	} else {
		period, refused = within(ctx, period, definition.Period.Unit, zone)
	}
	if refused != nil {
		return period, nil, refused, nil
	}
	if period != one.period() {
		if one.Version > 1 {
			return period, nil, api.Refused("starts_on", "A correction keeps the period of the edition it corrects."), nil
		}
		taken, err := edition(ctx, one.ReportID, `e.id <> ? and e.starts_on = ?::date and e.ends_on = ?::date`, one.ID, period.first.Format(day), period.last.Format(day))
		if err != nil {
			return period, nil, nil, err
		}
		if taken != nil {
			return period, nil, api.Refused("starts_on", periodTaken), nil
		}
	}
	if asked.restores != nil && asked.restores.texts != nil {
		return period, asked.restores.texts.fit(definition, period), nil, nil
	}
	if asked.ready != nil {
		return period, asked.ready.fit(definition, period), nil, nil
	}
	sent := fields.Values["texts"]
	if sent == nil {
		return period, stored.fit(definition, period), nil, nil
	}
	if asked.origin != nil {
		if sent, err = stored.fit(definition, period).with(sent); err != nil {
			return period, nil, nil, err
		}
	}
	texts, invalid := textsFrom(sent, definition, period, stored)
	if asked.origin != nil {
		texts.setBy(setBy(*asked.origin), stored)
	}
	if !invalid.Any() {
		if err := listedHere(ctx, in.OrganizationID, definition, texts, stored, invalid); err != nil {
			return period, nil, nil, err
		}
	}
	if invalid.Any() {
		return period, nil, invalid.Response(), nil
	}

	return period, texts, nil, nil
}

// listedHere refuses alerts that are not of the organization's devices in the report. Those
// already listed stay: an alert can outlive its device.
func listedHere(ctx context.Context, organization int64, definition *Definition, texts, stored Texts, invalid *api.Invalid) error {
	for id, page := range texts {
		var added []string
		for _, alert := range page.Listed {
			if !slices.Contains(stored[id].Listed, alert) {
				added = append(added, alert)
			}
		}
		if len(added) == 0 {
			continue
		}
		known, err := devices.AlertsOf(ctx, organization, added, definition.devices())
		if err != nil {
			return err
		}
		for i, alert := range page.Listed {
			if slices.Contains(added, alert) && !slices.Contains(known, alert) {
				invalid.Add("texts."+id+".listed."+strconv.Itoa(i), "This is no alert of the report's devices.")
			}
		}
	}

	return nil
}

// Destroy answers DELETE /v1/organizations/{organization}/reports/{report}: the report goes with
// its editions, issued ones too.
func Destroy(r *web.Request) *web.Response {
	in, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	if !can.Delete {
		return api.Message(http.StatusForbidden, "")
	}
	var issued []string
	if err := db.Transaction(r.Context(), func(ctx context.Context) error {
		// Nobody issues an edition while its report goes.
		if _, err := db.Exec(ctx, `select id from public.reports where id = ? for update`, report.ID); err != nil {
			return err
		}
		var err error
		if issued, err = db.Select[string](ctx, `select uuid::text from public.report_editions where report_id = ? and state = 'issued'`, report.ID); err != nil {
			return err
		}
		deleted, err := changes(ctx, `delete from public.reports where id = ?`, report.ID)
		if err != nil || !deleted {
			return err
		}

		return audit.Record(ctx, entry("report.deleted", in, report.ID, report.UUID, report.Title, map[string]any{"issued_editions": len(issued)}))
	}); err != nil {
		return web.Fail(err)
	}
	removeFiles(context.WithoutCancel(r.Context()), issued...)

	return web.NoContent()
}

// DestroyEdition answers DELETE …/reports/{report}/editions/{edition}.
func DestroyEdition(r *web.Request) *web.Response {
	in, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	found, err := editionOf(r, report, can)
	if err != nil {
		return web.Fail(err)
	}
	if found == nil {
		return api.Message(http.StatusNotFound, "")
	}
	if !can.Delete && !(found.State == draft && can.Edit) {
		return api.Message(http.StatusForbidden, "")
	}
	gone := []string{}
	err = db.Transaction(r.Context(), func(ctx context.Context) error {
		// Two people deleting the last two: the second finds one left.
		if _, err := db.Exec(ctx, `select id from public.reports where id = ? for update`, report.ID); err != nil {
			return err
		}
		// A draft may have been issued since it was read.
		if found, err = edition(ctx, report.ID, `e.id = ?`, found.ID); err != nil || found == nil {
			return err
		}
		if found.State == issued && !can.Delete {
			return input.Refuse(api.Message(http.StatusForbidden, ""))
		}
		others, err := db.SelectOne[int](ctx, `select count(*) from public.report_editions where report_id = ? and id <> ?`, report.ID, found.ID)
		if err != nil {
			return err
		}
		if others == 0 {
			return input.Refuse(api.Message(http.StatusConflict, onlyEdition))
		}
		deleted, err := changes(ctx, `delete from public.report_editions where id = ?`, found.ID)
		if err != nil || !deleted {
			return err
		}
		// Its files go once this is committed.
		gone = append(gone, found.UUID)
		details := detailsOf(found.period(), found.Version, nil)
		details["state"] = found.State

		return audit.Record(ctx, entry("report.edition.deleted", in, report.ID, report.UUID, report.Title, details))
	})
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	} else if err != nil {
		return web.Fail(err)
	}
	removeFiles(context.WithoutCancel(r.Context()), gone...)

	return web.NoContent()
}
