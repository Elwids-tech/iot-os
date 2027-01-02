package reports

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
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

// The schedule of a report (US6, FR-040, research R13): the day and the time at which the draft of
// a period that is over is prepared. due.go does it, and notices.go tells its owner.

const (
	firstDay        = "first_day"
	firstWorkingDay = "first_working_day"
	beforeMeeting   = "before_meeting"
	everyDay        = "every_day"
	mondayToFriday  = "monday_to_friday"
)

// runDays are the days a report with periods of a unit can be prepared on, the usual one first.
// For a daily report they are the days it is about.
func runDays(unit string) []string {
	switch unit {
	case oneDay:
		return []string{everyDay, mondayToFriday}
	case "week":
		// It is Monday, a working day.
		return []string{firstDay}
	case chosenDates:
		return []string{firstWorkingDay, firstDay}
	}

	return []string{firstWorkingDay, firstDay, beforeMeeting}
}

// Meeting is a day of every month, such as the second Thursday, and how long before it the draft
// is wanted.
type Meeting struct {
	Week              string `json:"week"`
	Weekday           string `json:"weekday"`
	WorkingDaysBefore int    `json:"working_days_before"`
}

var (
	weeks    = []string{"first", "second", "third", "fourth", "last"}
	weekdays = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}
)

// in is the day of the meeting in the month of a day.
func (m Meeting) in(month time.Time) time.Time {
	first := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	ahead := (slices.Index(weekdays, m.Weekday) - int(first.Weekday()) + 7) % 7
	on := first.AddDate(0, 0, ahead+7*slices.Index(weeks, m.Week))
	if m.Week == "last" && on.Month() != first.Month() {
		on = on.AddDate(0, 0, -7)
	}

	return on
}

// atWork is whether a day is one of Monday to Friday. The platform knows no public holidays.
func atWork(on time.Time) bool {
	return on.Weekday() != time.Saturday && on.Weekday() != time.Sunday
}

// timing is when a report is prepared.
type timing struct {
	day     string
	meeting *Meeting
	// at is a time of the day, `08:00`.
	at string
	// automatic is whether editions are issued and sent without review.
	automatic bool
}

// covers is whether the schedule prepares the period: a report for Monday to Friday has no edition
// about a Sunday.
func (t timing) covers(period span) bool { return t.day != mondayToFriday || atWork(period.first) }

// next is the first period after another that the schedule prepares.
func (t timing) next(period span, unit string) span {
	next := period.after(unit)
	for !t.covers(next) {
		next = next.after(unit)
	}

	return next
}

// runsAt is when a period is prepared: never before the first day after it. early is whether the
// day before the meeting would have been.
func (t timing) runsAt(period span, zone *time.Location) (at time.Time, early bool) {
	over := period.last.AddDate(0, 0, 1)
	on := over
	switch t.day {
	case firstWorkingDay:
		for !atWork(on) {
			on = on.AddDate(0, 0, 1)
		}
	case beforeMeeting:
		on = t.meeting.in(over)
		for left := t.meeting.WorkingDaysBefore; left > 0; {
			if on = on.AddDate(0, 0, -1); atWork(on) {
				left--
			}
		}
		if early = on.Before(over); early {
			on = over
		}
	}
	clock, _ := time.Parse("15:04", t.at)
	at = time.Date(on.Year(), on.Month(), on.Day(), clock.Hour(), clock.Minute(), 0, 0, zone)
	// Where the clocks change at midnight, the day may begin later than the time that was chosen.
	if _, ends := period.moments(zone); at.Before(ends) {
		at = ends
	}

	return at, early
}

// run is one period with the moment it is prepared.
type run struct {
	period span
	at     time.Time
	early  bool
}

// upcoming are the next runs after a moment. Chosen dates go on from the latest edition; the other
// periods are those of the calendar.
func (t timing) upcoming(latest span, unit string, zone *time.Location, now time.Time, count int) []run {
	period := latest
	if unit != chosenDates {
		local := now.In(zone)
		// The period before may still be to come: it is over, and its day is not there yet.
		period = around(time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC), unit).before(unit, "previous")
	}
	if !t.covers(period) {
		period = t.next(period, unit)
	}
	var found []run
	for ; len(found) < count; period = t.next(period, unit) {
		if at, early := t.runsAt(period, zone); at.After(now) {
			found = append(found, run{period, at, early})
		}
	}

	return found
}

type scheduleRow struct {
	ReportID     int64
	Day          string
	Meeting      *string
	AtTime       string
	Timezone     string
	OwnerID      *int64
	OwnerName    *string
	NextStartsOn time.Time
	NextEndsOn   time.Time
	NextRunAt    time.Time
	PausedReason *string
	Automatic    bool
}

