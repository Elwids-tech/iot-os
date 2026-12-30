package reports

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"app/domain/devices"
)

// The alerts of a period (FR-013; research R9): those the inbox shows, without muted ones, counted
// from when they were raised. Thousands are kept as counts for each set of devices, with the ones a
// page could show.

// alertsRead are the alerts behind a calculation.
type alertsRead struct {
	// Key says what was asked: the devices, the periods and the alerts an author chose.
	Key      string      `json:"key"`
	Current  []alertSet  `json:"current"`
	Compared []alertSet  `json:"compared"`
	Chosen   []keptAlert `json:"chosen"`
}

// alertSet are the alerts that are about the same devices.
type alertSet struct {
	Devices []string `json:"devices"`
	Count   int      `json:"count"`
	Muted   int      `json:"muted"`
	// Top are the most severe and then the longest, and Longest the longest of all.
	Top     []keptAlert `json:"top"`
	Longest *keptAlert  `json:"longest"`
}

type keptAlert struct {
	UUID      string    `json:"uuid"`
	Name      string    `json:"name"`
	Severity  string    `json:"severity"`
	StartedAt time.Time `json:"started_at"`
	// Seconds is how long it lasted, up to the end of the period.
	Seconds     float64 `json:"seconds"`
	ActiveAtEnd bool    `json:"active_at_end"`
}

func severityRank(severity string) int {
	return slices.Index([]string{"info", "warning", "critical"}, severity)
}

// worseFirst orders alerts by severity, then the longest, then the first.
func worseFirst(a, b keptAlert) int {
	return cmp.Or(cmp.Compare(severityRank(b.Severity), severityRank(a.Severity)), longerFirst(a, b))
}

func longerFirst(a, b keptAlert) int {
	return cmp.Or(cmp.Compare(b.Seconds, a.Seconds), a.StartedAt.Compare(b.StartedAt), strings.Compare(a.UUID, b.UUID))
}

// alertsKey names what the alerts of a draft are read for.
func alertsKey(definition *Definition, at frame, chosen []string) string {
	named, listed := definition.devices(), slices.Clone(chosen)
	slices.Sort(named)
	slices.Sort(listed)
	written, _ := json.Marshal([]any{named, at.from.UTC(), at.until.UTC(), at.beforeFrom.UTC(), at.beforeTo.UTC(), slices.Compact(listed)})
	sum := sha256.Sum256(written)

	return hex.EncodeToString(sum[:16])
}

// chosenAlerts are those the author listed on any page.
func (t Texts) chosenAlerts() []string {
	var chosen []string
	for _, texts := range t {
		chosen = append(chosen, texts.Listed...)
	}
	slices.Sort(chosen)

	return slices.Compact(chosen)
}

func readAlerts(ctx context.Context, organization int64, definition *Definition, at frame, chosen []string) (*alertsRead, error) {
	read := &alertsRead{Key: alertsKey(definition, at, chosen), Chosen: []keptAlert{}}
	raised, err := devices.AlertsRaised(ctx, organization, definition.devices(), at.from, at.until)
	if err != nil {
		return nil, err
	}
	read.Current = setsOf(raised, at.until, maxListed)
	for _, one := range raised {
		if slices.Contains(chosen, one.UUID) {
			read.Chosen = append(read.Chosen, keptOf(one, at.until))
		}
	}
	if at.before != nil {
		if raised, err = devices.AlertsRaised(ctx, organization, definition.devices(), at.beforeFrom, at.beforeTo); err != nil {
			return nil, err
		}
		// Only how many there were is shown.
		read.Compared = setsOf(raised, at.beforeTo, 0)
	}
	named := []*keptAlert{}
	for i := range read.Current {
		set := &read.Current[i]
		for j := range set.Top {
			named = append(named, &set.Top[j])
		}
		named = append(named, set.Longest)
	}
	for i := range read.Chosen {
		named = append(named, &read.Chosen[i])
	}
	uuids := []string{}
	for _, one := range named {
		if one != nil {
			uuids = append(uuids, one.UUID)
		}
	}
	names, err := devices.AlertNames(ctx, organization, uuids)
	if err != nil {
		return nil, err
	}
	for _, one := range named {
		if one != nil {
			one.Name = names[one.UUID]
		}
	}

	return read, nil
}

func keptOf(one devices.RaisedAlert, until time.Time) keptAlert {
	ended, active := until, true
	if one.ClearedAt != nil && !one.ClearedAt.After(until) {
		ended, active = *one.ClearedAt, false
	}

	return keptAlert{UUID: one.UUID, Severity: one.Severity, StartedAt: one.StartedAt.UTC(), Seconds: max(ended.Sub(one.StartedAt).Seconds(), 0), ActiveAtEnd: active}
}

