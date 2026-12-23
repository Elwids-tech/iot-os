package feature_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"app/tests"
)

// Tours and news from the guides (spec 045 US6, FR-035 to FR-037). The rules a guide is
// checked against are in domain/help/tours_internal_test.go.

const (
	acmeHelp = "/api/v1/organizations/5e4df502-c1d7-437b-a9a5-0a82240b21dc/help"
	newOne   = "2026-12-one-assistant"
)

func newOn(t *testing.T, browser *tests.Browser, page string) []string {
	t.Helper()
	res := browser.Send(http.MethodGet, acmeHelp+"/page?context="+page, nil, nil)
	answers(t, res, http.StatusOK)
	var got struct {
		Data struct {
			News []struct{ ID, Title, Text, Guide string }
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, item := range got.Data.News {
		if item.Title == "" || item.Text == "" || item.Guide == "" {
			t.Errorf("the news is %+v", item)
		}
		ids = append(ids, item.ID)
	}

	return ids
}

func Test_help_says_what_is_new_once_a_person(t *testing.T) {
	// AI is off here: news is in the guides (FR-037).
	client := tests.NewWithEnv(t, map[string]string{"IOT_HELP_AI_ENABLED": "false"})
	client.TravelTo(tests.RecordedAt(t).Add(2 * time.Minute))
	admin, viewer := signedInPerson(t, client, "admin@example.test"), signedInPerson(t, client, "viewer@example.test")
	if is := strings.Join(newOn(t, admin, "dashboards"), " "); is != newOne {
		t.Errorf("new on the dashboards is %q", is)
	}
	if is := newOn(t, admin, "gateways"); len(is) != 0 {
		t.Errorf("new on the gateways is %q", is)
	}

	for range 2 {
		answers(t, admin.Send(http.MethodPost, acmeHelp+"/news/"+newOne+"/seen", nil, nil), http.StatusNoContent)
	}
	answers(t, admin.Send(http.MethodPost, acmeHelp+"/news/nothing/seen", nil, nil), http.StatusNotFound)
	if is := newOn(t, admin, "getting-started"); len(is) != 0 {
		t.Errorf("seen on one page, it is still new on another: %q", is)
	}
	if is := newOn(t, viewer, "dashboards"); len(is) != 1 {
		t.Errorf("one person's look hid it from another: %q", is)
	}

	client.TravelTo(time.Date(2027, 3, 31, 23, 0, 0, 0, time.UTC))
	viewer = signedInPerson(t, client, "viewer@example.test")
	if is := newOn(t, viewer, "dashboards"); len(is) != 1 {
		t.Errorf("on its last day there is %q", is)
	}
	client.TravelTo(time.Date(2027, 4, 1, 1, 0, 0, 0, time.UTC))
	viewer = signedInPerson(t, client, "viewer@example.test")
	if is := newOn(t, viewer, "dashboards"); len(is) != 0 {
		t.Errorf("after its last day there is %q", is)
	}
}

func Test_assistant_offers_a_tour_of_the_guides(t *testing.T) {
	d := dashboardTalk(t)
	type offered struct {
		Tour *struct {
			ID, Title string
			Steps     []struct {
				Page, Control, Text, Done string
				Needs                     *string
			}
		}
	}
	latest := func() offered {
		t.Helper()
		res := d.browser.Send(http.MethodGet, acmeTalks+"/"+d.talk, nil, nil)
		answers(t, res, http.StatusOK)
		var got struct{ Data struct{ Runs []offered } }
		if err := json.Unmarshal([]byte(res.Body), &got); err != nil {
			t.Fatal(err)
		}

		return got.Data.Runs[len(got.Data.Runs)-1]
	}

	d.calls("search_guides", map[string]any{"query": "share a dashboard"})
	if said := d.provider.results(1); !strings.Contains(said[len(said)-1], `"tours":[{"tour_id":"dashboards.share","title":"Share a dashboard"}]`) {
		t.Errorf("the guides answered %s", said[len(said)-1])
	}
	if latest().Tour != nil {
		t.Error("a tour nobody offered is shown")
	}
	d.calls("offer_tour", map[string]any{"tour_id": "dashboards.share"})
	tour := latest().Tour
	if tour == nil || tour.Title != "Share a dashboard" || len(tour.Steps) != 4 || tour.Steps[0].Control != "dashboard.share" || tour.Steps[0].Needs != nil {
		t.Fatalf("the person is offered %+v", tour)
	}
	if refused := d.calls("offer_tour", map[string]any{"tour_id": "button.delete"}); refused.Code != "not_found" {
		t.Errorf("a tour the model made up answered %+v", refused)
	}
	if latest().Tour != nil {
		t.Error("a refused tour is shown")
	}

	// A step the person may not do says what they need.
	d.browser = signedInPerson(t, d.client, "viewer@example.test")
	d.talk = talkTo(t, d.browser)
	d.calls("offer_tour", map[string]any{"tour_id": "dashboards.share"})
	if said := d.provider.results(1); !strings.Contains(said[len(said)-1], `"needs_permission_to":"create dashboards"`) {
		t.Errorf("the model is told %s", said[len(said)-1])
	}
	if tour := latest().Tour; tour == nil || tour.Steps[0].Needs == nil || *tour.Steps[0].Needs != "create dashboards" {
		t.Errorf("a viewer is offered %+v", tour)
	}
}
