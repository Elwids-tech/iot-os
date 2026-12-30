package reports

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"app/support/figures"
	"app/support/php"
	"app/support/rules"
)

// What an AI put into a report (FR-024, FR-027): its limits, targets, prices, actions and
// decisions are marked until a person confirms them, because the platform cannot see whether the
// person gave them. A number of an agent's text that is no figure of the report keeps the edition
// from being issued until a person confirms it.

// setBy marks what an AI set or changed. What it left as it was keeps its mark.
func (d *Definition) setBy(origin setBy, before *Definition) {
	if before == nil {
		before = &Definition{}
	}
	for i := range d.Measures {
		measure := &d.Measures[i]
		was := before.measure(measure.ID)
		if was == nil {
			was = &Measure{}
		}
		if measure.Limit != nil {
			measure.Limit.SetBy = string(origin)
			if was.Limit != nil && was.Limit.Value == measure.Limit.Value {
				measure.Limit.SetBy = was.Limit.SetBy
			}
		}
		if measure.Price != nil {
			measure.Price.SetBy = origin
			if was.Price != nil && was.Price.Amount == measure.Price.Amount && was.Price.Currency == measure.Price.Currency {
				measure.Price.SetBy = was.Price.SetBy
			}
		}
	}
	for i := range d.Targets {
		target := &d.Targets[i]
		target.SetBy = origin
		for _, was := range before.Targets {
			if alike(target.Group, was.Group) && alike(target.Value, was.Value) && target.Measure == was.Measure && target.Figure == was.Figure &&
				target.Better == was.Better && target.For == was.For && target.ForDays == was.ForDays {
				target.SetBy = was.SetBy
			}
		}
	}
}

