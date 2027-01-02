package reports

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"sync"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/queue"

	"app/domain/access"
	"app/domain/authentication"
	"app/domain/authorization"
	"app/domain/devices"
	"app/support/outbox"
)

// The calculation of a draft's figures (research R2): a row with what is asked, and a job that
// reads one device over one period at a time, two side by side. Answers are kept by their
// question, so a change of the report reads only what is new, and a job that runs twice, or was
// cut short, reads nothing again.

const (
	// readAtOnce is how many reads the runtime gets at one moment, however many reports are open:
	// one worker takes one job at a time (FR-042).
	readAtOnce = 2
	// startedWithin is how long a job starts reads; the last may take half a minute more. What
	// is left goes on in a new job, behind those already waiting.
	startedWithin = 90 * time.Second
	// readTries is how often a read that took too long, or found the runtime away, is made.
	readTries = 2
)

const (
	calculationQueued  = "queued"
	calculationRunning = "running"
	calculationReady   = "ready"
	calculationFailed  = "failed"
)

// block is an answer as it is stored.
type block struct {
	*devices.PeriodReading
	Tries int `json:"tries,omitempty"`
}

// final is whether the question need not be asked again.
func (b block) final() bool { return !b.Problem.Passes() || b.Tries >= readTries }

type calculationRow struct {
	ID             string
	OrganizationID int64
	UserID         int64
	Definition     string
	StartsOn       time.Time
	EndsOn         time.Time
	Timezone       string
	CountedUntil   time.Time
	Status         string
	Blocks         string
	Alerts         *string
	Error          *string
	// Texts are the words of a report that is not saved, null for a draft's calculation.
	Texts      *string
	CreatedAt  time.Time
	FinishedAt *time.Time
}

const selectCalculations = `select c.id::text as id, c.organization_id, c.user_id, c.definition::text as definition, c.starts_on, c.ends_on, c.timezone, c.counted_until,
		c.status, c.blocks::text as blocks, c.alerts::text as alerts, c.error, c.texts::text as texts, c.created_at, c.finished_at
	  from public.report_calculations c`

func (r calculationRow) active() bool {
	return r.Status == calculationQueued || r.Status == calculationRunning
}

// answers are the final answers of the row, and the tries of the others.
func (r calculationRow) answers() (map[string]*devices.PeriodReading, map[string]int, error) {
	stored := map[string]block{}
	if err := json.Unmarshal([]byte(r.Blocks), &stored); err != nil {
		return nil, nil, err
	}
	answers, tries := map[string]*devices.PeriodReading{}, map[string]int{}
	for key, one := range stored {
		if one.final() {
			answers[key] = one.PeriodReading
		}
		tries[key] = one.Tries
	}

	return answers, tries, nil
}

func (r calculationRow) alertsRead() (*alertsRead, error) {
	if r.Alerts == nil {
		return nil, nil
	}
	read := &alertsRead{}

	return read, json.Unmarshal([]byte(*r.Alerts), read)
}

