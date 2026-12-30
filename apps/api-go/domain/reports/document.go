// Package reports are an organization's management reports (spec 046): a report says what to
// show, as pages of one component each (ADR-083), and an edition holds one period of it.
package reports

import (
	"bytes"
	"encoding/json"
	"errors"
)

// Definition is what lasts from one period of a report to the next. Devices are named in
// Measures only; everything else points to them.
type Definition struct {
	Title    string  `json:"title"`
	Subtitle *string `json:"subtitle"`
	// Audience is who the report is for. No page shows it.
	Audience *string `json:"audience"`
	// Timezone is null for the zone the devices share, else the organization's.
	Timezone *string   `json:"timezone"`
	Period   Period    `json:"period"`
	Measures []Measure `json:"measures"`
	Groups   []Group   `json:"groups"`
	Targets  []Target  `json:"targets"`
	Pages    []Page    `json:"pages"`
}

// Period is how long an edition is, and what it is compared with.
type Period struct {
	Unit       string `json:"unit"`
	Comparison string `json:"comparison"`
}

// Measure is one reading of several devices under one name.
type Measure struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Readings []Reading `json:"readings"`
	Limit    *Limit    `json:"limit"`
	Price    *Price    `json:"price"`
}

// Reading is a reading of a device.
type Reading struct {
	DeviceUUID    string `json:"device_uuid"`
	ParameterUUID string `json:"parameter_uuid"`
}

// Limit is the value a measure's times above and below are counted from.
type Limit struct {
	Value float64 `json:"value"`
	// SetBy is `person`, or `agent` or `assistant` until a person has confirmed it.
	SetBy string `json:"set_by"`
}

// Price is what a unit of a counter costs.
type Price struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	SetBy    setBy   `json:"set_by,omitempty"`
}

// Group is devices put together under a name.
type Group struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	DeviceUUIDs []string `json:"device_uuids"`
}

// Target is the value a figure of a group, or of all devices, should reach or stay under.
type Target struct {
	Measure string   `json:"measure"`
	Figure  string   `json:"figure"`
	Group   *string  `json:"group"`
	Value   *float64 `json:"value"`
	Better  string   `json:"better"`
	// For is the length of period the value was typed for.
	For string `json:"for"`
	// ForDays is how many days that is, for chosen dates.
	ForDays int   `json:"for_days,omitempty"`
	SetBy   setBy `json:"set_by,omitempty"`
}

// setBy is empty for a person, else `agent` or `assistant` until a person has confirmed what it
// stands beside.
type setBy string

// Of says for which devices of a measure: nil for all of them, else a group or a device.
type Of struct {
	Group  *string `json:"group,omitempty"`
	Device *string `json:"device,omitempty"`
}

// The components of a page.
const (
	figuresPage    = "figures"
	comparisonPage = "comparison"
	trendPage      = "trend"
	timesPage      = "times"
	alertsPage     = "alerts"
	textPage       = "text"
	actionsPage    = "actions"
	aboutPage      = "about"
)

var components = []string{figuresPage, comparisonPage, trendPage, timesPage, alertsPage, textPage, actionsPage, aboutPage}

// Page is one component with one message. Only the part of its component is set, and a text,
// actions or about page has none.
type Page struct {
	ID         string
	Component  string
	Figures    *Figures
	Comparison *Comparison
	Trend      *Trend
	Times      *Times
	Alerts     *Alerts
}

// Figures are up to four numbers of the period.
type Figures struct {
	Items []Figure `json:"items"`
}

// Figure is one of them.
type Figure struct {
	Measure string  `json:"measure"`
	Figure  string  `json:"figure"`
	Of      *Of     `json:"of"`
	Label   *string `json:"label"`
}

// Comparison is groups or devices side by side.
type Comparison struct {
	Draw    string   `json:"draw"`
	Rows    string   `json:"rows"`
	Columns []Column `json:"columns"`
	OrderBy *Order   `json:"order_by"`
	// Combined adds a last row for all of them.
	Combined bool `json:"combined"`
	// PrintDevices puts the devices of each group on the pages after it.
	PrintDevices bool `json:"print_devices"`
}

// Column is one figure of a comparison.
type Column struct {
	Measure string  `json:"measure"`
	Figure  string  `json:"figure"`
	Label   *string `json:"label"`
}

// Order is what a comparison's rows are ordered by: a column, or the distance to its target.
type Order struct {
	Column int
	Target bool
}