func (s scheduleRow) timing() (timing, error) {
	t := timing{day: s.Day, at: s.AtTime}
	if s.Meeting != nil {
		t.meeting = &Meeting{}

		return t, json.Unmarshal([]byte(*s.Meeting), t.meeting)
	}

	return t, nil
}

func (s scheduleRow) next() span { return span{s.NextStartsOn, s.NextEndsOn} }

func schedulesOf(ctx context.Context, reports ...int64) (map[int64]*scheduleRow, error) {
	found, err := db.Select[scheduleRow](ctx, `select s.report_id, s.day, s.meeting::text as meeting, s.at_time, s.timezone, s.owner_id, owner.name as owner_name, s.next_starts_on, s.next_ends_on,
			s.next_run_at, s.paused_reason, s.automatic
		  from public.report_schedules s left join public.users owner on owner.id = s.owner_id
		 where s.report_id = any(?)`, reports)
	if err != nil {
		return nil, err
	}
	rows := map[int64]*scheduleRow{}
	for i := range found {
		rows[found[i].ReportID] = &found[i]
	}

	return rows, nil
}

// NextRun is when a report is prepared next, as the report and the list say it.
type NextRun struct {
	// At is null while the schedule is paused.
	At       *string `json:"at"`
	Timezone string  `json:"timezone"`
	Paused   bool    `json:"paused"`
}

// summary is null without a schedule, and for somebody who may not change it.
func (s *scheduleRow) summary(can Abilities) *NextRun {
	if s == nil || !can.Schedule {
		return nil
	}
	if s.PausedReason != nil {
		return &NextRun{Timezone: s.Timezone, Paused: true}
	}

	return &NextRun{At: new(api.Time(s.NextRunAt)), Timezone: s.Timezone}
}

// Upcoming is a period that will be prepared.
type Upcoming struct {
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
	At       string `json:"at"`
	// Early is whether the chosen day before the meeting is one before the period is over.
	Early bool `json:"early"`
}

// Paused is why nothing is prepared until somebody saves the schedule again.
type Paused struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Schedule is a report's schedule.
type Schedule struct {
	Day      string     `json:"day"`
	Meeting  *Meeting   `json:"meeting"`
	AtTime   string     `json:"at_time"`
	Timezone string     `json:"timezone"`
	Owner    *Person    `json:"owner"`
	Upcoming []Upcoming `json:"upcoming"`
	Paused   *Paused    `json:"paused"`
	// Automatic is whether editions are issued and sent without review.
	Automatic bool `json:"automatic"`
}

const (
	pausedByDrafts = "drafts"
	pausedByOwner  = "owner"
	// shownRuns is how many of the next runs are listed.
	shownRuns = 3
)

func pausedFor(reason string) *Paused {
	if reason == pausedByDrafts {
		return &Paused{reason, "It stopped because " + counted(maxDrafts, "draft") + " of this report wait. Issue or delete some, then start it again."}
	}

	return &Paused{reason, "It stopped because the person it was prepared for left, or may no longer see devices or change this report. Start it again to have it prepared for you."}
}

func listedRuns(runs []run) []Upcoming {
	listed := make([]Upcoming, len(runs))
	for i, one := range runs {
		listed[i] = Upcoming{one.period.first.Format(day), one.period.last.Format(day), api.Time(one.at), one.early}
	}

	return listed
}

// schedule is the report's as the API shows it, null when it has none.
func (r *reportRow) schedule(ctx context.Context) (*Schedule, error) {
	rows, err := schedulesOf(ctx, r.ID)
	if err != nil || rows[r.ID] == nil {
		return nil, err
	}
	row := rows[r.ID]
	when, err := row.timing()
	if err != nil {
		return nil, err
	}
	shown := &Schedule{Day: row.Day, Meeting: when.meeting, AtTime: row.AtTime, Timezone: row.Timezone, Owner: person(row.OwnerID, row.OwnerName), Upcoming: []Upcoming{}, Automatic: row.Automatic}
	if row.PausedReason != nil {
		shown.Paused = pausedFor(*row.PausedReason)

		return shown, nil
	}
	definition, err := r.definition()
	if err != nil {
		return nil, err
	}
	zone, err := time.LoadLocation(row.Timezone)
	if err != nil {
		return nil, err
	}
	period := row.next()
	for range shownRuns {
		at, early := when.runsAt(period, zone)
		shown.Upcoming = append(shown.Upcoming, listedRuns([]run{{period, at, early}})...)
		period = when.next(period, definition.Period.Unit)
	}

	return shown, nil
}

