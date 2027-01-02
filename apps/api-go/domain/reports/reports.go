package reports

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/sharing"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// Person is somebody a report names.
type Person struct {
	UserID int64  `json:"user_id"`
	Name   string `json:"name"`
}

type reportRow struct {
	ID   int64
	UUID string
	// OrganizationID is for work that nobody asked for in a request.
	OrganizationID int64
	Title          string
	Definition     string
	Revision       int
	Access         string
	// Shared is whether somebody beside the author and those who manage reports may open it.
	Shared      bool
	CreatedBy   *int64
	AuthorName  *string
	UpdatedBy   *int64
	UpdaterName *string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

const selectReports = `select r.id, r.uuid::text as uuid, r.organization_id, r.title, r.definition::text as definition, r.revision, r.access,
		(r.access = 'organization' or exists (select 1 from public.report_shares share where share.report_id = r.id)) as shared, r.created_by, author.name as author_name,
		r.updated_by, updater.name as updater_name, r.created_at, r.updated_at
	  from public.reports r
	  left join public.users author on author.id = r.created_by
	  left join public.users updater on updater.id = r.updated_by`

func person(id *int64, name *string) *Person {
	if id == nil || name == nil {
		return nil
	}

	return &Person{*id, *name}
}

func (r reportRow) definition() (*Definition, error) {
	definition := &Definition{}

	return definition, json.Unmarshal([]byte(r.Definition), definition)
}

type editionRow struct {
	ID         int64
	UUID       string
	ReportID   int64
	StartsOn   time.Time
	EndsOn     time.Time
	Timezone   string
	Version    int
	State      string
	Texts      string
	Replaced   bool
	IssuedAt   *time.Time
	IssuedBy   *int64
	IssuerName *string
	UpdatedAt  time.Time
	// CalculationID is the calculation whose figures a draft shows.
	CalculationID *string
	// PreparedBySchedule is whether a schedule began it or read its figures.
	PreparedBySchedule bool
	// IssuedAutomatically is whether a schedule issued it, and HeldMessage why it did not.
	IssuedAutomatically bool
	HeldReason          *string
	HeldMessage         *string
}

const (
	draft  = "draft"
	issued = "issued"
)

const selectEditions = `select e.id, e.uuid::text as uuid, e.report_id, e.starts_on, e.ends_on, e.timezone, e.version, e.state, e.texts::text as texts,
		exists (select 1 from public.report_editions later where later.report_id = e.report_id and later.starts_on = e.starts_on
			and later.ends_on = e.ends_on and later.version > e.version and later.state = 'issued') as replaced,
		e.issued_at, e.issued_by, issuer.name as issuer_name, e.updated_at, e.calculation_id::text as calculation_id, e.prepared_by_schedule, e.issued_automatically, e.held_reason, e.held_message
	  from public.report_editions e
	  left join public.users issuer on issuer.id = e.issued_by`

const latestFirst = ` order by e.starts_on desc, e.ends_on desc, e.version desc`

func (e editionRow) period() span { return span{e.StartsOn, e.EndsOn} }

func (e editionRow) texts() (Texts, error) {
	texts := Texts{}

	return texts, json.Unmarshal([]byte(e.Texts), &texts)
}

// Edition is one period of a report, as the report lists it.
type Edition struct {
	UUID     string `json:"uuid"`
	State    string `json:"state"`
	Version  int    `json:"version"`
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
	Timezone string `json:"timezone"`
	// Replaced is whether a later version of the same period was issued.
	Replaced  bool    `json:"replaced"`
	IssuedAt  *string `json:"issued_at"`
	IssuedBy  *Person `json:"issued_by"`
	UpdatedAt string  `json:"updated_at"`
	// Automatic is whether a schedule issued it without review.
	Automatic bool `json:"automatic"`
	// Held is why a draft that should have been sent by itself waits.
	Held *Held `json:"held"`
}

// Held is why.
type Held struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e editionRow) shown() Edition {
	shown := Edition{UUID: e.UUID, State: e.State, Version: e.Version, StartsOn: e.StartsOn.Format(day), EndsOn: e.EndsOn.Format(day), Timezone: e.Timezone,
		Replaced: e.Replaced, IssuedAt: api.TimeOrNull(e.IssuedAt), IssuedBy: person(e.IssuedBy, e.IssuerName), UpdatedAt: api.Time(e.UpdatedAt), Automatic: e.IssuedAutomatically}
	if e.HeldReason != nil && e.State == draft {
		shown.Held = &Held{*e.HeldReason, *e.HeldMessage}
	}

	return shown
}

// NextPeriod is the period after the latest edition.
type NextPeriod struct {
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
	// Over is whether it has ended, so that its figures are final.
	Over bool `json:"over"`
}

