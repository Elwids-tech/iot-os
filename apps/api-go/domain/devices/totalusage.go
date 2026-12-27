package devices

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"app/domain/access"
	"app/domain/authorization"
	"app/support/php"
	"app/support/rules"
)

// What many counters used in one period (spec 045 FR-020): the total and each one's part,
// calculated here as every figure of a comparison is, so that a model adds nothing up.

const (
	// MaxCounters is how many counters are added up in one go, here and by a usage panel.
	MaxCounters = 30
	// totalUsageTime is how long all the reads together may take.
	totalUsageTime = 45 * time.Second
)

var totalUsageRules = [][2]string{
	{"sources", "required|array|min:1|max:" + strconv.Itoa(MaxCounters)},
	{"sources.*", "array:device_uuid,parameter_uuid"},
	{"sources.*.device_uuid", "required|uuid"},
	{"sources.*.parameter_uuid", "required|uuid"},
	{"from", "required|date"},
	{"to", "required|date"},
}

// AgentTotalUsage is the agent tool total_usage.
func AgentTotalUsage(ctx context.Context, in *access.Context, arguments *php.Object) (*AgentResult, *AgentRefusal, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &AgentRefusal{Denied: true}, nil
	}
	within, cancel := context.WithTimeout(ctx, totalUsageTime)
	defer cancel()
	asked, refusal, err := countersOf(within, in, arguments)
	if err == nil && refusal == nil {
		refusal, err = asked.readAll(within, in.OrganizationUUID)
	}
	if err == nil && refusal == nil {
		if mixed := asked.mixedUnits(); mixed != "" {
			refusal = refusedComparison("sources", mixed)
		}
	}
	switch {
	case (err != nil || refusal != nil) && ctx.Err() == nil && errors.Is(within.Err(), context.DeadlineExceeded):
		return nil, &AgentRefusal{Status: http.StatusGatewayTimeout, Message: "This took too long to add up. Choose a shorter period or fewer devices."}, nil
	case err != nil:
		return nil, nil, err
	case refusal != nil:
		return nil, refusal.toAgent(), nil
	}
	targets := make([]string, len(asked.series))
	for i, series := range asked.series {
		targets[i] = series.device.UUID
	}

	return &AgentResult{Data: asked.totalUsage(), Targets: targets}, nil, nil
}

// countersOf checks what is to be added up: counters, one of each device.
func countersOf(ctx context.Context, in *access.Context, fields *php.Object) (*comparison, *compareRefusal, error) {
	if invalid := rules.Validate(fields, totalUsageRules); invalid.Any() {
		return nil, &compareRefusal{invalid: invalid}, nil
	}
	from, _ := rules.ParseTime(rules.String(fields.Values["from"]))
	to, _ := rules.ParseTime(rules.String(fields.Values["to"]))
	if !to.After(from) {
		return nil, refusedComparison("to", "The period must end after it starts."), nil
	}
	// The sum over a period is the same however it is cut, so it is cut as little as can be.
	asked := &comparison{kind: kindCounter, bucket: "1y"}
	for i, source := range itemsOf(fields.Values["sources"]) {
		at := "sources." + strconv.Itoa(i)
		series, err := seriesOf(ctx, in, rules.String(field(source, "device_uuid")), rules.String(field(source, "parameter_uuid")), from, to)
		if err != nil {
			return nil, nil, err
		}
		if series == nil {
			return nil, &compareRefusal{notFound: true}, nil
		}
		if slices.ContainsFunc(asked.series, func(other *comparedSeries) bool { return other.device.ID == series.device.ID }) {
			return nil, refusedComparison(at, series.device.Name+" is in the list twice. Choose one counter of each device: two of one device, such as energy in and out, do not add up."), nil
		}
		known, err := series.describe(ctx)
		if err != nil {
			return nil, nil, err
		}
		if !known || series.kind != kindCounter {
			return nil, refusedComparison(at+".parameter_uuid", "Choose a counter, such as energy or volume, from "+series.device.Name+"."), nil
		}
		asked.series = append(asked.series, series)
	}

	return asked, nil, nil
}

// totalUsage is what the counters used together and each, the largest first. One without
// readings is named apart: it used an unknown amount, not nothing.
func (c *comparison) totalUsage() *php.Object {
	var counted []*comparedSeries
	total, without, notes := 0.0, php.List{}, php.List{}
	about := func(s *comparedSeries) *php.Object {
		return pairs("device", pairs("uuid", s.device.UUID, "name", s.device.Name), "parameter", pairs("uuid", s.parameter, "name", s.name))
	}
	for _, series := range c.series {
		used := series.used()
		if used == nil {
			without = append(without, about(series))

			continue
		}
		total += *used
		counted = append(counted, series)
		series.gaps(func(code, message string) { notes = append(notes, pairs("code", code, "message", message)) })
	}
	slices.SortStableFunc(counted, func(a, b *comparedSeries) int { return cmp.Compare(*b.used(), *a.used()) })
	largest := php.List{}
	for _, series := range counted {
		var share *float64
		if total > 0 {
			share = new(round(*series.used()/total*100, 1))
		}
		one := about(series)
		one.Set("used", figureValue(series.used()))
		one.Set("share_percent", figureValue(share))
		one.Set("covered_percent", php.Float(round(series.covered, 1)))
		largest = append(largest, one)
	}
	var together *float64
	if len(counted) > 0 {
		together = &total
	}

	return pairs("unit", optional(c.unit), "from", jsonTime(c.series[0].from), "to", jsonTime(c.series[0].to),
		"together", pairs("used", figureValue(together), "devices", php.Int(len(counted))),
		"largest_first", largest, "without_readings", without, "notes", notes)
}
