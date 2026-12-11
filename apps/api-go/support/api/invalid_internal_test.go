package api

import (
	"encoding/json"
	"testing"
)

// The errors come out field by field in the order the rules ran, as Laravel's
// MessageBag writes them, on every response.
func TestErrorsKeepTheRulesOrder(t *testing.T) {
	invalid := &Invalid{}
	for _, field := range []string{"provider", "model", "daily_budget_usd", "run_budget_usd", "revision", "api_key"} {
		invalid.Add(field, "The "+field+" field is required.")
	}
	invalid.Add("run_budget_usd", "The per-reply limit cannot be larger than the daily limit.")
	invalid.Add("model", "Choose one of the listed models for this provider.")

	want := `{"provider":["The provider field is required."],` +
		`"model":["The model field is required.","Choose one of the listed models for this provider."],` +
		`"daily_budget_usd":["The daily_budget_usd field is required."],` +
		`"run_budget_usd":["The run_budget_usd field is required.","The per-reply limit cannot be larger than the daily limit."],` +
		`"revision":["The revision field is required."],` +
		`"api_key":["The api_key field is required."]}`
	for range 50 {
		got, err := json.Marshal(orderedErrors{invalid})
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("the errors were written as\n%s\nnot\n%s", got, want)
		}
	}
}