func alike[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

// setBy marks the words, actions and decisions an AI wrote or changed.
func (t Texts) setBy(origin setBy, stored Texts) {
	for id, page := range t {
		was := stored[id]
		for text, before := range map[*Text]*Text{page.Message: was.Message, page.Body: was.Body} {
			if text != nil && text != before {
				text.By = string(origin)
			}
		}
		for i := range page.Actions {
			action := &page.Actions[i]
			action.SetBy = origin
			for _, old := range was.Actions {
				if action.ID == old.ID && action.What == old.What && alike(action.Who, old.Who) && alike(action.ByDate, old.ByDate) && action.State == old.State && alike(action.Note, old.Note) {
					action.SetBy = old.SetBy
				}
			}
		}
		page.DecisionBy = ""
		if page.Decision != nil {
			page.DecisionBy = origin
			if alike(page.Decision, was.Decision) {
				page.DecisionBy = was.DecisionBy
			}
		}
		t[id] = page
	}
}

// with are the texts with what an AI sent over them: a page or a field it does not name stays. It
// may write a message or a body as plain text, and leave out an action's id.
func (t Texts) with(sent php.Value) (php.Value, error) {
	written, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	kept, _ := php.Decode(written)
	texts, _ := php.ObjectOf(kept)
	pages, isObject := php.ObjectOf(sent)
	if !isObject {
		return sent, nil
	}
	for _, id := range pages.Keys {
		fields, isObject := php.ObjectOf(pages.Values[id])
		if !isObject {
			// Null leaves the page as it is, and anything else is refused.
			if pages.Values[id] != nil {
				texts.Set(id, pages.Values[id])
			}

			continue
		}
		page, found := php.ObjectOf(texts.Values[id])
		if !found {
			page = php.NewObject()
		}
		for _, field := range fields.Keys {
			value := fields.Values[field]
			switch words, isText := value.(string); {
			case isText && (field == "message" || field == "body"):
				one := php.NewObject()
				one.Set("text", words)
				value = one
			case field == "actions":
				value = withIds(value)
			}
			page.Set(field, value)
		}
		texts.Set(id, page)
	}

	return texts, nil
}

// withIds gives the actions without an id one.
func withIds(sent php.Value) php.Value {
	items, isList := sent.(php.List)
	if !isList {
		return sent
	}
	taken := map[string]bool{}
	for _, item := range items {
		if action, isObject := php.ObjectOf(item); isObject {
			taken[rules.String(action.Values["id"])] = true
		}
	}
	next, listed := 1, php.List{}
	for _, item := range items {
		if action, isObject := php.ObjectOf(item); isObject && action.Values["id"] == nil {
			for taken["a"+strconv.Itoa(next)] {
				next++
			}
			with := php.NewObject()
			for _, key := range action.Keys {
				with.Set(key, action.Values[key])
			}
			with.Set("id", "a"+strconv.Itoa(next))
			next++
			item = with
		}
		listed = append(listed, item)
	}

	return listed
}

// Replaced are words of a person that somebody else's save took away.
type Replaced struct {
	PageID string `json:"page_id"`
	Field  string `json:"field"`
	Text   string `json:"text"`
}

// replacedIn are a person's own words that are not in the texts any more.
func replacedIn(before, after Texts) []Replaced {
	var found []Replaced
	for _, id := range slices.Sorted(maps.Keys(before)) {
		was, now := before[id], after[id]
		for _, one := range []struct {
			field       string
			before, now *Text
		}{{"message", was.Message, now.Message}, {"body", was.Body, now.Body}} {
			if one.before != nil && one.before.By == "person" && (one.now == nil || one.now.Text != one.before.Text) {
				found = append(found, Replaced{id, one.field, one.before.Text})
			}
		}
		if was.Decision != nil && was.DecisionBy == "" && !alike(was.Decision, now.Decision) {
			found = append(found, Replaced{id, "decision", *was.Decision})
		}
	}

	return found
}

// matched are the texts with the numbers of an AI's words that match no figure of the
// content. It is asked anew each time, since the figures change with the readings. Without all
// figures nobody can say, and only the confirmed ones are named.
func (t Texts) matched(content *Content, complete bool) Texts {
	var known *figures.Known
	marked := Texts{}
	look := func(text *Text) *Text {
		if text == nil || text.By != AgentOrigin && text.By != AssistantOrigin || !complete {
			return text
		}
		if known == nil {
			known = content.known()
		}
		one := *text
		one.Unmatched = []Unmatched{}
		for _, figure := range figures.In(text.Text, known.Units, true) {
			if known.Holds(figure) || slices.ContainsFunc(one.Unmatched, func(other Unmatched) bool { return other.Text == figure.Text }) {
				continue
			}
			missing := Unmatched{Text: figure.Text}
			for _, number := range text.Unmatched {
				if number.Text == figure.Text {
					missing.ConfirmedBy = number.ConfirmedBy
				}
			}
			one.Unmatched = append(one.Unmatched, missing)
		}

		return &one
	}
	for id, page := range t {
		page.Message, page.Body = look(page.Message), look(page.Body)
		marked[id] = page
	}

	return marked
}

// notCalculated are the parts of a document that hold words of a person or an AI, whose numbers
// confirm nothing, and numbers that are no figure.
var notCalculated = []string{"title", "subtitle", "organization", "message", "body", "actions", "decision", "name", "label", "noun", "described",
	"schema_version", "calculation_version", "id", "measure", "device", "reading", "group", "from", "to", "steps"}

// known are the numbers of the document.
func (c *Content) known() *figures.Known {
	known := &figures.Known{Units: slices.Clone(figures.CommonUnits)}
	written, _ := json.Marshal(c)
	document, _ := php.Decode(written)
	var read func(value php.Value, key string)
	read = func(value php.Value, key string) {
		switch v := value.(type) {
		case php.Int, php.Float:
			number, _ := rules.Numeric(v)
			known.Numbers = append(known.Numbers, number)
			if key == "days" {
				known.Seconds = append(known.Seconds, number*86400)
			}
		case string:
			switch {
			case key == "unit":
				known.Unit(v)
			case key == "text" || key == "price" || key == "longest" || strings.HasSuffix(key, "_text"):
				known.Numbers = append(known.Numbers, figures.Values(v)...)
				for _, one := range figures.In(v, nil, true) {
					if one.Seconds != nil {
						known.Seconds = append(known.Seconds, one.Seconds.Value)
					}
				}
			}
		case php.List:
			for _, item := range v {
				read(item, key)
			}
		case *php.Object:
			for _, name := range v.Keys {
				if !slices.Contains(notCalculated, name) {
					read(v.Values[name], name)
				}
			}
		}
	}
	read(document, "")

	return known
}