// planned is the path's report, for somebody who may have it prepared.
func planned(r *web.Request) (*access.Context, *reportRow, *web.Response) {
	in, report, can, refused := opened(r)
	if refused == nil && !can.Schedule {
		refused = api.Message(http.StatusForbidden, "")
	}

	return in, report, refused
}

func answerSchedule(ctx context.Context, report *reportRow) *web.Response {
	shown, err := report.schedule(ctx)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": shown})
}

// ShowSchedule answers GET …/reports/{report}/schedule.
func ShowSchedule(r *web.Request) *web.Response {
	_, report, refused := planned(r)
	if refused != nil {
		return refused
	}

	return answerSchedule(r.Context(), report)
}

// timingFrom reads the day and the time that were sent, which the report's periods must fit.
func timingFrom(r *web.Request, unit string) (timing, *web.Response) {
	fields, days := input.JSON(r), runDays(unit)
	written := [][2]string{{"day", "required|in:" + strings.Join(days, ",")}, {"at_time", "required|string|regex:/^([01][0-9]|2[0-3]):[0-5][0-9]$/"}, {"automatic", "sometimes|boolean"}}
	meets := fields.Values["day"] == beforeMeeting
	if meets {
		written = append(written, [2]string{"meeting", "required|array"}, [2]string{"meeting.week", "required|in:" + strings.Join(weeks, ",")},
			[2]string{"meeting.weekday", "required|in:" + strings.Join(weekdays, ",")}, [2]string{"meeting.working_days_before", "required|integer|between:1,10"})
	}
	if invalid := rules.Validate(fields, written); invalid.Any() {
		return timing{}, invalid.Response()
	}
	chosen := timing{day: rules.String(fields.Values["day"]), at: rules.String(fields.Values["at_time"]), automatic: rules.Truthy(fields.Values["automatic"])}
	if meets {
		meeting, _ := php.ObjectOf(fields.Values["meeting"])
		chosen.meeting = &Meeting{rules.String(meeting.Values["week"]), rules.String(meeting.Values["weekday"]), int(rules.Whole(meeting.Values["working_days_before"]))}
	}

	return chosen, nil
}

// plan is when a timing prepares the report next.
func (h *heldReport) plan(ctx context.Context, organization int64, when timing, count int) ([]run, string, error) {
	name, err := zoneOf(ctx, organization, h.definition)
	if err != nil {
		return nil, "", err
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		return nil, "", err
	}
	latest := span{}
	if len(h.editions) > 0 {
		latest = h.editions[0].period()
	}

	return when.upcoming(latest, h.definition.Period.Unit, zone, date.Now(ctx), count), name, nil
}

// failed answers with the refusal an error carries, else as a failure.
func failed(err error) *web.Response {
	if answer := input.AnswerOf(err); answer != nil {
		return answer
	}

	return web.Fail(err)
}

// PreviewSchedule answers POST …/reports/{report}/schedule/preview: what a schedule would prepare,
// before it is saved.
func PreviewSchedule(r *web.Request) *web.Response {
	in, report, refused := planned(r)
	if refused != nil {
		return refused
	}
	var runs []run
	var zone string
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		held, err := lockedReport(ctx, report.ID)
		if err != nil {
			return err
		}
		when, refused := timingFrom(r, held.definition.Period.Unit)
		if refused != nil {
			return input.Refuse(refused)
		}
		runs, zone, err = held.plan(ctx, in.OrganizationID, when, shownRuns)

		return err
	})
	if err != nil {
		return failed(err)
	}

	return web.JSON(map[string]any{"data": map[string]any{"timezone": zone, "upcoming": listedRuns(runs)}})
}

