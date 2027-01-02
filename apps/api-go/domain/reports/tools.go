package reports

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/devices"
	"app/support/api"
	"app/support/figures"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// The report tools of a person's own agent (spec 046 US3, contracts/agent-tools.md): listing,
// reading and saving, as the person and by the checks of the portal. No tool issues, sends,
// shares, schedules or deletes (FR-025).

// AgentOrigin is the origin of a version that an agent saved, and of what it set.
const AgentOrigin = "agent"

// WaitForFigures is how long a save waits for its figures. Tests make it shorter.
var WaitForFigures = 20 * time.Second

const (
	// mostPoints is how many points a series of a chart has in an answer about all pages.
	mostPoints = 60
	// mostCharacters leaves room for the envelope in what a tool may answer.
	mostCharacters = 55_000
	// mostEditions is how many editions the list names of each report.
	mostEditions = 12
)

func ordered(pairs ...php.Value) *php.Object {
	object := php.NewObject()
	for i := 0; i+1 < len(pairs); i += 2 {
		object.Set(pairs[i].(string), pairs[i+1])
	}

	return object
}

func decoded(value any) (php.Value, error) {
	written, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	read, _ := php.Decode(written)

	return read, nil
}

func address(portal string, in *access.Context, report, edition string) string {
	at := strings.TrimRight(portal, "/") + "/organizations/" + in.OrganizationUUID + "/reports/" + report
	if edition != "" {
		at += "/" + edition
	}

	return at
}

func refusal(status int, code, message string) *devices.AgentRefusal {
	return &devices.AgentRefusal{Status: status, Code: code, Message: message}
}

func invalidAt(field, message string) *devices.AgentRefusal {
	invalid := &api.Invalid{}
	invalid.Add(field, message)

	return &devices.AgentRefusal{Invalid: invalid}
}

