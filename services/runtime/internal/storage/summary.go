package storage

import (
	"context"
	"errors"
	"time"
)

// ErrUnitChanged refuses a summary over readings in more than one unit.
var ErrUnitChanged = errors.New("The reading's unit changed in this range. Choose a range on one side of the change.")

// SummaryPart is the readings of one range on one side of a limit: how many, their sum,
// how long they held and their values times the seconds held.
type SummaryPart struct {
	Count   int64   `json:"count"`
	Sum     float64 `json:"sum"`
	HeldMS  int64   `json:"held_ms"`
	HeldSum float64 `json:"held_sum"`
}

// SummaryLimit splits a range at a limit. A value equal to it is above.
type SummaryLimit struct {
	Value       float64     `json:"value"`
	Above       SummaryPart `json:"above"`
	Below       SummaryPart `json:"below"`
	CrossedUp   int64       `json:"crossed_up"`
	CrossedDown int64       `json:"crossed_down"`
}

// Summary is one numeric reading over a range, as sums and counts, so the summaries of a
// moved device's parts can be added together (spec 045, research R3).
type Summary struct {
	From     time.Time     `json:"from"`
	To       time.Time     `json:"to"`
	Unit     *string       `json:"unit"`
	DataType *string       `json:"data_type"`
	Count    int64         `json:"count"`
	FirstAt  *time.Time    `json:"first_at"`
	LastAt   *time.Time    `json:"last_at"`
	Sum      *float64      `json:"sum"`
	Minimum  *float64      `json:"min"`
	Maximum  *float64      `json:"max"`
	HeldMS   *int64        `json:"held_ms"`
	HeldSum  *float64      `json:"held_sum"`
	Limit    *SummaryLimit `json:"limit"`
}

// Summary reads one numeric reading's stored values over [from, to) by observed time.
// A value holds until the next one, or for the pause limit when the next is later than
// that: three times the median spacing, the rule withGaps draws charts by. The last one
// holds no longer than the range or the pause limit, and a single one not at all,
// because nothing says how often it reports. A crossing is a change of side between two
// readings with no pause between them.
func (s *Store) Summary(ctx context.Context, org, device, param string, from, to time.Time, limit *float64) (Summary, error) {
	result := Summary{From: from, To: to}
	tx, err := s.beginRangeRead(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	var lowestUnit, highestUnit *string
	split := SummaryLimit{}
	err = tx.QueryRow(ctx, `
      WITH ordered AS MATERIALIZED (
        SELECT observed_at,v,unit,data_type,
          extract(epoch FROM lead(observed_at) OVER w-observed_at)::double precision AS spacing,
          lead(v) OVER w AS next_v
        FROM (
          SELECT observed_at,event_uuid,reading->>'unit' AS unit,reading->>'data_type' AS data_type,
            (reading->>'value')::double precision AS v
          FROM device_runtime.observations
          WHERE organization_uuid=$1 AND device_uuid=$2 AND parameter_uuid=$3
            AND observed_at>=$4 AND observed_at<$5 AND received_at>=$4::timestamptz-interval '5 minutes'
            AND reading->>'data_type' IN ('integer','number') AND COALESCE(reading->>'quality','') IN ('','good')
        ) readings WHERE v IS NOT NULL
        WINDOW w AS (ORDER BY observed_at,event_uuid)
      ), pace AS (
        SELECT 3*percentile_disc(0.5) WITHIN GROUP (ORDER BY spacing) AS pause FROM ordered WHERE spacing>0
      ), held AS (
        SELECT observed_at,v,unit,data_type,next_v,spacing<=pause AS joined,v>=$6::double precision AS above,
          CASE WHEN pause IS NULL THEN 0 ELSE LEAST(spacing,pause,extract(epoch FROM $5::timestamptz-observed_at)::double precision) END AS seconds
        FROM ordered CROSS JOIN pace
      )
      SELECT count(*),min(observed_at),max(observed_at),sum(v),min(v),max(v),
        round(sum(seconds)*1000)::bigint,sum(v*seconds),
        min(COALESCE(unit,'')),max(COALESCE(unit,'')),max(data_type),
        count(*) FILTER (WHERE above),COALESCE(sum(v) FILTER (WHERE above),0),
        COALESCE(round(sum(seconds) FILTER (WHERE above)*1000),0)::bigint,COALESCE(sum(v*seconds) FILTER (WHERE above),0),
        count(*) FILTER (WHERE NOT above),COALESCE(sum(v) FILTER (WHERE NOT above),0),
        COALESCE(round(sum(seconds) FILTER (WHERE NOT above)*1000),0)::bigint,COALESCE(sum(v*seconds) FILTER (WHERE NOT above),0),
        count(*) FILTER (WHERE joined AND NOT above AND next_v>=$6),
        count(*) FILTER (WHERE joined AND above AND next_v<$6)
      FROM held`, org, device, param, from, to, limit).Scan(
		&result.Count, &result.FirstAt, &result.LastAt, &result.Sum, &result.Minimum, &result.Maximum, &result.HeldMS, &result.HeldSum,
		&lowestUnit, &highestUnit, &result.DataType,
		&split.Above.Count, &split.Above.Sum, &split.Above.HeldMS, &split.Above.HeldSum,
		&split.Below.Count, &split.Below.Sum, &split.Below.HeldMS, &split.Below.HeldSum,
		&split.CrossedUp, &split.CrossedDown)
	if err != nil {
		return result, err
	}
	if result.Count == 0 {
		return result, nil
	}
	if *lowestUnit != *highestUnit {
		return result, ErrUnitChanged
	}
	if *highestUnit != "" {
		result.Unit = highestUnit
	}
	if limit != nil {
		split.Value = *limit
		result.Limit = &split
	}
	return result, nil
}