// Report is a report with its editions, without what they hold.
type Report struct {
	UUID     string `json:"uuid"`
	Title    string `json:"title"`
	Revision int    `json:"revision"`
	// Definition is null for somebody who may not change the report: it may be ahead of what
	// was issued.
	Definition json.RawMessage `json:"definition"`
	Shared     bool            `json:"shared"`
	Editions   []Edition       `json:"editions"`
	// Next is the period that can be prepared, null while it has not begun, and for somebody who
	// may not prepare it.
	Next *NextPeriod `json:"next_period"`
	// Schedule is when it is prepared by itself, null when it is not, and for somebody who may not
	// change that.
	Schedule  *NextRun  `json:"schedule"`
	Abilities Abilities `json:"abilities"`
	Author    *Person   `json:"author"`
	UpdatedBy *Person   `json:"updated_by"`
	CreatedAt string    `json:"created_at"`
	UpdatedAt string    `json:"updated_at"`
}

// shown is the report as the API shows it.
func (r reportRow) shown(ctx context.Context, can Abilities) (*Report, error) {
	editions, err := db.Select[editionRow](ctx, selectEditions+` where e.report_id = ?`+latestFirst, r.ID)
	if err != nil {
		return nil, err
	}
	shown := &Report{UUID: r.UUID, Title: r.Title, Revision: r.Revision, Shared: r.Shared, Editions: []Edition{}, Abilities: can,
		Author: person(r.CreatedBy, r.AuthorName), UpdatedBy: person(r.UpdatedBy, r.UpdaterName), CreatedAt: api.Time(r.CreatedAt), UpdatedAt: api.Time(r.UpdatedAt)}
	for _, edition := range editions {
		if readable(&edition, can) {
			shown.Editions = append(shown.Editions, edition.shown())
		}
	}
	schedules, err := schedulesOf(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	shown.Schedule = schedules[r.ID].summary(can)
	if !can.Edit {
		return shown, nil
	}
	definition, err := r.definition()
	if err != nil {
		return nil, err
	}
	// Written from the types, whose fields stay in the order the contract has them.
	if shown.Definition, err = json.Marshal(definition); err != nil {
		return nil, err
	}
	shown.Next, err = nextOf(ctx, editions, definition.Period.Unit)

	return shown, err
}

// ListedPeriod is a period of a report in the list.
type ListedPeriod struct {
	UUID     string `json:"uuid"`
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
}

// ListedReport is a report in the list.
type ListedReport struct {
	UUID         string         `json:"uuid"`
	Title        string         `json:"title"`
	Author       *Person        `json:"author"`
	LatestIssued *ListedPeriod  `json:"latest_issued"`
	Drafts       []ListedPeriod `json:"drafts"`
	// Held is why the latest draft that should have been sent by itself waits.
	Held      *Held     `json:"held"`
	Shared    bool      `json:"shared"`
	OpenTo    OpenTo    `json:"open_to"`
	Schedule  *NextRun  `json:"schedule"`
	Abilities Abilities `json:"abilities"`
	UpdatedAt string    `json:"updated_at"`
}

// OpenTo is who can open a report beside its author and those who manage reports.
type OpenTo struct {
	Everyone bool `json:"everyone"`
	People   int  `json:"people"`
	Roles    int  `json:"roles"`
}

const newestFirst = `r.updated_at desc, r.id desc`

// mayList is whether the person may look for reports at all.
func mayList(in *access.Context) bool {
	return in.Can(authorization.ReportManage) || in.Can(authorization.ReportCreate) || in.Can(authorization.ReportView)
}

// openedBy are the reports the person may open, some of them, and how many there are.
func openedBy(ctx context.Context, in *access.Context, search, order string, limit, skip int) ([]reportRow, int, error) {
	where, args := `r.organization_id = ?`, []any{in.OrganizationID}
	if !in.Can(authorization.ReportManage) {
		// As abilitiesWith says it.
		where += ` and (r.created_by = ? and ? or ? and (r.access = 'organization' or exists (
			select 1 from public.report_shares share where share.report_id = r.id and ` + sharing.Mine + `)))`
		args = append(append(args, in.User.ID, in.Can(authorization.ReportCreate), in.Can(authorization.ReportView)), sharing.MineArgs(in)...)
	}
	if words := strings.TrimSpace(search); words != "" {
		where += ` and (r.title ilike ? or author.name ilike ?)`
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(words) + "%"
		args = append(args, like, like)
	}
	total, err := db.SelectOne[int](ctx, `select count(*) from public.reports r left join public.users author on author.id = r.created_by where `+where, args...)
	if err != nil {
		return nil, 0, err
	}
	found, err := db.Select[reportRow](ctx, selectReports+` where `+where+` order by `+order+` limit ? offset ?`, append(args, limit, skip)...)

	return found, total, err
}

// Index answers GET /v1/organizations/{organization}/reports: the reports the person may open.
func Index(r *web.Request) *web.Response {
	ctx := r.Context()
	in := access.In(ctx)
	if !mayList(in) {
		return api.Message(http.StatusForbidden, "")
	}
	query, fields := api.Query(r), php.NewObject()
	for _, name := range []string{"search", "sort", "page", "per_page"} {
		if value, sent := query[name]; sent {
			fields.Set(name, rules.From(value))
		}
	}
	if invalid := rules.Validate(fields, [][2]string{{"search", "sometimes|nullable|string|max:255"}, {"sort", "sometimes|in:title,-title,updated_at,-updated_at"},
		{"page", "sometimes|integer|min:1"}, {"per_page", "sometimes|integer|min:1|max:100"}}); invalid.Any() {
		return invalid.Response()
	}
	order := map[string]string{"title": `lower(r.title), r.id`, "-title": `lower(r.title) desc, r.id desc`, "updated_at": `r.updated_at, r.id`}[rules.String(fields.Values["sort"])]
	if order == "" {
		order = newestFirst
	}
	page, perPage := 1, defaultPerPage
	if asked, sent := fields.Get("page"); sent {
		page = int(min(rules.Whole(asked), math.MaxInt32))
	}
	if asked, sent := fields.Get("per_page"); sent {
		perPage = int(rules.Whole(asked))
	}
	found, total, err := openedBy(ctx, in, rules.String(fields.Values["search"]), order, perPage, (page-1)*perPage)
	if err != nil {
		return web.Fail(err)
	}
	listed, err := listed(ctx, in, found)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": listed, "meta": map[string]any{"current_page": page, "last_page": max(1, (total+perPage-1)/perPage), "total": total}})
}

func idsOf(found []reportRow) []int64 {
	ids := make([]int64, len(found))
	for i, report := range found {
		ids[i] = report.ID
	}

	return ids
}

// listed are the reports with their open drafts and the period issued last.
func listed(ctx context.Context, in *access.Context, found []reportRow) ([]ListedReport, error) {
	ids := idsOf(found)
	levels, err := shares.Levels(ctx, in, ids...)
	if err != nil {
		return nil, err
	}
	schedules, err := schedulesOf(ctx, ids...)
	if err != nil {
		return nil, err
	}
	shown, at := make([]ListedReport, len(found)), map[int64]int{}
	for i, report := range found {
		at[report.ID] = i
		shown[i] = ListedReport{UUID: report.UUID, Title: report.Title, Author: person(report.CreatedBy, report.AuthorName), Drafts: []ListedPeriod{}, Shared: report.Shared, OpenTo: OpenTo{Everyone: report.Access == "organization"},
			Abilities: abilitiesWith(in, &report, levels[report.ID]), UpdatedAt: api.Time(report.UpdatedAt)}
		shown[i].Schedule = schedules[report.ID].summary(shown[i].Abilities)
	}
	opened, err := db.Select[struct {
		ReportID      int64
		People, Roles int
	}](ctx, `select report_id, count(user_id) as people, count(role_id) as roles from public.report_shares where report_id = any(?) group by report_id`, ids)
	if err != nil {
		return nil, err
	}
	for _, one := range opened {
		if to := &shown[at[one.ReportID]].OpenTo; !to.Everyone {
			to.People, to.Roles = one.People, one.Roles
		}
	}
	editions, err := db.Select[editionRow](ctx, selectEditions+` where e.report_id = any(?)`+latestFirst, ids)
	if err != nil {
		return nil, err
	}
	for _, edition := range editions {
		one := &shown[at[edition.ReportID]]
		period := ListedPeriod{edition.UUID, edition.StartsOn.Format(day), edition.EndsOn.Format(day)}
		switch {
		case !readable(&edition, one.Abilities):
		case edition.State == draft:
			one.Drafts = append(one.Drafts, period)
			if one.Held == nil {
				one.Held = edition.shown().Held
			}
		case one.LatestIssued == nil:
			one.LatestIssued = &period
		}
	}

	return shown, nil
}

// Show answers GET /v1/organizations/{organization}/reports/{report}.
func Show(r *web.Request) *web.Response {
	_, report, can, refused := opened(r)
	if refused != nil {
		return refused
	}
	shown, err := report.shown(r.Context(), can)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": shown})
}

// editionOf is the path's edition of the report, or nil where the person may not see it: a draft is
// for those who may edit it.
func editionOf(r *web.Request, report *reportRow, can Abilities) (*editionRow, error) {
	bound := access.In(r.Context()).BoundAt("edition")
	if bound == nil {
		return nil, nil
	}

	found, err := edition(r.Context(), report.ID, `e.id = ?`, bound.ID)
	if err != nil || found == nil || !readable(found, can) {
		return nil, err
	}

	return found, nil
}

// edition is the report's edition that matches the condition, or nil.
func edition(ctx context.Context, report int64, condition string, args ...any) (*editionRow, error) {
	found, err := db.Select[editionRow](ctx, selectEditions+` where e.report_id = ? and `+condition, append([]any{report}, args...)...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// ShowEdition answers GET /v1/organizations/{organization}/reports/{report}/editions/{edition}.
func ShowEdition(r *web.Request) *web.Response {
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
	shown, err := found.opened(r.Context(), in, report)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": shown})
}
