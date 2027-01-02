package reports

import (
	"encoding/json"
	"errors"
	"time"
)

// The content of an edition (contracts/report-content.md): one document that the pages in the
// portal, the PDF and agents read, and nothing else. Every text in it is ready to print. An issued
// edition keeps it for years, so a field may be added and none changed.

const (
	schemaVersion = 1
	// calculationVersion goes up when a figure would come out differently from the same readings.
	calculationVersion = 1
)

// Content is one period of a report.
type Content struct {
	SchemaVersion      int     `json:"schema_version"`
	CalculationVersion int     `json:"calculation_version"`
	Title              string  `json:"title"`
	Subtitle           *string `json:"subtitle"`
	Organization       string  `json:"organization"`
	// Logo is whether one stands on the pages: the organization's own, else its account's brand.
	Logo     bool          `json:"logo"`
	Timezone string        `json:"timezone"`
	Period   ShownPeriod   `json:"period"`
	Compared *ShownPeriod  `json:"compared"`
	Pages    []ContentPage `json:"pages"`
}

// ShownPeriod is a period with its name.
type ShownPeriod struct {
	StartsOn string `json:"starts_on"`
	EndsOn   string `json:"ends_on"`
	Label    string `json:"label"`
	Days     int    `json:"days"`
	// CountedUntil is set while the period lasts.
	CountedUntil *time.Time `json:"counted_until"`
}

// ContentPage is a page. Only the part of its component is set.
type ContentPage struct {
	ID        string `json:"id"`
	Component string `json:"component"`
	Message   *Said  `json:"message"`
	Body      *Said  `json:"body"`

	Figures    []ShownFigure    `json:"figures,omitzero"`
	Comparison *ShownComparison `json:"comparison,omitzero"`
	Trend      *ShownTrend      `json:"trend,omitzero"`
	Times      *ShownTimes      `json:"times,omitzero"`
	Alerts     *ShownAlerts     `json:"alerts,omitzero"`
	Actions    []Action         `json:"actions,omitzero"`
	Decision   *string          `json:"decision,omitempty"`
	Coverage   []ShownCoverage  `json:"coverage,omitzero"`
	Devices    []ShownDevice    `json:"devices,omitzero"`
	Notes      []Note           `json:"notes,omitzero"`
}

// Said is a text with who wrote it.
type Said struct {
	Text string `json:"text"`
	By   string `json:"by"`
}

// ShownOf names what a figure covers.
type ShownOf struct {
	Name    string `json:"name"`
	Devices int    `json:"devices"`
	// DeviceUUID and Reading are for one device.
	DeviceUUID *string `json:"device_uuid,omitempty"`
	Reading    *string `json:"reading,omitempty"`
}

// Problem is why there is no figure.
type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// The problems of a report's own, beside those of a reading (devices.Problem…).
const (
	problemNoReadings  = "no_readings"
	problemCalculating = "calculating"
)

// ShownTarget is a target beside its figure.
type ShownTarget struct {
	Value          float64 `json:"value"`
	Text           string  `json:"text"`
	DifferenceText string  `json:"difference_text"`
	// Met is null when the readings are too thin to say, and while the period lasts.
	Met *bool `json:"met"`
}

// ShownLimit is a limit as a page writes it.
type ShownLimit struct {
	Value float64 `json:"value"`
	Text  string  `json:"text"`
	SetBy string  `json:"set_by"`
}

// ShownPerDay is a total for each day, where the periods have different lengths.
type ShownPerDay struct {
	Text           string  `json:"text"`
	ComparedText   *string `json:"compared_text"`
	DifferenceText *string `json:"difference_text"`
}

// ShownFigure is one of up to four figures of a page.
type ShownFigure struct {
	ID                     string       `json:"id"`
	Measure                string       `json:"measure"`
	Label                  string       `json:"label"`
	Of                     ShownOf      `json:"of"`
	Figure                 string       `json:"figure"`
	Unit                   *string      `json:"unit"`
	Text                   string       `json:"text"`
	Value                  *float64     `json:"value"`
	ComparedText           *string      `json:"compared_text"`
	ComparedValue          *float64     `json:"compared_value"`
	DifferenceText         *string      `json:"difference_text"`
	DifferencePercent      *float64     `json:"difference_percent"`
	PerDay                 *ShownPerDay `json:"per_day"`
	Target                 *ShownTarget `json:"target"`
	Verdict                *string      `json:"verdict"`
	Limit                  *ShownLimit  `json:"limit"`
	Price                  *string      `json:"price"`
	CoveredPercent         *float64     `json:"covered_percent"`
	ComparedCoveredPercent *float64     `json:"compared_covered_percent"`
	Marks                  []string     `json:"marks"`
	FromEdition            *string      `json:"from_edition"`
	Problem                *Problem     `json:"problem"`

	// begins and ends stand around the text in a sentence.
	begins, ends string
}