func calculationOf(ctx context.Context, id string) (*calculationRow, error) {
	found, err := db.Select[calculationRow](ctx, selectCalculations+` where c.id = ?::uuid`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// composerFor is a composer with the answers of a calculation, which may be null.
func composerFor(definition *Definition, texts Texts, period span, zone string, row *calculationRow, now time.Time) (*composer, error) {
	at, err := time.LoadLocation(zone)
	if err != nil {
		return nil, err
	}
	c := &composer{definition: definition, texts: texts, answers: map[string]*devices.PeriodReading{}}
	until := now
	if row != nil {
		// Every figure of a draft is counted until the same moment.
		until = row.CountedUntil
		if c.answers, _, err = row.answers(); err != nil {
			return nil, err
		}
	}
	c.at = frameOf(definition, period, at, until)
	if row == nil {
		return c, nil
	}
	read, err := row.alertsRead()
	if err != nil {
		return nil, err
	}
	if read != nil && read.Key == alertsKey(definition, c.at, texts.chosenAlerts()) {
		c.alerts = read
	}

	return c, nil
}

// missing are the questions without an answer, after compose.
func (c *composer) missing() []devices.Question {
	var left []devices.Question
	for _, q := range c.asked {
		if c.answers[q.Key()] == nil {
			left = append(left, q)
		}
	}

	return left
}

// complete is whether everything the pages ask for is there.
func (c *composer) complete() bool {
	return len(c.missing()) == 0 && (!c.wantsAlerts || c.alerts != nil)
}

// progress is how many of the readings are there.
func (c *composer) progress() (done, of int) {
	done, of = len(c.asked)-len(c.missing()), len(c.asked)
	if c.wantsAlerts {
		of++
		if c.alerts != nil {
			done++
		}
	}

	return done, of
}

// calculate sees to it that a draft's figures are read for what it shows now, in the
// transaction of the save. again reads all of them anew. Answers that still hold are kept, and a
// calculation that is under way takes the change up.
func calculate(ctx context.Context, in *access.Context, definition *Definition, draft int64, again bool) error {
	if !in.Can(authorization.DeviceView) {
		return nil
	}
	edition, err := db.SelectOne[editionRow](ctx, selectEditions+` where e.id = ?`, draft)
	if err != nil {
		return err
	}
	texts, err := edition.texts()
	if err != nil {
		return err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	var before *calculationRow
	if edition.CalculationID != nil && !again {
		if before, err = calculationOf(ctx, *edition.CalculationID); err != nil {
			return err
		}
	}
	// What was read before it was saved need not be read again.
	var looked *calculationRow
	if edition.CalculationID == nil && !again {
		if looked, err = previewed(ctx, in, edition.period(), edition.Timezone, now); err != nil {
			return err
		}
	}
	// Another period or zone is counted from now.
	counted := cmp.Or(before, looked)
	if before != nil && (span{before.StartsOn, before.EndsOn} != edition.period() || before.Timezone != edition.Timezone) {
		row := *before
		row.CountedUntil, row.Status = now, calculationReady
		counted = &row
	}
	c, err := composerFor(definition, texts, edition.period(), edition.Timezone, counted, now)
	if err != nil {
		return err
	}
	c.compose()
	written, err := json.Marshal(definition)
	if err != nil {
		return err
	}
	if counted != nil && counted == before {
		if c.complete() && before.Status == calculationReady {
			return nil
		}
		if before.active() {
			taken, err := changes(ctx, `update public.report_calculations set definition = ?::jsonb, user_id = ? where id = ?::uuid and status in ('queued', 'running')`,
				string(written), in.User.ID, before.ID)
			if err != nil || taken {
				return err
			}
		}
	}
	made, err := c.begin(ctx, in, edition.period(), edition.Timezone, counted, nil, now)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.report_editions set calculation_id = ?::uuid where id = ?`, made, draft)

	return err
}

// begin starts a calculation with the answers the composer has, after compose, and is its id.
// texts are the words of a report that is not saved.
func (c *composer) begin(ctx context.Context, in *access.Context, period span, zone string, counted *calculationRow, texts *Texts, now time.Time) (string, error) {
	written, err := json.Marshal(c.definition)
	if err != nil {
		return "", err
	}
	kept := map[string]block{}
	for _, q := range c.asked {
		if answer := c.answers[q.Key()]; answer != nil && !answer.Problem.Passes() {
			kept[q.Key()] = block{PeriodReading: answer}
		}
	}
	blocks, err := json.Marshal(kept)
	if err != nil {
		return "", err
	}
	var alerts, words *string
	if c.alerts != nil {
		encoded, err := json.Marshal(c.alerts)
		if err != nil {
			return "", err
		}
		alerts = new(string(encoded))
	}
	if texts != nil {
		encoded, err := json.Marshal(*texts)
		if err != nil {
			return "", err
		}
		words = new(string(encoded))
	}
	until := now
	if counted != nil {
		until = counted.CountedUntil
	}
	made, err := db.SelectOne[string](ctx, `insert into public.report_calculations (organization_id, user_id, definition, starts_on, ends_on, timezone, counted_until, blocks, alerts, texts, created_at)
		values (?, ?, ?::jsonb, ?::date, ?::date, ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, ?) returning id::text`, in.OrganizationID, in.User.ID, string(written),
		period.first.Format(day), period.last.Format(day), zone, until, string(blocks), alerts, words, now)
	if err != nil {
		return "", err
	}

	return made, outbox.Dispatch(ctx, Calculate{Calculation: made})
}

// Calculate is the job that reads the figures of a draft, on the queue `reports`.
type Calculate struct {
	Calculation string `json:"calculation"`
}

// JobOptions give a job time to finish the reads it started.
func (Calculate) JobOptions() queue.Options {
	return queue.Options{Queue: "reports", Tries: 3, Backoff: []time.Duration{10 * time.Second}, Timeout: 150 * time.Second}
}

// Failed closes a calculation whose job gave up, so that nobody waits for it.
func (j Calculate) Failed(ctx context.Context, _ error) error {
	return j.fail(ctx, "The figures could not be read. Refresh them to try again.")
}

func (j Calculate) fail(ctx context.Context, message string) error {
	_, err := j.close(ctx, `update public.report_calculations set status = 'failed', error = ?, finished_at = ? where id = ?::uuid and status in ('queued', 'running')`,
		message, date.Now(ctx).UTC().Truncate(time.Second), j.Calculation)

	return err
}

// Handle reads what the calculation still lacks.
func (j Calculate) Handle(ctx context.Context) error {
	began := time.Now()
	for {
		row, texts, err := j.wanted(ctx)
		if err != nil || row == nil {
			return err
		}
		in, err := personOf(ctx, row)
		if err != nil {
			return err
		}
		if in == nil {
			return j.fail(ctx, "The person who asked for these figures may no longer see the devices. Refresh the figures as somebody who may.")
		}
		definition := &Definition{}
		if err := json.Unmarshal([]byte(row.Definition), definition); err != nil {
			return err
		}
		c, err := composerFor(definition, texts, span{row.StartsOn, row.EndsOn}, row.Timezone, row, row.CountedUntil)
		if err != nil {
			return err
		}
		c.compose()
		if c.complete() {
			finished, err := j.finish(ctx, row, texts)
			if err != nil || finished {
				return err
			}

			continue
		}
		if time.Since(began) > startedWithin {
			return outbox.Dispatch(ctx, j)
		}
		if c.wantsAlerts && c.alerts == nil {
			read, err := readAlerts(ctx, row.OrganizationID, definition, c.at, texts.chosenAlerts())
			if err != nil {
				return err
			}
			if err := j.store(ctx, `alerts = ?::jsonb`, read); err != nil {
				return err
			}
		}
		if err := j.read(ctx, in, row, c.missing(), began); err != nil {
			return err
		}
	}
}

// wanted is the calculation with the texts of the draft that shows it, or null when it is
// finished or no draft does any more.
func (j Calculate) wanted(ctx context.Context) (*calculationRow, Texts, error) {
	row, err := calculationOf(ctx, j.Calculation)
	if err != nil || row == nil || !row.active() {
		return nil, nil, err
	}
	written := []string{}
	if row.Texts != nil {
		written = append(written, *row.Texts)
	} else if written, err = db.Select[string](ctx, `select texts::text from public.report_editions where calculation_id = ?::uuid`, j.Calculation); err != nil {
		return nil, nil, err
	}
	if len(written) == 0 {
		return nil, nil, nil
	}
	if row.Status == calculationQueued {
		if _, err := db.Exec(ctx, `update public.report_calculations set status = 'running' where id = ?::uuid and status = 'queued'`, j.Calculation); err != nil {
			return nil, nil, err
		}
	}
	texts := Texts{}

	return row, texts, json.Unmarshal([]byte(written[0]), &texts)
}

// personOf is the person a calculation is made as, or null when they may not see devices there.
func personOf(ctx context.Context, row *calculationRow) (*access.Context, error) {
	in, err := personIn(ctx, row.UserID, row.OrganizationID)
	if err != nil || in == nil || !in.Can(authorization.DeviceView) {
		return nil, err
	}

	return in, nil
}

// personIn is what a person may do in an organization, null when they are not in it any more.
func personIn(ctx context.Context, id, organizationID int64) (*access.Context, error) {
	user, err := authentication.Users{}.Find(ctx, strconv.FormatInt(id, 10))
	if err != nil || user == nil {
		return nil, err
	}
	organization, err := db.Select[struct {
		UUID, Name string
		Member     bool
	}](ctx, `select uuid::text as uuid, name, exists (select 1 from public.organization_user where user_id = ? and organization_id = o.id) as member
		from public.organizations o where id = ? and deleted_at is null`, user.ID, organizationID)
	if err != nil || len(organization) == 0 || !user.IsSuperAdmin && !organization[0].Member {
		return nil, err
	}

	return access.For(ctx, user, organizationID, organization[0].UUID, organization[0].Name)
}

// finish closes the calculation, unless what the draft shows changed meanwhile.
func (j Calculate) finish(ctx context.Context, row *calculationRow, texts Texts) (bool, error) {
	now, latest, err := j.wanted(ctx)
	if err != nil || now == nil {
		return true, err
	}
	if !slices.Equal(latest.chosenAlerts(), texts.chosenAlerts()) {
		return false, nil
	}

	return j.close(ctx, `update public.report_calculations set status = 'ready', error = null, finished_at = ?
		where id = ?::uuid and status in ('queued', 'running') and definition = ?::jsonb`, date.Now(ctx).UTC().Truncate(time.Second), j.Calculation, row.Definition)
}

// close ends the calculation, and lets the owner of a scheduled draft know that it is there.
func (j Calculate) close(ctx context.Context, statement string, args ...any) (closed bool, err error) {
	err = db.Transaction(ctx, func(ctx context.Context) error {
		if closed, err = changes(ctx, statement, args...); err != nil || !closed {
			return err
		}
		waiting, err := db.Select[struct {
			ID       int64
			ReportID int64
			// Alone is whether it is issued and sent by itself, unless something speaks against it.
			Alone bool
		}](ctx, `select e.id, e.report_id, coalesce(s.automatic and s.paused_reason is null, false) and e.held_reason is null as alone
			  from public.report_editions e left join public.report_schedules s on s.report_id = e.report_id
			 where e.calculation_id = ?::uuid and e.state = 'draft' and e.prepared_by_schedule and e.told_at is null`, j.Calculation)
		if err != nil || len(waiting) == 0 {
			return err
		}
		if waiting[0].Alone {
			return outbox.Dispatch(ctx, SendItself{Edition: waiting[0].ID})
		}

		return outbox.Dispatch(ctx, Tell{Report: waiting[0].ReportID, What: tellReady})
	})

	return closed, err
}

func (j Calculate) store(ctx context.Context, set string, value any) error {
	written, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `update public.report_calculations set `+set+` where id = ?::uuid`, string(written), j.Calculation)

	return err
}

// read answers questions, two at a time, and stores each answer as it comes. It stops when the
// job's time is up, and when no draft shows the calculation any more.
func (j Calculate) read(ctx context.Context, in *access.Context, row *calculationRow, questions []devices.Question, began time.Time) error {
	_, tries, err := row.answers()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		reading sync.WaitGroup
		once    sync.Once
		failed  error
	)
	next := make(chan devices.Question)
	stop := func(err error) { once.Do(func() { failed = err; cancel() }) }
	for range min(readAtOnce, len(questions)) {
		reading.Go(func() {
			for q := range next {
				answer, err := devices.ReadPeriod(ctx, in, q)
				if err != nil {
					stop(err)

					return
				}
				one := block{PeriodReading: answer}
				if answer.Problem.Passes() {
					one.Tries = tries[q.Key()] + 1
				}
				if err := j.store(ctx, `blocks = blocks || ?::jsonb`, map[string]block{q.Key(): one}); err != nil {
					stop(err)

					return
				}
			}
		})
	}
	for i, q := range questions {
		if time.Since(began) > startedWithin {
			break
		}
		// A draft that was changed or deleted needs none of the rest.
		if i > 0 && i%8 == 0 {
			if now, err := calculationOf(ctx, j.Calculation); err != nil || now == nil || now.Definition != row.Definition {
				break
			}
		}
		select {
		case next <- q:
			continue
		case <-ctx.Done():
		}

		break
	}
	close(next)
	reading.Wait()
	if failed == nil {
		return ctx.Err()
	}

	return failed
}

// keptFor is how long a calculation stays that no draft shows.
const keptFor = 24 * time.Hour

// Prune deletes the calculations no draft shows, a day after they were made, and the files no
// edition has.
func Prune(ctx context.Context) (calculations, folders int64, err error) {
	done, err := db.Exec(ctx, `delete from public.report_calculations c where c.created_at < ?
		and not exists (select 1 from public.report_editions e where e.calculation_id = c.id)`, date.Now(ctx).UTC().Add(-keptFor))
	if err != nil {
		return 0, 0, err
	}
	if calculations, err = done.RowsAffected(); err != nil {
		return 0, 0, err
	}
	folders, err = pruneFiles(ctx)

	return calculations, folders, err
}
