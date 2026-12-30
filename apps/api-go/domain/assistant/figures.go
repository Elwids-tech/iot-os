package assistant

import (
	"slices"
	"time"

	"app/support/figures"
	"app/support/php"
)

// Figures come from the platform (spec 045 FR-022, research R5). A number followed by a
// unit or a percent sign must be one a tool returned in the conversation, or one the
// person wrote, allowing for rounding. Dates, counts and names are left alone.

// unconfirmedIn are the figures of an answer that match nothing a tool returned in the
// conversation and nothing the person wrote. The first messages, as many as earlier, were
// there before the reply. doubted are the ones an earlier answer was
// kept with, which its being said before does not confirm. An answer in a conversation
// that looked nothing up is not checked: its figures are the guides' or the person's.
func unconfirmedIn(answer string, messages []chatMessage, earlier int, doubted []string, now time.Time) []string {
	known, looked := figures.Known{Now: now}, false
	read := func(value php.Value) {
		if text, isText := value.(string); isText {
			if inside, isJSON := php.Decode([]byte(text)); isJSON {
				value = inside
			}
		}
		known.Read(value, "")
	}
	for i := range messages {
		message := &messages[i]
		if message.Role == roleUser {
			known.Written = append(known.Written, figures.Values(message.Text)...)
		}
		for _, call := range message.Calls {
			if limit := lookup(call.Arguments, "limit"); limit != nil && call.Name == compareTool {
				known.Read(limit, "")
			}
		}
		for _, result := range message.Results {
			if result.Failed || result.Denied {
				continue
			}
			looked = looked || looksUp(result.Call.Name)
			read(result.Result)
		}
	}
	if !looked {
		return nil
	}
	known.Units = append(known.Units, figures.CommonUnits...)
	known.Numbers = append(known.Numbers, known.Written...)
	// The model is not told every earlier tool answer again, but it is told what it said.
	for i := range messages[:earlier] {
		if messages[i].Role != roleAssistant {
			continue
		}
		for _, one := range figures.In(messages[i].Text, known.Units, true) {
			if slices.Contains(doubted, one.Text) {
				continue
			}
			for _, reading := range one.Readings {
				known.Numbers = append(known.Numbers, reading.Value)
			}
			switch {
			case one.Age:
				known.Ages = append(known.Ages, one.Seconds.Value)
			case one.Seconds != nil:
				known.Seconds = append(known.Seconds, one.Seconds.Value)
			}
		}
	}
	var missing []string
	for _, one := range figures.In(answer, known.Units, known.Timed || len(known.Ages) > 0) {
		if one.Seconds != nil && !one.Age && !known.Timed {
			continue
		}
		if !known.Holds(one) && !slices.Contains(missing, one.Text) {
			missing = append(missing, one.Text)
		}
	}

	return missing
}

// looksUp is whether a tool answers with what the organization stored.
func looksUp(name string) bool {
	return name == compareTool || name == totalUsageTool || name == getReportTool || name == draftReportTool || slices.ContainsFunc(readingTools, func(each struct {
		name string
		run  reads
	}) bool {
		return each.name == name && name != listSitesTool && name != findDevicesTool
	})
}