// Cell is a figure in a table. It is null for a device that is not in the column's measure.
type Cell struct {
	Text           string       `json:"text"`
	Value          *float64     `json:"value"`
	ComparedValue  *float64     `json:"compared_value"`
	DifferenceText *string      `json:"difference_text"`
	Target         *ShownTarget `json:"target"`
	Verdict        *string      `json:"verdict"`
	Marks          []string     `json:"marks"`
	Problem        *Problem     `json:"problem"`
}

// ShownComparison is groups or devices side by side.
type ShownComparison struct {
	Columns []ShownColumn `json:"columns"`
	Draw    string        `json:"draw"`
	// Bars is null for a doughnut or a pie, and Shares for bars.
	Bars     *ShownBars   `json:"bars"`
	Shares   *ShownShares `json:"shares"`
	Rows     []ShownRow   `json:"rows"`
	Combined *CombinedRow `json:"combined"`
	// PrintDevices puts the devices of each group on the pages after it.
	PrintDevices bool   `json:"print_devices"`
	Described    string `json:"described"`
}

// ShownColumn is one figure of a comparison.
type ShownColumn struct {
	Measure string      `json:"measure"`
	Label   string      `json:"label"`
	Unit    *string     `json:"unit"`
	Figure  string      `json:"figure"`
	Limit   *ShownLimit `json:"limit"`
	Price   *string     `json:"price"`

	// noun is what a sentence calls it.
	noun string
}

// ShownBars is the scale of the bars, which belong to one column.
type ShownBars struct {
	Column  int     `json:"column"`
	Lowest  float64 `json:"lowest"`
	Highest float64 `json:"highest"`
}

// ShownRow is a group or a device.
type ShownRow struct {
	Name       string  `json:"name"`
	Group      *string `json:"group"`
	DeviceUUID *string `json:"device_uuid"`
	Cells      []*Cell `json:"cells"`
	// Devices are what opening a group shows.
	Devices []DeviceRow `json:"devices"`
}

// DeviceRow is a device in a group.
type DeviceRow struct {
	Name       string  `json:"name"`
	DeviceUUID string  `json:"device_uuid"`
	Reading    *string `json:"reading"`
	Cells      []*Cell `json:"cells"`
}

// CombinedRow is the last row, for all of them.
type CombinedRow struct {
	Name  string  `json:"name"`
	Cells []*Cell `json:"cells"`
}

// ShownTrend is a reading over the period.
type ShownTrend struct {
	// Kind is use, for a counter, or line.
	Kind       string       `json:"kind"`
	Label      string       `json:"label"`
	Unit       *string      `json:"unit"`
	Bucket     *string      `json:"bucket"`
	MarkedFrom *string      `json:"marked_from"`
	Axis       *Axis        `json:"axis"`
	Lines      []TrendLine  `json:"lines"`
	Series     []TrendShown `json:"series"`
	Marks      []string     `json:"marks"`
	Described  string       `json:"described"`
	Problem    *Problem     `json:"problem"`
}

// TrendLine is a value drawn across the chart.
type TrendLine struct {
	Kind  string  `json:"kind"`
	Value float64 `json:"value"`
	Label string  `json:"label"`
}

// TrendShown is one line, or one set of bars.
type TrendShown struct {
	Name string `json:"name"`
	// Period is current or compared.
	Period string       `json:"period"`
	Points []TrendPoint `json:"points"`
}

// TrendPoint is a point of a line, `[at, value, lowest, highest]`, or a bar of use,
// `[start, use, cut]`. Its values are null where nothing was reported.
type TrendPoint struct {
	At                     time.Time
	Value, Lowest, Highest *float64
	Cut, Use               bool
}

// MarshalJSON writes the point as a list.
func (p TrendPoint) MarshalJSON() ([]byte, error) {
	at := p.At.UTC().Format(time.RFC3339)
	if p.Use {
		return json.Marshal([]any{at, p.Value, p.Cut})
	}

	return json.Marshal([]any{at, p.Value, p.Lowest, p.Highest})
}

var errPoint = errors.New("a stored report has a point of an unknown shape")

var errPeriod = errors.New("a stored report has a period that is no date")

// UnmarshalJSON reads what MarshalJSON writes.
func (p *TrendPoint) UnmarshalJSON(raw []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return err
	}
	*p = TrendPoint{Use: len(parts) == 3}
	into := []any{&p.At, &p.Value, &p.Lowest, &p.Highest}
	if p.Use {
		into = []any{&p.At, &p.Value, &p.Cut}
	}
	if len(parts) != len(into) {
		return errPoint
	}
	for i, part := range parts {
		if err := json.Unmarshal(part, into[i]); err != nil {
			return err
		}
	}

	return nil
}