// setsOf counts alerts by the devices they are about, and keeps the most worth showing of each.
func setsOf(raised []devices.RaisedAlert, until time.Time, most int) []alertSet {
	at, sets := map[string]int{}, []alertSet{}
	for _, one := range raised {
		key := strings.Join(one.Devices, ",")
		if _, known := at[key]; !known {
			at[key] = len(sets)
			sets = append(sets, alertSet{Devices: one.Devices, Top: []keptAlert{}})
		}
		set := &sets[at[key]]
		if one.Muted {
			set.Muted++

			continue
		}
		set.Count++
		if most == 0 {
			continue
		}
		kept := keptOf(one, until)
		if set.Longest == nil || longerFirst(kept, *set.Longest) < 0 {
			set.Longest = &kept
		}
		if place, _ := slices.BinarySearchFunc(set.Top, kept, worseFirst); place < most {
			set.Top = slices.Insert(set.Top, place, kept)
			set.Top = set.Top[:min(len(set.Top), most)]
		}
	}

	return sets
}

// alertsAbout counts the alerts of some devices. One that is about several of them counts once.
func alertsAbout(sets []alertSet, named []string) alertSet {
	together := alertSet{}
	for _, set := range sets {
		if !slices.ContainsFunc(set.Devices, func(device string) bool { return slices.Contains(named, device) }) {
			continue
		}
		together.Count += set.Count
		together.Muted += set.Muted
		together.Top = append(together.Top, set.Top...)
		if set.Longest != nil && (together.Longest == nil || longerFirst(*set.Longest, *together.Longest) < 0) {
			together.Longest = set.Longest
		}
	}
	slices.SortFunc(together.Top, worseFirst)

	return together
}

func (c *composer) alertsPage(asked *Alerts, chosen []string) *ShownAlerts {
	shown := &ShownAlerts{Groups: []AlertsGroup{}, Listed: []ListedAlert{}}
	if c.alerts == nil {
		shown.Problem = &Problem{problemCalculating, "The alerts are still being read."}

		return shown
	}
	named := c.definition.devices()
	if asked.Of != nil && asked.Of.Group != nil {
		named = c.definition.group(*asked.Of.Group).DeviceUUIDs
	}
	here := alertsAbout(c.alerts.Current, named)
	shown.Count, shown.Muted = here.Count, here.Muted
	if c.at.before != nil {
		shown.ComparedCount = new(alertsAbout(c.alerts.Compared, named).Count)
	}
	if here.Muted > 0 {
		verb := " were muted and are not counted."
		if here.Muted == 1 {
			verb = " was muted and is not counted."
		}
		c.note(noteMuted, counted(here.Muted, "more alert")+" of "+c.at.name(false)+verb)
	}
	if asked.Show == "groups" {
		for _, row := range c.gather("groups", c.measures(), nil) {
			if asked.Of != nil && asked.Of.Group != nil && (row.group == nil || *row.group != *asked.Of.Group) {
				continue
			}
			found := alertsAbout(c.alerts.Current, row.devices)
			group := AlertsGroup{Name: row.name, Count: found.Count}
			if c.at.before != nil {
				group.ComparedCount = new(alertsAbout(c.alerts.Compared, row.devices).Count)
			}
			if found.Longest != nil {
				group.Longest = new(found.Longest.Name + ", " + dayText(found.Longest.StartedAt, c.at.zone) + ", " + devices.DurationText(found.Longest.Seconds))
			}
			shown.Groups = append(shown.Groups, group)
		}
		if len(chosen) == 0 {
			return shown
		}
	}
	listed := here.Top[:min(len(here.Top), max(asked.Most, 1))]
	if len(chosen) > 0 {
		listed = nil
		for _, one := range c.alerts.Chosen {
			if slices.Contains(chosen, one.UUID) {
				listed = append(listed, one)
			}
		}
		slices.SortFunc(listed, worseFirst)
	}
	for _, one := range listed {
		shown.Listed = append(shown.Listed, ListedAlert{UUID: one.UUID, Name: one.Name, Severity: one.Severity, StartedAt: one.StartedAt, LastedText: devices.DurationText(one.Seconds),
			ActiveAtEnd: one.ActiveAtEnd})
	}
	shown.ShownAll = len(shown.Listed) >= shown.Count

	return shown
}

func (c *composer) measures() []*Measure {
	var all []*Measure
	for i := range c.definition.Measures {
		all = append(all, &c.definition.Measures[i])
	}

	return all
}