// MarshalJSON writes the column's number, or `target`.
func (o Order) MarshalJSON() ([]byte, error) {
	if o.Target {
		return []byte(`"target"`), nil
	}

	return json.Marshal(o.Column)
}

// UnmarshalJSON reads what MarshalJSON writes.
func (o *Order) UnmarshalJSON(raw []byte) error {
	if bytes.Equal(raw, []byte(`"target"`)) {
		*o = Order{Target: true}

		return nil
	}

	return json.Unmarshal(raw, &o.Column)
}

// Trend is a reading over the period.
type Trend struct {
	Measure string `json:"measure"`
	Series  []*Of  `json:"series"`
	Bucket  string `json:"bucket"`
	// Compared draws the period before beside it.
	Compared bool `json:"compared"`
}

// Times is how long devices were above or below a limit, or in a state.
type Times struct {
	Measure string `json:"measure"`
	Figure  string `json:"figure"`
	Rows    string `json:"rows"`
	Of      *Of    `json:"of"`
	// When also draws when it was.
	When bool `json:"when"`
}

// Alerts are the alerts raised in the period.
type Alerts struct {
	Of   *Of    `json:"of"`
	Show string `json:"show"`
	Most int    `json:"most"`
}

// head is what every page has.
type head struct {
	ID        string `json:"id"`
	Component string `json:"component"`
}

// MarshalJSON writes the page with the settings of its component beside its id.
func (p Page) MarshalJSON() ([]byte, error) {
	at := head{p.ID, p.Component}
	switch {
	case p.Figures != nil:
		return json.Marshal(struct {
			head
			*Figures
		}{at, p.Figures})
	case p.Comparison != nil:
		return json.Marshal(struct {
			head
			*Comparison
		}{at, p.Comparison})
	case p.Trend != nil:
		return json.Marshal(struct {
			head
			*Trend
		}{at, p.Trend})
	case p.Times != nil:
		return json.Marshal(struct {
			head
			*Times
		}{at, p.Times})
	case p.Alerts != nil:
		return json.Marshal(struct {
			head
			*Alerts
		}{at, p.Alerts})
	}

	return json.Marshal(at)
}

// UnmarshalJSON reads a page as it is stored.
func (p *Page) UnmarshalJSON(raw []byte) error {
	var at head
	if err := json.Unmarshal(raw, &at); err != nil {
		return err
	}
	*p = Page{ID: at.ID, Component: at.Component}
	switch at.Component {
	case figuresPage:
		return json.Unmarshal(raw, &p.Figures)
	case comparisonPage:
		return json.Unmarshal(raw, &p.Comparison)
	case trendPage:
		return json.Unmarshal(raw, &p.Trend)
	case timesPage:
		return json.Unmarshal(raw, &p.Times)
	case alertsPage:
		return json.Unmarshal(raw, &p.Alerts)
	case textPage, actionsPage, aboutPage:
		return nil
	}

	return errors.New("a stored report has a page of an unknown component: " + at.Component)
}

func (d *Definition) measure(id string) *Measure {
	for i := range d.Measures {
		if d.Measures[i].ID == id {
			return &d.Measures[i]
		}
	}

	return nil
}

func (d *Definition) group(id string) *Group {
	for i := range d.Groups {
		if d.Groups[i].ID == id {
			return &d.Groups[i]
		}
	}

	return nil
}

func (d *Definition) page(id string) *Page {
	for i := range d.Pages {
		if d.Pages[i].ID == id {
			return &d.Pages[i]
		}
	}

	return nil
}

// devices are the report's devices, each once, in the order they are named.
func (d *Definition) devices() []string {
	seen, listed := map[string]bool{}, []string{}
	for _, measure := range d.Measures {
		for _, reading := range measure.Readings {
			if !seen[reading.DeviceUUID] {
				seen[reading.DeviceUUID] = true
				listed = append(listed, reading.DeviceUUID)
			}
		}
	}

	return listed
}

// readings are the report's readings, each once.
func (d *Definition) readings() []Reading {
	seen, listed := map[Reading]bool{}, []Reading{}
	for _, measure := range d.Measures {
		for _, reading := range measure.Readings {
			if !seen[reading] {
				seen[reading] = true
				listed = append(listed, reading)
			}
		}
	}

	return listed
}

// has is whether the measure has a reading of the device.
func (m *Measure) has(device string) bool {
	for _, reading := range m.Readings {
		if reading.DeviceUUID == device {
			return true
		}
	}

	return false
}