// ShownTimes is how long each of some devices or groups was above or below a limit, or in a state.
type ShownTimes struct {
	Figure  string      `json:"figure"`
	Label   string      `json:"label"`
	Limit   *ShownLimit `json:"limit"`
	Highest float64     `json:"highest"`
	Steps   []float64   `json:"steps"`
	Rows    []TimesRow  `json:"rows"`
	// Combined is null for one row.
	Combined  *TimesTotal `json:"combined"`
	Described string      `json:"described"`
}

// TimesRow is one of them. A Value is in seconds.
type TimesRow struct {
	Name          string       `json:"name"`
	DeviceUUID    *string      `json:"device_uuid"`
	Text          string       `json:"text"`
	Value         *float64     `json:"value"`
	ComparedText  *string      `json:"compared_text"`
	ComparedValue *float64     `json:"compared_value"`
	Target        *ShownTarget `json:"target"`
	// Spans are when it was, null when the page does not draw them.
	Spans   []TimeSpan `json:"spans"`
	Marks   []string   `json:"marks"`
	Problem *Problem   `json:"problem"`
	// over is how many devices the time is of.
	over int
}

// TimesTotal is the time of all rows, added.
type TimesTotal struct {
	Text          string       `json:"text"`
	Value         *float64     `json:"value"`
	ComparedText  *string      `json:"compared_text"`
	ComparedValue *float64     `json:"compared_value"`
	Target        *ShownTarget `json:"target"`
}

// TimeSpan is `[from, to, whether it was so]`, the last null where it is not known.
type TimeSpan struct {
	From, To time.Time
	So       *bool
}

// MarshalJSON writes the span as a list.
func (s TimeSpan) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{s.From.UTC().Format(time.RFC3339), s.To.UTC().Format(time.RFC3339), s.So})
}

// UnmarshalJSON reads what MarshalJSON writes.
func (s *TimeSpan) UnmarshalJSON(raw []byte) error {
	return json.Unmarshal(raw, &[]any{&s.From, &s.To, &s.So})
}

// ShownAlerts are the alerts raised in the period, without muted ones.
type ShownAlerts struct {
	Count         int  `json:"count"`
	ComparedCount *int `json:"compared_count"`
	Muted         int  `json:"muted"`
	// ShownAll is whether Listed has every one of them.
	ShownAll bool          `json:"shown_all"`
	Groups   []AlertsGroup `json:"groups"`
	Listed   []ListedAlert `json:"listed"`
	Problem  *Problem      `json:"problem"`
}

// AlertsGroup counts the alerts of a group.
type AlertsGroup struct {
	Name          string  `json:"name"`
	Count         int     `json:"count"`
	ComparedCount *int    `json:"compared_count"`
	Longest       *string `json:"longest"`
}

// ListedAlert is one alert on the page.
type ListedAlert struct {
	UUID       string    `json:"uuid"`
	Name       string    `json:"name"`
	Severity   string    `json:"severity"`
	StartedAt  time.Time `json:"started_at"`
	LastedText string    `json:"lasted_text"`
	// ActiveAtEnd is whether it was still active when the period ended.
	ActiveAtEnd bool `json:"active_at_end"`
}

// ShownCoverage is how complete the readings of a group are.
type ShownCoverage struct {
	Name                 string   `json:"name"`
	Devices              int      `json:"devices"`
	LowestCoveredPercent *float64 `json:"lowest_covered_percent"`
	LowestDevice         *string  `json:"lowest_device"`
}

// ShownDevice is a reading behind the pages.
type ShownDevice struct {
	Device                 string   `json:"device"`
	Reading                string   `json:"reading"`
	Group                  *string  `json:"group"`
	CoveredPercent         *float64 `json:"covered_percent"`
	ComparedCoveredPercent *float64 `json:"compared_covered_percent"`
	// Measures are those the reading is of, so that a figure shows only the readings behind it.
	Measures []string `json:"measures"`
}

// Note is what a reader must know before trusting a figure. The marks of a figure are its codes.
// Measures and Devices are what it is about, so that a figure shows only its own; a note about
// everything has neither.
type Note struct {
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Measures []string `json:"measures,omitempty"`
	Devices  []string `json:"devices,omitempty"`
}

// The marks.
const (
	markLowCoverage = "low_coverage"
	markAfterGap    = "use_after_gap"
	markShortened   = "range_shortened"
	markAverages    = "averages_differ"
	markOtherDays   = "other_day_start"
	markUnconfirmed = "limit_not_confirmed"
	markFromEdition = "from_edition"
	noteMuted       = "alerts_muted"
	noteUnfinished  = "period_open"
	noteNoCompared  = "compared_missing"
)
