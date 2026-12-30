package reports

import (
	"encoding/json"
	"slices"
)

// Difference is one thing that a change of a report really changes. The assistant tells the person
// these and no others (spec 046 US2).
type Difference struct {
	// Change is added, removed or changed.
	Change string `json:"change"`
	// What is report, period, measure, group, target, page or words.
	What string `json:"what"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// Fields are the parts that differ.
	Fields []string `json:"fields,omitempty"`
}

// part is a part of a report to compare: its name and its fields.
type part struct {
	id, name string
	value    any
}

// differences are what the second report has that the first has not, and the other way round.
func differences(was, is *Proposal) []Difference {
	found := []Difference{}
	a, b := was.Definition, is.Definition
	if a.Title == "" && len(a.Pages) == 0 {
		found = append(found, Difference{Change: "added", What: "report", Name: b.Title})
	} else if fields := fieldsDiffer(map[string]any{"title": a.Title, "subtitle": a.Subtitle, "audience": a.Audience, "timezone": a.Timezone, "comparison": a.Period.Comparison},
		map[string]any{"title": b.Title, "subtitle": b.Subtitle, "audience": b.Audience, "timezone": b.Timezone, "comparison": b.Period.Comparison}); len(fields) > 0 {
		found = append(found, Difference{Change: "changed", What: "report", Name: b.Title, Fields: fields})
	}
	if was.StartsOn != "" && (was.StartsOn != is.StartsOn || was.EndsOn != is.EndsOn || a.Period.Unit != b.Period.Unit) {
		found = append(found, Difference{Change: "changed", What: "period"})
	}
	found = append(found, partsDiffer("measure", a.measured(), b.measured())...)
	found = append(found, partsDiffer("group", a.grouped(), b.grouped())...)
	found = append(found, partsDiffer("target", a.aimed(), b.aimed())...)
	pages := partsDiffer("page", a.paged(), b.paged())
	found = append(found, pages...)

	order := func(d *Definition, other *Definition) []string {
		ids := []string{}
		for _, page := range d.Pages {
			if page.Component != aboutPage && other.page(page.ID) != nil {
				ids = append(ids, page.ID)
			}
		}

		return ids
	}
	if !slices.Equal(order(a, b), order(b, a)) {
		found = append(found, Difference{Change: "changed", What: "report", Name: b.Title, Fields: []string{"order of the pages"}})
	}
	for _, page := range b.Pages {
		if fields := fieldsDiffer(wordsOf(was.Texts[page.ID]), wordsOf(is.Texts[page.ID])); len(fields) > 0 {
			found = append(found, Difference{Change: "changed", What: "words", ID: page.ID, Name: page.Component, Fields: fields})
		}
	}

	return found
}

func (d *Definition) measured() []part {
	parts := make([]part, len(d.Measures))
	for i, one := range d.Measures {
		parts[i] = part{one.ID, one.Name, one}
	}

	return parts
}

func (d *Definition) grouped() []part {
	parts := make([]part, len(d.Groups))
	for i, one := range d.Groups {
		parts[i] = part{one.ID, one.Name, one}
	}

	return parts
}

func (d *Definition) aimed() []part {
	parts := make([]part, len(d.Targets))
	for i, one := range d.Targets {
		id, name := one.Measure+" "+one.Figure, one.Measure
		if measure := d.measure(one.Measure); measure != nil {
			name = measure.Name
		}
		if one.Group != nil {
			id += " " + *one.Group
		}
		parts[i] = part{id, name, one}
	}

	return parts
}

func (d *Definition) paged() []part {
	parts := []part{}
	for _, one := range d.Pages {
		if one.Component != aboutPage {
			parts = append(parts, part{one.ID, one.Component, one})
		}
	}

	return parts
}

func partsDiffer(what string, was, is []part) []Difference {
	found := []Difference{}
	among := func(parts []part, id string) *part {
		if i := slices.IndexFunc(parts, func(one part) bool { return one.id == id }); i >= 0 {
			return &parts[i]
		}

		return nil
	}
	for _, one := range is {
		before := among(was, one.id)
		if before == nil {
			found = append(found, Difference{Change: "added", What: what, ID: one.id, Name: one.name})
		} else if fields := fieldsDiffer(fieldsOf(before.value), fieldsOf(one.value)); len(fields) > 0 {
			found = append(found, Difference{Change: "changed", What: what, ID: one.id, Name: one.name, Fields: fields})
		}
	}
	for _, one := range was {
		if among(is, one.id) == nil {
			found = append(found, Difference{Change: "removed", What: what, ID: one.id, Name: one.name})
		}
	}

	return found
}

func fieldsOf(value any) map[string]any {
	written, _ := json.Marshal(value)
	fields := map[string]any{}
	_ = json.Unmarshal(written, &fields)

	return fields
}

// fieldsDiffer are the names of the fields that differ, in order.
func fieldsDiffer(was, is map[string]any) []string {
	names := []string{}
	for _, fields := range []map[string]any{was, is} {
		for name := range fields {
			one, _ := json.Marshal(was[name])
			two, _ := json.Marshal(is[name])
			if string(one) != string(two) && !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)

	return names
}

// wordsOf is what a page says, without who wrote it.
func wordsOf(page PageTexts) map[string]any {
	words := map[string]any{"actions": page.Actions, "decision": page.Decision, "marked_day": page.MarkedDay, "alerts": page.Listed}
	if len(page.Actions) == 0 {
		words["actions"] = nil
	}
	if len(page.Listed) == 0 {
		words["alerts"] = nil
	}
	for name, text := range map[string]*Text{"message": page.Message, "explanation": page.Body} {
		words[name] = nil
		if text != nil {
			words[name] = text.Text
		}
	}

	return words
}