// SaveSchedule answers PUT …/reports/{report}/schedule. Whoever saves it is who the report is
// prepared for from then on. It begins with the next day that comes, also when it was paused:
// periods that went by meanwhile are prepared by hand.
func SaveSchedule(r *web.Request) *web.Response {
	in, report, refused := planned(r)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		held, err := lockedReport(ctx, report.ID)
		if err != nil {
			return err
		}
		when, refused := timingFrom(r, held.definition.Period.Unit)
		if refused != nil {
			return input.Refuse(refused)
		}
		runs, zone, err := held.plan(ctx, in.OrganizationID, when, 1)
		if err != nil {
			return err
		}
		meeting, err := when.encodedMeeting()
		if err != nil {
			return err
		}
		if when.automatic {
			if seen, err := personIssued(ctx, held.ID); err != nil || !seen {
				if err == nil {
					err = input.Refuse(api.Refused("automatic", needsAnIssued))
				}

				return err
			}
		}
		before, err := schedulesOf(ctx, held.ID)
		if err != nil {
			return err
		}
		was := before[held.ID] != nil && before[held.ID].Automatic
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `insert into public.report_schedules (report_id, day, meeting, at_time, timezone, owner_id, next_starts_on, next_ends_on, next_run_at, automatic, created_at, updated_at)
			values (?, ?, ?::jsonb, ?, ?, ?, ?::date, ?::date, ?, ?, ?, ?)
			on conflict (report_id) do update set day = excluded.day, meeting = excluded.meeting, at_time = excluded.at_time, timezone = excluded.timezone, owner_id = excluded.owner_id,
				next_starts_on = excluded.next_starts_on, next_ends_on = excluded.next_ends_on, next_run_at = excluded.next_run_at, paused_reason = null, automatic = excluded.automatic, updated_at = excluded.updated_at`,
			held.ID, when.day, meeting, when.at, zone, in.User.ID, runs[0].period.first.Format(day), runs[0].period.last.Format(day), runs[0].at, when.automatic, now, now); err != nil {
			return err
		}
		if was && !when.automatic {
			if err := held.leaveToReview(ctx); err != nil {
				return err
			}
		}
		if when.automatic && !was {
			// A draft that was prepared to be reviewed is not sent because of a choice made later.
			if _, err := db.Exec(ctx, `update public.report_editions set held_reason = ?, held_message = ?
				where report_id = ? and state = 'draft' and prepared_by_schedule and held_reason is null and told_at is null`, heldDraft, draftWasThere, held.ID); err != nil {
				return err
			}
		}
		details := map[string]any{"day": when.day, "at_time": when.at, "automatic": when.automatic}
		if when.meeting != nil {
			details["meeting"] = map[string]any{"week": when.meeting.Week, "weekday": when.meeting.Weekday, "working_days_before": when.meeting.WorkingDaysBefore}
		}

		return audit.Record(ctx, entry("report.schedule.updated", in, held.ID, held.UUID, held.Title, details))
	})
	if err != nil {
		return failed(err)
	}

	return answerSchedule(r.Context(), report)
}

func (t timing) encodedMeeting() (*string, error) {
	if t.meeting == nil {
		return nil, nil
	}
	written, err := json.Marshal(t.meeting)

	return new(string(written)), err
}

// DestroySchedule answers DELETE …/reports/{report}/schedule. The drafts it prepared stay.
func DestroySchedule(r *web.Request) *web.Response {
	in, report, refused := planned(r)
	if refused != nil {
		return refused
	}
	err := db.Transaction(r.Context(), func(ctx context.Context) error {
		held, err := lockedReport(ctx, report.ID)
		if err != nil {
			return err
		}
		before, err := schedulesOf(ctx, held.ID)
		if err != nil {
			return err
		}
		if before[held.ID] != nil && before[held.ID].Automatic {
			if err := held.leaveToReview(ctx); err != nil {
				return err
			}
		}
		gone, err := changes(ctx, `delete from public.report_schedules where report_id = ?`, report.ID)
		if err != nil || !gone {
			return err
		}

		return audit.Record(ctx, entry("report.schedule.updated", in, report.ID, report.UUID, report.Title, map[string]any{"stopped": true}))
	})
	if err != nil {
		return failed(err)
	}

	return answerSchedule(r.Context(), report)
}

// replan lets the schedule follow a report whose periods or time zone changed, in the transaction
// of the save. A day that the new periods do not have becomes their usual one.
func replan(ctx context.Context, organization, report int64, unitBefore string) error {
	rows, err := schedulesOf(ctx, report)
	if err != nil || rows[report] == nil {
		return err
	}
	held, err := lockedReport(ctx, report)
	if err != nil {
		return err
	}
	when, err := rows[report].timing()
	if err != nil {
		return err
	}
	unit := held.definition.Period.Unit
	if !slices.Contains(runDays(unit), when.day) {
		when = timing{day: runDays(unit)[0], at: when.at}
	}
	runs, zone, err := held.plan(ctx, organization, when, 1)
	if err != nil {
		return err
	}
	next := runs[0]
	if unit == unitBefore {
		if zone == rows[report].Timezone {
			return nil
		}
		// The same period, at that time in the other zone.
		at, err := time.LoadLocation(zone)
		if err != nil {
			return err
		}
		next = run{period: rows[report].next()}
		next.at, _ = when.runsAt(next.period, at)
	}
	meeting, err := when.encodedMeeting()
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.report_schedules set day = ?, meeting = ?::jsonb, timezone = ?, next_starts_on = ?::date, next_ends_on = ?::date, next_run_at = ? where report_id = ?`,
		when.day, meeting, zone, next.period.first.Format(day), next.period.last.Format(day), next.at, report)

	return err
}
