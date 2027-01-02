package reports

import (
	"encoding/json"
	"reflect"
	"slices"
	"strconv"
	"time"

	"app/support/api"
	"app/support/php"
)

// Texts are what belongs to one period of a report, by page.
type Texts map[string]PageTexts

// PageTexts are the words on a page.
type PageTexts struct {
	Message *Text `json:"message"`
	Body    *Text `json:"body"`
	// Actions and Decision are for a page of actions.
	Actions  []Action `json:"actions,omitempty"`
	Decision *string  `json:"decision,omitempty"`
	// DecisionBy is who wrote it, while no person has confirmed it.
	DecisionBy setBy `json:"decision_by,omitempty"`
	// MarkedDay is, on a trend, the day from which its bars are drawn stronger.
	MarkedDay *string `json:"marked_day,omitempty"`
	// Listed are the alerts the author chose to list.
	Listed []string `json:"listed,omitempty"`
}

// Text is a text with who wrote it.
type Text struct {
	Text string `json:"text"`
	// By is person, platform, assistant or agent.
	By string `json:"by"`
	// BasedOn are the figures it was written from, null for a person's.
	BasedOn json.RawMessage `json:"based_on"`
	// Unmatched are the numbers of an agent's text that match no figure. Only the confirmed ones
	// are stored: the others follow the figures (matched).
	Unmatched []Unmatched `json:"unmatched"`
}

// Unmatched is one of them, with the person who confirmed it.
type Unmatched struct {
	Text        string `json:"text"`
	ConfirmedBy *int64 `json:"confirmed_by"`
}

// Action is something somebody is to do.
type Action struct {
	ID     string  `json:"id"`
	What   string  `json:"what"`
	Who    *string `json:"who"`
	ByDate *string `json:"by_date"`
	State  string  `json:"state"`
	Note   *string `json:"note"`
	SetBy  setBy   `json:"set_by,omitempty"`
}

func (t PageTexts) empty() bool { return reflect.DeepEqual(t, PageTexts{}) }

// textsFrom reads the texts of a draft, as they were read before, for the pages of the report. A
// text that says what the stored one says keeps who wrote it; any other is this person's.
func textsFrom(value php.Value, definition *Definition, period span, stored Texts) (Texts, *api.Invalid) {
	invalid := &api.Invalid{}
	fields, texts := object(value, "texts", invalid), Texts{}
	for _, id := range fields.object.Keys {
		page := definition.page(id)
		if page == nil {
			fields.refuse(id, "The report has no such page.")

			continue
		}
		if fields.value(id) == nil {
			continue
		}
		if one := pageTextsFrom(fields.sub(id), page, period, stored[id]); !one.empty() {
			texts[id] = one
		}
	}

	return texts, invalid
}

func pageTextsFrom(r *reader, page *Page, period span, stored PageTexts) PageTexts {
	texts := PageTexts{Message: written(r, "message", maxMessage, false, stored.Message), Body: written(r, "body", maxBody, true, stored.Body)}
	if page.Component == actionsPage {
		r.each("actions", 0, maxActions, "action", func(one *reader) {
			action := Action{ID: one.id("id"), What: one.text("what", maxWhat), Who: one.textOrNull("who", maxWho), State: one.one("state", true, "open", "done"),
				Note: one.textOrNull("note", maxNote), SetBy: one.setBy("set_by")}
			if sent := one.value("by_date"); sent != nil {
				text, _ := sent.(string)
				if _, valid := dayOf(text); !valid {
					one.refuse("by_date", "Choose a day.")
				}
				action.ByDate = &text
			}
			if slices.ContainsFunc(texts.Actions, func(other Action) bool { return other.ID == action.ID }) {
				one.refuse("id", "This id is used twice.")
			}
			texts.Actions = append(texts.Actions, action)
		})
		texts.Decision = r.paragraphsOrNull("decision", maxDecision)
		if by := r.setBy("decision_by"); texts.Decision != nil {
			texts.DecisionBy = by
		}
	}
	if page.Component == trendPage && r.value("marked_day") != nil {
		text, _ := r.value("marked_day").(string)
		if on, valid := dayOf(text); !valid || on.Before(period.first) || on.After(period.last) {
			r.refuse("marked_day", "Choose a day of the period.")
		}
		texts.MarkedDay = &text
	}
	if page.Component == alertsPage {
		for i, item := range r.list("listed", 0, maxListed, "alert") {
			alert, valid := uuid(item)
			if !valid {
				r.refuse("listed."+strconv.Itoa(i), "Send a UUID.")
			}
			if !slices.Contains(texts.Listed, alert) {
				texts.Listed = append(texts.Listed, alert)
			}
		}
	}
	if page.Component == aboutPage && !texts.empty() {
		r.invalid.Add(r.path, "This page is written by the platform.")
	}
	// What a client was given for another component comes back as null.
	for _, field := range []string{"actions", "decision", "decision_by", "marked_day", "listed"} {
		if r.object.Values[field] == nil {
			r.taken[field] = true
		}
	}
	r.done()

	return texts
}

// written reads one text. Only its words are read: who wrote it, and from what, is kept here.
func written(r *reader, field string, most int, paragraphs bool, stored *Text) *Text {
	if r.value(field) == nil {
		return nil
	}
	sent := r.sub(field)
	words := sent.textOrNull("text", most)
	if paragraphs {
		words = sent.paragraphsOrNull("text", most)
	}
	for _, kept := range []string{"by", "based_on", "unmatched"} {
		sent.taken[kept] = true
	}
	sent.done()
	switch {
	case words == nil:
		return nil
	case stored != nil && stored.Text == *words:
		return stored
	}

	return &Text{Text: *words, By: "person", Unmatched: []Unmatched{}}
}

// fit leaves out what the pages of a changed report, or another period, no longer have.
func (t Texts) fit(definition *Definition, period span) Texts {
	fitting := Texts{}
	for id, texts := range t {
		page := definition.page(id)
		if page == nil || page.Component == aboutPage {
			continue
		}
		if page.Component != actionsPage {
			texts.Actions, texts.Decision, texts.DecisionBy = nil, nil, ""
		}
		if page.Component != alertsPage {
			texts.Listed = nil
		}
		if texts.MarkedDay != nil {
			if on, _ := time.Parse(day, *texts.MarkedDay); page.Component != trendPage || on.Before(period.first) || on.After(period.last) {
				texts.MarkedDay = nil
			}
		}
		if !texts.empty() {
			fitting[id] = texts
		}
	}

	return fitting
}