// AgentList is `list_reports`.
func AgentList(ctx context.Context, in *access.Context, portal string, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !mayList(in) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{{"search", "nullable|string|max:255"}, {"cursor", "nullable|string|max:9|regex:/^[1-9][0-9]*$/"},
		{"limit", "nullable|integer|min:1|max:50"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	page, limit := 1, 20
	if asked := arguments.Values["cursor"]; asked != nil {
		page, _ = strconv.Atoi(rules.String(asked))
	}
	if asked := arguments.Values["limit"]; asked != nil {
		limit = int(rules.Whole(asked))
	}
	found, total, err := openedBy(ctx, in, rules.String(arguments.Values["search"]), newestFirst, limit, (page-1)*limit)
	if err != nil {
		return nil, nil, err
	}
	ids := idsOf(found)
	levels, err := shares.Levels(ctx, in, ids...)
	if err != nil {
		return nil, nil, err
	}
	editions, err := db.Select[editionRow](ctx, selectEditions+` where e.report_id = any(?)`+latestFirst, ids)
	if err != nil {
		return nil, nil, err
	}
	schedules, err := schedulesOf(ctx, ids...)
	if err != nil {
		return nil, nil, err
	}
	listed, targets := php.List{}, []string{}
	for _, report := range found {
		can := abilitiesWith(in, &report, levels[report.ID])
		shown, count := php.List{}, 0
		for _, one := range editions {
			if one.ReportID != report.ID || !readable(&one, can) {
				continue
			}
			if count++; count <= mostEditions {
				shown = append(shown, editionFor(&one))
			}
		}
		var author php.Value
		if report.AuthorName != nil {
			author = *report.AuthorName
		}
		one := ordered("uuid", report.UUID, "title", report.Title, "author", author, "may_edit", can.Edit, "updated_at", api.Time(report.UpdatedAt),
			"editions", shown, "editions_total", php.Int(count), "portal_url", address(portal, in, report.UUID, ""))
		schedules[report.ID].tell(one, can)
		listed = append(listed, one)
		targets = append(targets, report.UUID)
	}
	var next php.Value
	if page*limit < total {
		next = strconv.Itoa(page + 1)
	}

	return &devices.AgentResult{Data: ordered("reports", listed), Page: ordered("next", next, "total", php.Int(total)), Targets: targets}, nil, nil
}

func editionFor(e *editionRow) *php.Object {
	shown := ordered("uuid", e.UUID, "state", e.State, "version", php.Int(e.Version), "starts_on", e.StartsOn.Format(day), "ends_on", e.EndsOn.Format(day), "timezone", e.Timezone)
	if e.Replaced {
		shown.Set("replaced", true)
	}

	return shown
}

// tell adds when the next draft is prepared by itself, for somebody who may change that.
func (s *scheduleRow) tell(about *php.Object, can Abilities) {
	next := s.summary(can)
	switch {
	case next == nil:
	case next.Paused:
		about.Set("schedule", ordered("paused", true))
	default:
		about.Set("schedule", ordered("next_draft_at", *next.At, "timezone", next.Timezone))
	}
}

// readable is whether a person sees the edition: a draft is for those who may edit it.
func readable(e *editionRow, can Abilities) bool { return e.State != draft || can.Edit }

// reportFor is a report the person may open, or nil.
func reportFor(ctx context.Context, in *access.Context, uuid string) (*reportRow, Abilities, error) {
	found, err := db.Select[reportRow](ctx, selectReports+` where r.uuid = ?::uuid and r.organization_id = ?`, uuid, in.OrganizationID)
	if err != nil || len(found) == 0 {
		return nil, Abilities{}, err
	}
	can, err := abilitiesOf(ctx, in, &found[0])
	if err != nil || !can.view {
		return nil, can, err
	}

	return &found[0], can, nil
}

// chosen is the edition that is named, else the newest draft the person may edit, else the
// newest issued one.
func chosen(editions []editionRow, can Abilities, named string) *editionRow {
	var found *editionRow
	for i := range editions {
		one := &editions[i]
		switch {
		case !readable(one, can):
		case named != "":
			if one.UUID == named {
				return one
			}
		case one.State == draft:
			return one
		case found == nil:
			found = one
		}
	}

	return found
}

// AgentGet is `get_report`.
func AgentGet(ctx context.Context, in *access.Context, portal string, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !mayList(in) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{{"report_uuid", "required|uuid"}, {"edition_uuid", "nullable|uuid"}, {"page_id", "nullable|string|max:32"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	report, can, err := reportFor(ctx, in, strings.ToLower(rules.String(arguments.Values["report_uuid"])))
	if err != nil {
		return nil, nil, err
	}
	if report == nil {
		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}
	editions, err := db.Select[editionRow](ctx, selectEditions+` where e.report_id = ?`+latestFirst, report.ID)
	if err != nil {
		return nil, nil, err
	}
	one := chosen(editions, can, strings.ToLower(rules.String(arguments.Values["edition_uuid"])))
	if one == nil {
		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}
	definition, err := report.definition()
	if err != nil {
		return nil, nil, err
	}
	written, err := decoded(definition)
	if err != nil {
		return nil, nil, err
	}
	listed := php.List{}
	for i := range editions {
		if readable(&editions[i], can) && len(listed) < mostEditions {
			listed = append(listed, editionFor(&editions[i]))
		}
	}
	data := ordered("report", ordered("uuid", report.UUID, "title", report.Title, "revision", php.Int(report.Revision), "private", !report.Shared, "may_edit", can.Edit),
		"editions", listed)
	if can.Edit {
		// It may be ahead of what was issued.
		data.Set("definition", written)
		next, err := nextOf(ctx, editions, definition.Period.Unit)
		if err != nil {
			return nil, nil, err
		}
		if next != nil {
			data.Set("next_period", ordered("starts_on", next.StartsOn, "ends_on", next.EndsOn, "over", next.Over))
		}
	}
	schedules, err := schedulesOf(ctx, report.ID)
	if err != nil {
		return nil, nil, err
	}
	schedules[report.ID].tell(data, can)

	return shownFor(ctx, in, portal, report, one, can, rules.String(arguments.Values["page_id"]), data)
}

// shownFor adds an edition with its content, as much of it as an answer holds.
func shownFor(ctx context.Context, in *access.Context, portal string, report *reportRow, one *editionRow, can Abilities, page string, data *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	open, err := one.opened(ctx, in, report)
	if err != nil {
		return nil, nil, err
	}
	data.Set("edition", editionFor(one))
	data.Set("calculating", open.Calculation != nil && (open.Calculation.Status == calculationQueued || open.Calculation.Status == calculationRunning))
	if open.FiguresHidden {
		data.Set("figures_hidden", true)
	}
	toDo := php.List{}
	if can.Edit && one.State == draft {
		for _, remark := range slices.Concat(open.Blocks, open.Warnings) {
			if remark.Code == "calculating" {
				continue
			}
			var at php.Value
			if remark.PageID != nil {
				at = *remark.PageID
			}
			toDo = append(toDo, ordered("code", remark.Code, "page_id", at, "message", remark.Message))
		}
	}
	at := address(portal, in, report.UUID, one.UUID)
	end := ordered("to_do", toDo, "portal_url", at, "pdf_url", at+"?pdf=1")
	data.Set("content", nil)
	for _, key := range end.Keys {
		data.Set(key, end.Values[key])
	}
	if open.Content != nil {
		if page != "" {
			at := slices.IndexFunc(open.Content.Pages, func(one ContentPage) bool { return one.ID == page })
			if at < 0 {
				return nil, invalidAt("page_id", "The report has no such page."), nil
			}
			open.Content.Pages = open.Content.Pages[at : at+1]
		}
		content, err := open.Content.within(page != "", mostCharacters-len(php.EncodeFlags(data, true, true)))
		if err != nil {
			return nil, nil, err
		}
		data.Set("content", content)
	}

	return &devices.AgentResult{Data: data, Targets: append([]string{report.UUID}, devicesIn(report)...)}, nil, nil
}

func devicesIn(report *reportRow) []string {
	definition, err := report.definition()
	if err != nil {
		return nil
	}

	return definition.devices()
}

// within is the document in at most so many characters. The points of its charts go first, then
// when things were, then the devices behind the rows, and last everything but the words. What is
// left out is said where it was.
func (c *Content) within(whole bool, room int) (php.Value, error) {
	written, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	fits := func(one *Content, said map[string][]string) (php.Value, bool, error) {
		document, err := decoded(one)
		if err != nil {
			return nil, false, err
		}
		fields, _ := php.ObjectOf(document)
		pages, _ := fields.Values["pages"].(php.List)
		for _, item := range pages {
			// The object itself: php.ObjectOf gives a copy.
			if page, isPage := item.(*php.Object); isPage {
				if left := said[rules.String(page.Values["id"])]; len(left) > 0 {
					page.Set("left_out", strings.Join(left, " "))
				}
			}
		}

		return document, len(php.EncodeFlags(document, true, true)) <= room, nil
	}
	more := "Ask for this page with page_id for more."
	if whole {
		more = "The answer would be too long with them."
	}
	least, points := []int{mostPoints, 30, 12, 0}, 0
	if whole {
		least = []int{math.MaxInt, 300, 150, mostPoints, 30, 0}
	}
	for step := 0; ; step++ {
		one, said := &Content{}, map[string][]string{}
		if err := json.Unmarshal(written, one); err != nil {
			return nil, err
		}
		points = least[min(step, len(least)-1)]
		for i := range one.Pages {
			page := &one.Pages[i]
			if page.Trend != nil {
				if left := page.Trend.thin(points); left != "" {
					said[page.ID] = append(said[page.ID], left+" "+more)
				}
			}
			if beyond := step - len(least); beyond >= 0 && page.lighten(beyond) {
				said[page.ID] = append(said[page.ID], "Parts of this page are left out. "+more)
			}
		}
		document, fit, err := fits(one, said)
		if err != nil || fit || step >= len(least)+2 {
			return document, err
		}
	}
}

// lighten leaves out more of a page with each step, and says whether there was any of it.
func (p *ContentPage) lighten(step int) bool {
	lighter := false
	if p.Times != nil {
		for i := range p.Times.Rows {
			lighter = lighter || len(p.Times.Rows[i].Spans) > 0
			p.Times.Rows[i].Spans = nil
		}
	}
	if step >= 1 {
		if p.Comparison != nil {
			for i := range p.Comparison.Rows {
				lighter = lighter || len(p.Comparison.Rows[i].Devices) > 0
				p.Comparison.Rows[i].Devices = []DeviceRow{}
			}
		}
		lighter = lighter || len(p.Devices) > 0
		if p.Devices != nil {
			p.Devices = []ShownDevice{}
		}
	}
	if step >= 2 && p.Component != aboutPage {
		*p = ContentPage{ID: p.ID, Component: p.Component, Message: p.Message, Body: p.Body, Actions: p.Actions, Decision: p.Decision}
		lighter = true
	}

	return lighter
}

// thin puts neighbouring points together until a series has at most so many: use is added, a
// line keeps its average, its lowest and its highest. It says what it did.
func (t *ShownTrend) thin(most int) string {
	longest := 0
	for _, series := range t.Series {
		longest = max(longest, len(series.Points))
	}
	switch {
	case longest <= most:
		return ""
	case most == 0:
		for i := range t.Series {
			t.Series[i].Points = []TrendPoint{}
		}

		return "The points of this chart are left out."
	}
	together := (longest + most - 1) / most
	for i := range t.Series {
		points := []TrendPoint{}
		for some := range slices.Chunk(t.Series[i].Points, together) {
			points = append(points, merged(some))
		}
		t.Series[i].Points = points
	}
	how := "with their average, lowest and highest"
	if t.Kind == "use" {
		how = "added"
	}

	return "Each point here is " + strconv.Itoa(together) + " points of the chart together, " + how + "."
}

func merged(points []TrendPoint) TrendPoint {
	one, sum, counted := TrendPoint{At: points[0].At, Use: points[0].Use}, 0.0, 0.0
	for _, point := range points {
		one.Cut = one.Cut || point.Cut
		if point.Value != nil {
			sum, counted = sum+*point.Value, counted+1
		}
		if point.Lowest != nil && (one.Lowest == nil || *point.Lowest < *one.Lowest) {
			one.Lowest = point.Lowest
		}
		if point.Highest != nil && (one.Highest == nil || *point.Highest > *one.Highest) {
			one.Highest = point.Highest
		}
	}
	if counted > 0 {
		if !one.Use {
			sum /= counted
		}
		one.Value = tidied(&sum)
	}

	return one
}

// AgentSave is `save_report`.
func AgentSave(ctx context.Context, in *access.Context, portal string, arguments *php.Object) (*devices.AgentResult, *devices.AgentRefusal, error) {
	if !mayList(in) {
		return nil, &devices.AgentRefusal{Denied: true}, nil
	}
	if refused := unknownArguments(arguments, "report_uuid", "revision", "edition_uuid", "period", "definition", "texts"); refused != nil {
		return nil, refused, nil
	}
	if invalid := rules.Validate(arguments, [][2]string{{"report_uuid", "nullable|uuid"}, {"revision", "required_with:report_uuid|nullable|integer|min:1"},
		{"edition_uuid", "nullable|uuid"}, {"period", "nullable|array"}, {"definition", "required_without:report_uuid|nullable|array"}, {"texts", "nullable|array"}}); invalid.Any() {
		return nil, &devices.AgentRefusal{Invalid: invalid}, nil
	}
	var (
		report, saved int64
		asked         *change
		refused       *devices.AgentRefusal
		err           error
	)
	if arguments.Values["report_uuid"] == nil {
		report, saved, refused, err = createFor(ctx, in, arguments)
	} else {
		report, saved, asked, refused, err = changeFor(ctx, in, arguments)
	}
	if err != nil || refused != nil {
		return nil, refused, err
	}
	if err := waited(ctx, saved); err != nil {
		return nil, nil, err
	}
	row, err := db.SelectOne[reportRow](ctx, selectReports+` where r.id = ?`, report)
	if err != nil {
		return nil, nil, err
	}
	one, err := edition(ctx, report, `e.id = ?`, saved)
	if err != nil {
		return nil, nil, err
	}
	if one == nil {
		return nil, &devices.AgentRefusal{NotFound: true}, nil
	}
	data := ordered("report", ordered("uuid", row.UUID, "title", row.Title, "revision", php.Int(row.Revision), "private", !row.Shared), "created", asked == nil)
	if asked != nil && len(asked.replaced) > 0 {
		replaced, err := decoded(asked.replaced)
		if err != nil {
			return nil, nil, err
		}
		data.Set("replaced", replaced)
	}

	can, err := abilitiesOf(ctx, in, &row)
	if err != nil {
		return nil, nil, err
	}

	return shownFor(ctx, in, portal, &row, one, can, "", data)
}

func unknownArguments(arguments *php.Object, known ...string) *devices.AgentRefusal {
	invalid := &api.Invalid{}
	for _, name := range arguments.Keys {
		if !slices.Contains(known, name) {
			invalid.Add(name, noField)
		}
	}
	if !invalid.Any() {
		return nil
	}

	return refusedFor(invalid)
}

// refusedFor is what is wrong with what an agent sent. A field nobody asked for, such as a value
// for a figure, has a code of its own (FR-025).
func refusedFor(invalid *api.Invalid) *devices.AgentRefusal {
	fields, details := []string{}, php.NewObject()
	for _, field := range invalid.Fields() {
		messages := php.List{}
		for _, message := range invalid.Messages(field) {
			messages = append(messages, message)
			if message == noValues || message == noField {
				fields = append(fields, "`"+field+"`")
			}
		}
		details.Set(field, messages)
	}
	refused := &devices.AgentRefusal{Status: http.StatusUnprocessableEntity, Code: "invalid", Message: "Nothing was saved. The details say what to correct.", Details: details}
	if len(fields) > 0 {
		refused.Code = "values_not_accepted"
		refused.Message = "Nothing was saved. Figures are calculated from the readings you name. Remove " + listedWords(fields[:min(len(fields), 5)]) + "."
	}

	return refused
}

// refusedBy turns the answer of a portal save into one for an agent.
func refusedBy(answer *web.Response) *devices.AgentRefusal {
	said := struct {
		Message string
		Errors  json.RawMessage
	}{}
	_ = json.Unmarshal(answer.Body, &said)
	switch {
	case answer.Status == http.StatusConflict && said.Message == periodTaken:
		return refusal(http.StatusConflict, "period_exists", "This report already has an edition for this period. Leave period out and name that edition with edition_uuid, or name another period.")
	case answer.Status == http.StatusConflict && said.Message == alreadyIssued:
		return refusal(http.StatusConflict, "issued", "This edition is issued and does not change. The person can correct it in the portal.")
	case answer.Status == http.StatusConflict:
		return refusal(http.StatusConflict, "outdated", "The report changed since you read it. Read it again with get_report, then make your change on what it says now.")
	case answer.Status == http.StatusNotFound:
		return &devices.AgentRefusal{NotFound: true}
	case answer.Status == http.StatusForbidden:
		return &devices.AgentRefusal{Denied: true}
	}
	invalid := &api.Invalid{}
	if read, ok := php.Decode(said.Errors); ok {
		if errors, isObject := php.ObjectOf(read); isObject {
			for _, field := range errors.Keys {
				messages, _ := errors.Values[field].(php.List)
				for _, message := range messages {
					at := field
					if field == "starts_on" || field == "ends_on" {
						at = "period." + field
					}
					invalid.Add(at, rules.String(message))
				}
			}
		}
	}

	return refusedFor(invalid)
}

// claims refuses a figure in a title or a name an agent sets: they stay for every period, and
// nobody would hold them against the figures. What the definition itself says may be in them: a
// limit, a target, a price, and what a place of the organization is called.
func claims(ctx context.Context, in *access.Context, definition, before *Definition) (*devices.AgentRefusal, error) {
	given := &figures.Known{Units: figures.CommonUnits}
	for _, measure := range definition.Measures {
		if measure.Limit != nil {
			given.Numbers = append(given.Numbers, measure.Limit.Value)
		}
		if measure.Price != nil {
			given.Numbers = append(given.Numbers, measure.Price.Amount)
		}
	}
	for _, target := range definition.Targets {
		if target.Value != nil {
			given.Numbers = append(given.Numbers, *target.Value)
		}
	}
	invalid, stays := &api.Invalid{}, map[string]bool{}
	if before != nil {
		before.names(func(_, words string) { stays[words] = true })
	}
	claimed := map[string]string{}
	definition.names(func(field, words string) {
		if stays[words] {
			return
		}
		for _, one := range figures.In(words, given.Units, false) {
			if !given.Holds(one) {
				claimed[field] = words
				invalid.Add("definition."+field, "Leave "+one.Text+" out: titles and names stay for every period. Say it in the message of a page.")

				return
			}
		}
	})
	if !invalid.Any() {
		return nil, nil
	}
	places, err := db.Select[string](ctx, `select name from public.entities where organization_id = ? and name = any(?)`, in.OrganizationID, slices.Collect(maps.Values(claimed)))
	if err != nil {
		return nil, err
	}
	refused := &api.Invalid{}
	for _, field := range invalid.Fields() {
		if !slices.Contains(places, claimed[strings.TrimPrefix(field, "definition.")]) {
			refused.Add(field, invalid.Messages(field)[0])
		}
	}
	if !refused.Any() {
		return nil, nil
	}

	return refusedFor(refused), nil
}

// names are the words of a definition that stand on its pages, each with its field.
func (d *Definition) names(each func(field, words string)) {
	each("title", d.Title)
	if d.Subtitle != nil {
		each("subtitle", *d.Subtitle)
	}
	for i, group := range d.Groups {
		each("groups."+strconv.Itoa(i)+".name", group.Name)
	}
	for i, measure := range d.Measures {
		each("measures."+strconv.Itoa(i)+".name", measure.Name)
	}
	for i, page := range d.Pages {
		at := "pages." + strconv.Itoa(i)
		if page.Figures != nil {
			for j, one := range page.Figures.Items {
				if one.Label != nil {
					each(at+".items."+strconv.Itoa(j)+".label", *one.Label)
				}
			}
		}
		if page.Comparison != nil {
			for j, one := range page.Comparison.Columns {
				if one.Label != nil {
					each(at+".columns."+strconv.Itoa(j)+".label", *one.Label)
				}
			}
		}
	}
}

// createFor saves a new report with its first draft, private to the person.
func createFor(ctx context.Context, in *access.Context, arguments *php.Object) (report, first int64, refused *devices.AgentRefusal, err error) {
	if !in.Can(authorization.ReportCreate) || !in.Can(authorization.DeviceView) {
		return 0, 0, &devices.AgentRefusal{Denied: true}, nil
	}
	if arguments.Values["edition_uuid"] != nil {
		return 0, 0, invalidAt("edition_uuid", "Name the report with report_uuid and revision to change one of its drafts."), nil
	}
	asked, isPeriod := php.ObjectOf(arguments.Values["period"])
	if !isPeriod {
		return 0, 0, invalidAt("period", "Name the period of the first edition with starts_on and ends_on."), nil
	}
	definition, answer, err := checked(ctx, in, arguments.Values["definition"], nil)
	if err != nil {
		return 0, 0, nil, err
	}
	if answer != nil {
		return 0, 0, refusedBy(answer), nil
	}
	if refused, err := claims(ctx, in, definition, nil); err != nil || refused != nil {
		return 0, 0, refused, err
	}
	definition.setBy(AgentOrigin, nil)
	zone, err := zoneOf(ctx, in.OrganizationID, definition)
	if err != nil {
		return 0, 0, nil, err
	}
	period, answer := periodOf(ctx, asked, definition.Period.Unit, zone)
	if answer != nil {
		return 0, 0, refusedBy(answer), nil
	}
	texts := Texts{}
	if arguments.Values["texts"] != nil {
		sent, err := texts.with(arguments.Values["texts"])
		if err != nil {
			return 0, 0, nil, err
		}
		read, invalid := textsFrom(sent, definition, period, texts)
		if !invalid.Any() {
			err = listedHere(ctx, in.OrganizationID, definition, read, texts, invalid)
		}
		if err != nil {
			return 0, 0, nil, err
		}
		if invalid.Any() {
			return 0, 0, refusedFor(invalid), nil
		}
		read.setBy(AgentOrigin, texts)
		texts = read
	}
	origin := AgentOrigin
	err = db.Transaction(ctx, func(ctx context.Context) error {
		report, first, err = create(ctx, in, definition, period, zone, texts, &origin)

		return err
	})
	if answer := input.AnswerOf(err); answer != nil {
		return 0, 0, refusedBy(answer), nil
	}

	return report, first, nil, err
}

// changeFor saves a change of a report and one draft of it.
func changeFor(ctx context.Context, in *access.Context, arguments *php.Object) (id, draftID int64, asked *change, refused *devices.AgentRefusal, err error) {
	report, can, err := reportFor(ctx, in, strings.ToLower(rules.String(arguments.Values["report_uuid"])))
	switch {
	case err != nil:
		return 0, 0, nil, nil, err
	case report == nil:
		return 0, 0, nil, &devices.AgentRefusal{NotFound: true}, nil
	case !can.Edit:
		return 0, 0, nil, &devices.AgentRefusal{Denied: true}, nil
	case arguments.Values["period"] != nil:
		return prepareFor(ctx, in, report.ID, arguments)
	}
	editions, err := db.Select[editionRow](ctx, selectEditions+` where e.report_id = ?`+latestFirst, report.ID)
	if err != nil {
		return 0, 0, nil, nil, err
	}
	named, refused := draftFor(editions, arguments)
	if refused != nil {
		return 0, 0, nil, refused, nil
	}
	origin, fields := AgentOrigin, php.NewObject()
	fields.Set("texts", arguments.Values["texts"])
	asked = &change{revision: int(rules.Whole(arguments.Values["revision"])), document: arguments.Values["definition"], edition: &named, fields: fields, origin: &origin}
	if asked.document != nil && report.Revision == asked.revision {
		before, err := report.definition()
		if err != nil {
			return 0, 0, nil, nil, err
		}
		if definition, invalid := parse(asked.document, "definition"); !invalid.Any() {
			if refused, err := claims(ctx, in, definition, before); err != nil || refused != nil {
				return 0, 0, nil, refused, err
			}
		}
	}
	var saved *int64
	err = db.Transaction(ctx, func(ctx context.Context) (err error) {
		saved, err = save(ctx, in, report.ID, asked)

		return err
	})
	if answer := input.AnswerOf(err); answer != nil {
		return 0, 0, nil, refusedBy(answer), nil
	}
	if err != nil {
		return 0, 0, nil, nil, err
	}

	return report.ID, *saved, asked, nil, nil
}

// prepareFor makes the draft of another period of a report, with what else the save changes.
func prepareFor(ctx context.Context, in *access.Context, id int64, arguments *php.Object) (report, draftID int64, asked *change, refused *devices.AgentRefusal, err error) {
	period, isPeriod := php.ObjectOf(arguments.Values["period"])
	switch {
	case !isPeriod:
		return 0, 0, nil, invalidAt("period", "Name the period with starts_on and ends_on."), nil
	case arguments.Values["edition_uuid"] != nil:
		return 0, 0, nil, invalidAt("edition_uuid", "Leave this out with period, which makes a new draft."), nil
	}
	origin, fields := AgentOrigin, php.NewObject()
	fields.Set("texts", arguments.Values["texts"])
	asked = &change{revision: int(rules.Whole(arguments.Values["revision"])), document: arguments.Values["definition"], fields: fields, origin: &origin}
	err = db.Transaction(ctx, func(ctx context.Context) error {
		held, err := lockedReport(ctx, id)
		if err != nil {
			return err
		}
		if held.Revision != asked.revision {
			return input.Refuse(api.Message(http.StatusConflict, stale))
		}
		if asked.document != nil {
			definition, invalid := parse(asked.document, "definition")
			if invalid.Any() {
				return input.Refuse(invalid.Response())
			}
			if refused, err = claims(ctx, in, definition, held.definition); err != nil {
				return err
			} else if refused != nil {
				return errRefused
			}
			// The period is one of the report as it will be.
			held.definition = definition
		}
		if draftID, err = held.prepare(ctx, in, period, &origin); err != nil || asked.document == nil && fields.Values["texts"] == nil {
			return err
		}
		made, err := edition(ctx, id, `e.id = ?`, draftID)
		if err != nil {
			return err
		}
		asked.edition = &made.UUID
		_, err = save(ctx, in, id, asked)

		return err
	})
	if refused != nil {
		return 0, 0, nil, refused, nil
	}
	if answer := input.AnswerOf(err); answer != nil {
		return 0, 0, nil, refusedBy(answer), nil
	}

	return id, draftID, asked, nil, err
}

// errRefused undoes a transaction whose refusal is already known.
var errRefused = errors.New("refused")

// draftFor is the draft an AI changes: the one it names, or the only one there is.
func draftFor(editions []editionRow, arguments *php.Object) (string, *devices.AgentRefusal) {
	drafts := slices.DeleteFunc(slices.Clone(editions), func(one editionRow) bool { return one.State != draft })
	named, isNamed := uuid(arguments.Values["edition_uuid"])
	switch {
	case isNamed:
		if !slices.ContainsFunc(editions, func(one editionRow) bool { return one.UUID == named }) {
			return "", invalidAt("edition_uuid", "This report has no such edition.")
		}
	case len(drafts) == 0:
		return "", refusal(http.StatusConflict, "issued", "Every edition of this report is issued, and an issued edition does not change. Give period to prepare another one. The person can correct an issued edition in the portal.")
	case len(drafts) > 1:
		listed := php.List{}
		for i := range drafts {
			listed = append(listed, editionFor(&drafts[i]))
		}
		which := refusal(http.StatusConflict, "choose_edition", "This report has "+strconv.Itoa(len(drafts))+" drafts. Name one with edition_uuid.")
		which.Details = ordered("drafts", listed)

		return "", which
	default:
		named = drafts[0].UUID
	}

	return named, nil
}

// waited waits a while for the figures of a draft that was just saved.
func waited(ctx context.Context, draftID int64) error {
	return whileReading(ctx, `exists (select 1 from public.report_editions e where e.calculation_id = c.id and e.id = ?)`, draftID)
}

// whileReading waits a while for a calculation.
func whileReading(ctx context.Context, which string, of any) error {
	began := time.Now()
	for {
		reading, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.report_calculations c where `+which+` and c.status in ('queued', 'running'))`, of)
		if err != nil || !reading || time.Since(began) > WaitForFigures {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}
