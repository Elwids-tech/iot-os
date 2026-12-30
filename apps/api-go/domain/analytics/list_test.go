package analytics

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"app/support/php"
)

func TestTheListIsTheContract(t *testing.T) {
	contract, err := os.ReadFile("../../../../contracts/analytics/v1/activities.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(contract, listJSON) {
		t.Error("domain/analytics/activities.json is not contracts/analytics/v1/activities.json: copy it")
	}
}

// The list is whole: every detail an activity names is described, none has a name the
// platform fills in itself, and a kind that is not known would let nothing through.
func TestTheListIsWhole(t *testing.T) {
	own := []string{"organization", "module", "can_manage", "device", "installed", "app_version", "$geoip_disable"}
	for name, each := range list.Activities {
		if each.Module != "dashboards" && each.Module != "alerts" {
			t.Errorf("%s: module %q", name, each.Module)
		}
		for _, key := range slices.Concat(each.Requires, each.MayHave) {
			if _, described := list.Details[key]; !described {
				t.Errorf("%s names %s, which is not described", name, key)
			}
			if slices.Contains(own, key) {
				t.Errorf("%s: %s is the platform's to say", name, key)
			}
		}
	}
	for key, each := range list.Details {
		worded := each.Kind == kindWord || each.Kind == kindWords
		if !worded && each.Kind != kindID && each.Kind != kindCount && each.Kind != kindFlag {
			t.Errorf("%s: kind %q", key, each.Kind)
		}
		if worded != (len(each.Words) > 0) {
			t.Errorf("%s: %s with %d words", key, each.Kind, len(each.Words))
		}
	}
}

func TestWhatTheListAllows(t *testing.T) {
	const board = `"dashboard": "6F0C9F0E-4a55-4d3a-9d43-3f3c3f0a1b2c"`
	for _, each := range []struct {
		why, name, details string
		allowed            bool
	}{
		{"everything it needs", "panel_editor_opened", `{` + board + `, "panel_type": "gauge", "is_new": true}`, true},
		{"a detail it may have", "dashboard_save_failed", `{` + board + `, "reason": "no_name", "panel_type": "gauge"}`, true},
		{"without the detail it may have", "dashboard_save_failed", `{` + board + `, "reason": "no_name"}`, true},
		{"the largest count", "dashboard_edit_discarded", `{` + board + `, "panels_added": 10000}`, true},
		{"words", "alerts_viewed", `{"grouping": "grouped", "filters": ["search", "place"]}`, true},
		{"no words", "alerts_viewed", `{"grouping": "grouped", "filters": []}`, true},

		{"an unknown name", "dashboard_deleted", `{` + board + `}`, false},
		{"an unknown detail", "alert_commented", `{"alert": "6f0c9f0e-4a55-4d3a-9d43-3f3c3f0a1b2c", "comment": "Call Mona"}`, false},
		{"a detail of another activity", "alert_commented", `{"alert": "6f0c9f0e-4a55-4d3a-9d43-3f3c3f0a1b2c", "count": 1}`, false},
		{"a missing detail", "panel_editor_opened", `{` + board + `, "is_new": true}`, false},
		{"no details", "panel_editor_opened", `{}`, false},
		{"an unlisted word", "panel_editor_opened", `{` + board + `, "panel_type": "Boiler room", "is_new": true}`, false},
		{"text for an id", "alert_commented", `{"alert": "Boiler room"}`, false},
		{"nothing for an id", "alert_commented", `{"alert": null}`, false},
		{"a number for a flag", "panel_editor_opened", `{` + board + `, "panel_type": "gauge", "is_new": 1}`, false},
		{"text for a count", "dashboard_edit_discarded", `{` + board + `, "panels_added": "3"}`, false},
		{"a part for a count", "dashboard_edit_discarded", `{` + board + `, "panels_added": 1.5}`, false},
		{"a count too large", "dashboard_edit_discarded", `{` + board + `, "panels_added": 10001}`, false},
		{"a count below nothing", "dashboard_edit_discarded", `{` + board + `, "panels_added": -1}`, false},
		{"a word twice", "alerts_viewed", `{"grouping": "grouped", "filters": ["search", "search"]}`, false},
		{"an unlisted word among words", "alerts_viewed", `{"grouping": "grouped", "filters": ["search", "pump"]}`, false},
		{"a word for words", "alerts_viewed", `{"grouping": "grouped", "filters": "search"}`, false},
		{"words for a word", "alerts_viewed", `{"grouping": ["grouped"], "filters": []}`, false},
	} {
		decoded, _ := php.Decode([]byte(each.details))
		given, _ := php.ObjectOf(decoded)
		module, details, allowed := checked(each.name, given)
		if allowed != each.allowed {
			t.Errorf("%s: allowed is %v", each.why, allowed)
		}
		if allowed && (module == "" || len(details) != len(given.Keys)) {
			t.Errorf("%s: %q %v", each.why, module, details)
		}
	}
	decoded, _ := php.Decode([]byte(`{` + board + `, "panels_added": 1}`))
	given, _ := php.ObjectOf(decoded)
	if _, details, _ := checked("dashboard_edit_discarded", given); details["dashboard"] != "6f0c9f0e-4a55-4d3a-9d43-3f3c3f0a1b2c" {
		t.Errorf("one dashboard would count as two: %v", details)
	}
}

// Eight requests may wait for an answer; a ninth is dropped, and one can be sent again once
// one of them ends.
func TestANinthRequestAtOnceIsDropped(t *testing.T) {
	var mu sync.Mutex
	posted := 0
	started, answer := make(chan struct{}, 20), make(chan struct{})
	s := newSender(func(context.Context, *Request) (int, error) {
		mu.Lock()
		posted++
		mu.Unlock()
		started <- struct{}{}
		<-answer

		return 200, nil
	})
	var waiting sync.WaitGroup
	for range atOnce {
		waiting.Go(func() { s.send(t.Context(), &Request{}) })
	}
	for range atOnce {
		<-started
	}
	s.send(t.Context(), &Request{})
	if posted != atOnce {
		t.Errorf("%d requests were open at once", posted)
	}
	close(answer)
	waiting.Wait()
	s.send(t.Context(), &Request{})
	if posted != atOnce+1 {
		t.Errorf("%d requests in all: a place was not given back", posted)
	}
}

// What is lost is said once a minute, without what it held.
func TestALostRequestIsSaidOnceAndWithoutContent(t *testing.T) {
	var said bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&said, nil)))
	defer slog.SetDefault(before)

	s := newSender(func(context.Context, *Request) (int, error) { return 401, nil })
	for range 3 {
		s.send(t.Context(), &Request{url: "https://eu.example.test/capture", key: "phc_secret", body: []byte(`{"event":"alert_commented"}`)})
	}
	if text := said.String(); strings.Count(text, "\n") != 1 || !strings.Contains(text, "answered 401") {
		t.Errorf("said: %s", text)
	}
	for _, never := range []string{"phc_secret", "alert_commented", "example.test"} {
		if strings.Contains(said.String(), never) {
			t.Errorf("the log names %s: %s", never, said.String())
		}
	}
}
