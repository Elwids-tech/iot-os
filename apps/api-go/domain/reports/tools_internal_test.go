package reports

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"app/support/php"
)

// An answer for an agent stays within its size: a chart has at most 60 points for each line, and
// of a report of twenty pages less, which every such page says.
func TestContentWithinAnAnswer(t *testing.T) {
	content := &Content{}
	for i := range 19 {
		points := make([]TrendPoint, 744)
		for hour := range points {
			value, lowest, highest := float64(hour%4), 0.0, float64(hour)
			points[hour] = TrendPoint{At: time.Date(2026, 11, 1, hour, 0, 0, 0, time.UTC), Value: &value, Lowest: &lowest, Highest: &highest}
		}
		words := &Said{Text: fmt.Sprintf("Message %d", i), By: "person"}
		content.Pages = append(content.Pages, ContentPage{ID: fmt.Sprintf("p%d", i), Component: "trend", Message: words,
			Trend: &ShownTrend{Kind: "line", Series: []TrendShown{{Name: "Room 1", Points: points}, {Name: "Room 2", Points: points}}}})
	}
	shown := func(content *Content, whole bool, room int) (points int, page *php.Object) {
		t.Helper()
		document, err := content.within(whole, room)
		if err != nil {
			t.Fatal(err)
		}
		if size := len(php.EncodeFlags(document, true, true)); size > room {
			t.Errorf("the answer has %d characters of %d", size, room)
		}
		fields, _ := php.ObjectOf(document)
		page, _ = php.ObjectOf(fields.Values["pages"].(php.List)[0])
		if trend, found := php.ObjectOf(page.Values["trend"]); found {
			series, _ := php.ObjectOf(trend.Values["series"].(php.List)[0])
			points = len(series.Values["points"].(php.List))
		}

		return points, page
	}
	points, page := shown(content, false, 10_000_000)
	if left := page.Values["left_out"]; points != 58 || left != "Each point here is 13 points of the chart together, with their average, lowest and highest. Ask for this page with page_id for more." {
		t.Errorf("a chart has %d points and says %v", points, left)
	}
	if points, _ := shown(content, false, 50_000); points == 0 || points > 30 {
		t.Errorf("a long report has %d points for each line", points)
	}
	// Whatever has to go, the words stay.
	if points, page := shown(content, false, 6_000); points != 0 || !strings.Contains(string(php.EncodeFlags(page, true, true)), "Message 0") {
		t.Errorf("without room there are %d points, and the page is %v", points, page)
	}
	content.Pages = content.Pages[:1]
	if points, page := shown(content, true, 10_000_000); points != 744 || page.Values["left_out"] != nil {
		t.Errorf("one page has %d points and says %v", points, page.Values["left_out"])
	}
	if points, page := shown(content, true, 30_000); points < 150 || points > 300 || strings.Contains(fmt.Sprint(page.Values["left_out"]), "page_id") {
		t.Errorf("one long page has %d points and says %v", points, page.Values["left_out"])
	}
	if len(content.Pages[0].Trend.Series[0].Points) != 744 {
		t.Error("the content itself lost its points")
	}
}

func TestPointsPutTogether(t *testing.T) {
	at := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	number := func(value float64) *float64 { return &value }
	used := merged([]TrendPoint{{At: at, Value: number(2), Use: true}, {At: at.Add(time.Hour), Use: true, Cut: true}, {At: at.Add(2 * time.Hour), Value: number(3.5), Use: true}})
	if *used.Value != 5.5 || !used.Cut || !used.At.Equal(at) {
		t.Errorf("use is %v", used)
	}
	line := merged([]TrendPoint{{At: at, Value: number(2), Lowest: number(1), Highest: number(3)}, {At: at.Add(time.Hour), Value: number(4), Lowest: number(-1), Highest: number(9)}})
	if *line.Value != 3 || *line.Lowest != -1 || *line.Highest != 9 {
		t.Errorf("a line is %v, %v, %v", *line.Value, *line.Lowest, *line.Highest)
	}
	if none := merged([]TrendPoint{{At: at}, {At: at}}); none.Value != nil {
		t.Errorf("nothing is %v", *none.Value)
	}
}

// Who may only read a report is never shown its draft (spec 046, US3 scenario 1).
func TestEditionForAnAgent(t *testing.T) {
	editions := []editionRow{{UUID: "december", State: "draft"}, {UUID: "november", State: "issued"}, {UUID: "october", State: "issued"}}
	for _, one := range []struct {
		can         Abilities
		named, want string
	}{{Abilities{Edit: true}, "", "december"}, {Abilities{}, "", "november"}, {Abilities{}, "december", ""}, {Abilities{Edit: true}, "october", "october"}, {Abilities{}, "october", "october"}, {Abilities{}, "gone", ""}} {
		got := ""
		if found := chosen(editions, one.can, one.named); found != nil {
			got = found.UUID
		}
		if got != one.want {
			t.Errorf("with %v and %q it is %q, not %q", one.can, one.named, got, one.want)
		}
	}
}
