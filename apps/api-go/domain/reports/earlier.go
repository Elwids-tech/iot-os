package reports

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"go.laravel.com/db"

	"app/domain/devices"
)

// Figures of a period whose readings are no longer kept (US4 scenario 3). An issued edition keeps
// the answers its figures were made from. A question's key has the device, the reading, the limit,
// the period and the zone, so the same key is the same question, and only that one is used.

// keptAnswers are the answers an issued edition keeps, with the way they were worked out.
type keptAnswers struct {
	CalculationVersion int                               `json:"calculation_version"`
	Answers            map[string]*devices.PeriodReading `json:"answers"`
}

// kept are the answers about the period itself. The points of a line and when a state changed are
// left out: they would be most of it, and no figure is made from them.
func (c *composer) kept() keptAnswers {
	kept := keptAnswers{calculationVersion, map[string]*devices.PeriodReading{}}
	for _, q := range c.asked {
		if answer := c.answers[q.Key()]; answer != nil && answer.Problem == nil && q.Detail == "" && q.From.Equal(c.at.from) {
			kept.Answers[q.Key()] = answer
		}
	}

	return kept
}

// earlierEdition is the issued edition whose answers stand in for readings that are gone.
type earlierEdition struct {
	UUID     string
	IssuedAt time.Time
	Answers  *string

	answers map[string]*devices.PeriodReading
}

// lost is whether the readings of a period are not kept any more, or only for a part of it.
func lost(answer *devices.PeriodReading) bool {
	return answer.Problem != nil && answer.Problem.Code == devices.ProblemNotKept || answer.Problem == nil && answer.Shortened()
}

// useEarlier looks for the answers of the compared period that the readings can no longer give, in
// the report's issued edition for that period. It comes before compose.
func (c *composer) useEarlier(ctx context.Context, report int64) error {
	if c.at.before == nil {
		return nil
	}
	gone := []string{}
	for key, answer := range c.answers {
		if answer.From.Equal(c.at.beforeFrom) && lost(answer) {
			gone = append(gone, key)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	found, err := db.Select[earlierEdition](ctx, `select uuid::text as uuid, issued_at, answers::text as answers from public.report_editions
		where report_id = ? and starts_on = ?::date and ends_on = ?::date and state = 'issued' order by version desc limit 1`,
		report, c.at.before.first.Format(day), c.at.before.last.Format(day))
	if err != nil {
		return err
	}
	if len(found) == 0 {
		c.without(gone, nil)

		return nil
	}
	earlier := &found[0]
	if earlier.Answers != nil {
		kept := keptAnswers{}
		if err := json.Unmarshal([]byte(*earlier.Answers), &kept); err != nil {
			return err
		}
		if kept.CalculationVersion == calculationVersion {
			earlier.answers = kept.Answers
		}
	}
	c.without(gone, earlier)

	return nil
}

// without answers the questions whose readings are gone from the earlier edition, or says why
// there is no comparison.
func (c *composer) without(gone []string, earlier *earlierEdition) {
	why := ", and this report has no issued edition for it"
	if earlier != nil {
		why = ", and its edition was made with another reading, limit, time zone or calculation"
	}
	for _, key := range gone {
		answer := *c.answers[key]
		if earlier != nil && earlier.answers[key] != nil {
			kept := *earlier.answers[key]
			if answer.Kind == "" || answer.Kind == kept.Kind {
				// Under the names the device and its reading have now.
				if kept.Device = answer.Device; answer.Reading != "" {
					kept.Reading = answer.Reading
				}
				c.answers[key] = &kept
				c.earlier, c.fromEarlier = earlier, append(c.fromEarlier, &kept)

				continue
			}
		}
		if answer.Problem != nil {
			answer.Problem = &devices.ReadingProblem{Code: answer.Problem.Code,
				Message: "Some readings of " + c.at.spoken() + " are no longer kept" + why + ". The figures made from them have no comparison."}
			c.answers[key] = &answer
		}
	}
}

// isEarlier is whether an answer is one of an earlier edition.
func (c *composer) isEarlier(answer *devices.PeriodReading) bool {
	return slices.Contains(c.fromEarlier, answer)
}

// nameGone looks up what the devices were called that the organization no longer has, in the
// report's own issued editions. Another organization's name for a device that moved is not ours to
// show.
func (c *composer) nameGone(ctx context.Context, report int64) error {
	gone := slices.DeleteFunc(c.definition.devices(), func(device string) bool { return c.names[device] != "" })
	if len(gone) == 0 {
		return nil
	}
	named, err := db.Select[struct{ UUID, Name string }](ctx, `select distinct on (a.value->>'device_uuid') a.value->>'device_uuid' as uuid, a.value->>'device' as name
		  from public.report_editions e cross join jsonb_each(e.answers->'answers') a
		 where e.report_id = ? and e.answers is not null and a.value->>'device_uuid' = any(?)
		 order by a.value->>'device_uuid', e.ends_on desc, e.version desc`, report, gone)
	if err != nil {
		return err
	}
	for _, one := range named {
		c.names[one.UUID] = one.Name
	}

	return nil
}
