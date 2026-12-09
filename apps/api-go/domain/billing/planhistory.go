package billing

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"go.laravel.com/db"

	"app/support/api"
)

// HistoryActor is who made a change, or nil for the rollout and the server.
type HistoryActor struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// HistoryChange is BillingAccountChangeResource: one field, before and after, as text.
type HistoryChange struct {
	Field string  `json:"field"`
	From  *string `json:"from"`
	To    *string `json:"to"`
}

// HistoryEntry is BillingAccountHistoryResource: by action, an entry also carries the
// organization, the owner or the changed fields.
type HistoryEntry struct {
	At           string          `json:"at"`
	Action       string          `json:"action"`
	Actor        *HistoryActor   `json:"actor"`
	Organization *HistoryNamed   `json:"organization,omitempty"`
	User         *HistoryActor   `json:"user,omitempty"`
	Changes      []HistoryChange `json:"changes,omitempty"`
}

// HistoryNamed is an organization an entry names.
type HistoryNamed struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// planActions are PlanHistory::ACTIONS.
var planActions = map[string]string{
	"billing_plan.created": "created", "billing_plan.updated": "updated", "billing_plan.archived": "archived",
	"billing_plan.restored": "restored", "billing_plan.prices_set": "updated",
}

func textOf(value string) *string { return &value }

// changeText is BillingAccountChange::text: `(string)` of what JSON held, null kept.
func changeText(value any) *string {
	switch value := value.(type) {
	case nil:
		return nil
	case string:
		return &value
	case bool:
		if value {
			return textOf("1")
		}

		return textOf("")
	case json.Number:
		return textOf(value.String())
	}
	encoded, _ := json.Marshal(value)

	return textOf(string(encoded))
}

// planHistory is PlanHistory::for: the plan's audited changes, newest first.
func planHistory(ctx context.Context, uuid string) ([]HistoryEntry, error) {
	rows, err := db.Select[struct {
		Event      string
		CreatedAt  time.Time
		Properties string
		ActorID    *int64
		ActorName  *string
	}](ctx, `select event.event, event.created_at, event.properties::text as properties, person.id as actor_id, person.name as actor_name
		from public.activity_log event left join public.users person on person.id = event.causer_id
		where event.subject_uuid = ? and event.event in ('billing_plan.created', 'billing_plan.updated', 'billing_plan.archived', 'billing_plan.restored', 'billing_plan.prices_set')
		order by event.created_at desc, event.id desc limit 100`, uuid)
	if err != nil {
		return nil, err
	}
	entries := make([]HistoryEntry, 0, len(rows))
	for _, row := range rows {
		entry := HistoryEntry{At: api.Time(row.CreatedAt), Action: planActions[row.Event]}
		if row.ActorID != nil {
			entry.Actor = &HistoryActor{ID: *row.ActorID, Name: *row.ActorName}
		}
		decoder := json.NewDecoder(strings.NewReader(row.Properties))
		decoder.UseNumber()
		var details map[string]any
		_ = decoder.Decode(&details)
		entry.Changes = planChanges(details)
		entries = append(entries, entry)
	}

	return entries, nil
}

// planChanges are PlanHistory::changes: the fields, the prices set for next month, and
// the allowances in the enum's order.
func planChanges(details map[string]any) []HistoryChange {
	var list []HistoryChange
	if changes, isMap := details["changes"].(map[string]any); isMap {
		for _, field := range sortedKeys(changes) {
			change, _ := changes[field].(map[string]any)
			list = append(list, HistoryChange{field, changeText(change["from"]), changeText(change["to"])})
		}
	}
	from, fromMap := details["from"].(map[string]any)
	to, toMap := details["to"].(map[string]any)
	if effective, set := details["effective_from"]; set && effective != nil && fromMap && toMap {
		day := ""
		if text, isText := effective.(string); isText {
			if parsed, err := time.Parse("2006-01-02", text[:min(len(text), 10)]); err == nil {
				day = parsed.Format("2 Jan 2006")
			}
		}
		for _, field := range append(append([]string{}, priceKinds...), "data_point_block_size") {
			before, after := wholeOf(from[field]), wholeOf(to[field])
			if before == after {
				continue
			}
			text := moneyFormat
			if field == "data_point_block_size" {
				text = numberFormat
			}
			list = append(list, HistoryChange{field, textOf(text(before)), textOf(text(after) + " from " + day)})
		}
	}
	allowances, _ := details["allowances"].(map[string]any)
	for _, kind := range allowanceKinds {
		change, present := allowances[kind.Name]
		if !present {
			continue
		}
		var before, after any = "default", change
		if pair, isMap := change.(map[string]any); isMap {
			before, after = "default", "default"
			if value, set := pair["from"]; set {
				before = value
			}
			if value, set := pair["to"]; set {
				after = value
			}
		} else if _, isList := change.([]any); isList {
			// An empty PHP array is a list in JSON, and is_array all the same.
			before, after = "default", "default"
		}
		list = append(list, HistoryChange{kind.Name, textOf(allowanceText(before, kind)), textOf(allowanceText(after, kind))})
	}

	return list
}

// allowanceText is PlanHistory::allowance: a number, "Unlimited", "Default", or On/Off
// for a switch.
func allowanceText(value any, kind allowanceKind) string {
	switch {
	case value == "default":
		return "Default"
	case kind.Switch:
		if wholeOf(value) == 1 {
			return "On"
		}

		return "Off"
	case value == nil:
		return "Unlimited"
	}

	return numberFormat(wholeOf(value))
}

// wholeOf is PHP's `(int)` of a value JSON held.
func wholeOf(value any) int64 {
	switch value := value.(type) {
	case json.Number:
		if whole, err := value.Int64(); err == nil {
			return whole
		}
		if f, err := value.Float64(); err == nil {
			return int64(f)
		}
	case string:
		return int64(phpInt(value))
	case bool:
		if value {
			return 1
		}
	}

	return 0
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sortJSONB(keys)

	return keys
}

// sortJSONB orders keys as PostgreSQL's jsonb keeps them: shorter first, then by bytes.
func sortJSONB(keys []string) {
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && jsonbBefore(keys[j], keys[j-1]); j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
}

func jsonbBefore(a, b string) bool {
	if len(a) != len(b) {
		return len(a) < len(b)
	}

	return a < b
}
