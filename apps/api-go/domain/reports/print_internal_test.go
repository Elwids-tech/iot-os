package reports

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"app/support/pdf"
)

// The PDF of a report (spec 046, FR-025): every text of the document stands on its page, and
// nothing is worked out. With API_GO_KEEP_PDFS set to a folder, the examples are kept there.

func fixture(t *testing.T, name string) *Content {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixtures, "fixtures", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	content := &Content{}
	if err := json.Unmarshal(raw, content); err != nil {
		t.Fatal(err)
	}

	return content.inPrint()
}

func logo(t *testing.T) []byte {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, 300, 80))
	for x := range 300 {
		for y := range 80 {
			if (x/20+y/20)%2 == 0 {
				picture.Set(x, y, color.NRGBA{20, 60, 120, 255})
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}

	return out.Bytes()
}

var issuedOn = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

// drawn are the pages' texts, each with its white space as one blank.
func drawn(t *testing.T, content *Content, about printing) (pages []string, file []byte) {
	t.Helper()
	file, err := content.draw(about)
	if err != nil {
		t.Fatal(err)
	}
	for page := range strings.SplitSeq(strings.TrimSuffix(textOf(t, file), "\f"), "\f") {
		pages = append(pages, strings.Join(strings.Fields(page), " "))
	}

	return pages, file
}

// textOf is a PDF's text as poppler reads it, as tests.PDFText does for the packages that may
// import it.
func textOf(t *testing.T, file []byte) string {
	t.Helper()
	read := exec.Command("pdftotext", "-layout", "-", "-")
	read.Stdin = bytes.NewReader(file)
	text, err := read.Output()
	if err != nil {
		t.Fatalf("pdftotext, of poppler: %v", err)
	}

	return string(text)
}

func says(t *testing.T, page string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(page, strings.Join(strings.Fields(want), " ")) {
			t.Errorf("the page does not say %q:\n%s", want, page)
		}
	}
}

func TestEveryExampleIsDrawn(t *testing.T) {
	// How many pages each has: a component goes on to another page only where it has to.
	for name, most := range map[string]int{"management-month": 13, "cold-chain-month": 6, "maintenance-week": 8, "shares-month": 4, "day": 3, "quarter": 5, "no-readings": 10, "long": 37} {
		t.Run(name, func(t *testing.T) {
			content := fixture(t, name)
			about := printing{At: issuedOn, Version: 1, Draft: name == "day"}
			if content.Logo {
				about.Logo = logo(t)
			}
			pages, file := drawn(t, content, about)
			if to := os.Getenv("API_GO_KEEP_PDFS"); to != "" {
				if err := os.WriteFile(filepath.Join(to, name+".pdf"), file, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if len(pages) < len(content.Pages) || len(pages) > most {
				t.Errorf("%d pages of a report are %d of a PDF, at most %d", len(content.Pages), len(pages), most)
			}
			at := 0
			for i, page := range pages {
				says(t, page, "Page "+strconv.Itoa(i+1)+" of "+strconv.Itoa(len(pages)))
				if about.Draft {
					says(t, page, "Draft", "not issued")
				} else {
					says(t, page, "Issued on 3 December 2026")
				}
			}
			// Each page's texts follow the page's before it.
			for _, page := range content.Pages {
				wants := printed(&page)
				for at < len(pages) && page.Message != nil && !strings.Contains(pages[at], strings.Join(strings.Fields(page.Message.Text), " ")) {
					at++
				}
				if at == len(pages) {
					t.Fatalf("page %s is not drawn", page.ID)
				}
				rest := strings.Join(pages[at:], " ")
				for _, want := range wants {
					says(t, rest, want)
				}
			}
			again, err := content.draw(about)
			if err != nil || !bytes.Equal(again, file) {
				t.Errorf("drawn again it has other bytes: %v", err)
			}
		})
	}
}

// printed are the texts of a page that no page may lack. A name in a narrow column goes over
// lines among the cells beside it, so names are looked for by their first word.
func printed(page *ContentPage) []string {
	texts := []string{}
	if page.Message != nil {
		texts = append(texts, page.Message.Text)
	}
	if page.Body != nil {
		for word := range strings.FieldsSeq(page.Body.Text) {
			texts = append(texts, word)
		}
	}
	cell := func(name string, cells []*Cell) {
		texts = append(texts, strings.Fields(name)[0])
		for _, one := range cells {
			if one != nil && one.Value != nil {
				texts = append(texts, one.Text)
			}
		}
	}
	for _, figure := range page.Figures {
		texts = append(texts, strings.Fields(figure.Text)...)
	}
	if shown := page.Comparison; shown != nil {
		for _, row := range shown.Rows {
			cell(row.Name, row.Cells)
		}
		if shown.Combined != nil {
			cell(shown.Combined.Name, shown.Combined.Cells)
		}
		if shown.Shares != nil {
			for _, part := range shown.Shares.Parts {
				texts = append(texts, part.Text)
			}
		}
	}
	for _, action := range page.Actions {
		texts = append(texts, strings.Fields(action.What)...)
	}
	for _, note := range page.Notes {
		texts = append(texts, strings.Fields(note.Message)...)
	}
	for _, device := range page.Devices {
		texts = append(texts, strings.Fields(device.Device)[0])
	}

	return texts
}

func TestTheHeadOfAPrintedPage(t *testing.T) {
	content := fixture(t, "management-month")
	plain, small := drawn(t, content, printing{At: issuedOn, Version: 1})
	branded, large := drawn(t, content, printing{At: issuedOn, Version: 2, Logo: logo(t)})
	says(t, plain[0], content.Title, "November 2026, compared with October 2026", content.Organization)
	says(t, branded[0], "November 2026, compared with October 2026 · version 2")
	// The logo stands for the name at the top; the foot has the name all the same.
	for i := range plain {
		if with, without := strings.Count(branded[i], content.Organization), strings.Count(plain[i], content.Organization); with != without-1 {
			t.Errorf("page %d has the name %d times with a logo and %d without", i+1, with, without)
		}
	}
	if images := func(file []byte) int { return bytes.Count(file, []byte("/Subtype /Image")) }; images(small) != 0 || images(large) == 0 {
		t.Errorf("there are %d and %d pictures", images(small), images(large))
	}
	if _, err := content.draw(printing{At: issuedOn, Version: 1, Logo: []byte("not a picture")}); err == nil {
		t.Error("a logo that is no picture was drawn")
	}
}

// A long table goes on to other pages under the same message.
func TestRowsGoOnUnderTheSameMessage(t *testing.T) {
	content := fixture(t, "long")
	content.Pages = content.Pages[:1]
	pages, _ := drawn(t, content, printing{At: issuedOn, Version: 1})
	if len(pages) < 3 {
		t.Fatalf("%d rows stand on %d pages", len(content.Pages[0].Comparison.Rows), len(pages))
	}
	order := -1
	for i, page := range pages {
		message := strings.Join(strings.Fields(content.Pages[0].Message.Text), " ")
		says(t, page, message)
		page = strings.Replace(page, message, "", 1)
		for n, row := range content.Pages[0].Comparison.Rows {
			if strings.Contains(page, " "+row.Cells[0].Text+" ") && strings.Contains(page, strings.Join(strings.Fields(row.Name)[:3], " ")+" ") {
				if order = max(order, n); order > n {
					t.Errorf("row %d comes again on page %d", n, i+1)
				}
			}
		}
	}
	if order != len(content.Pages[0].Comparison.Rows)-1 {
		t.Errorf("the last row drawn is %d", order)
	}
}

// Beside a doughnut the target stands under the change, inside the page.
func TestATargetBesideADoughnut(t *testing.T) {
	content := fixture(t, "shares-month")
	content.Pages = content.Pages[:1]
	content.Pages[0].Comparison.Combined.Cells[0].Target = &ShownTarget{Text: "1,000,000 m", DifferenceText: "310,000 m over target", Met: new(false)}
	pages, file := drawn(t, content, printing{At: issuedOn, Version: 1})
	says(t, pages[0], "310,000 m over target")
	if strings.Contains(pages[0], "Against") {
		t.Error("the target has a column of its own")
	}
	// Poppler gives each word its place.
	read := exec.Command("pdftotext", "-bbox", "-", "-")
	read.Stdin = bytes.NewReader(file)
	placed, err := read.Output()
	if err != nil {
		t.Fatal(err)
	}
	words := regexp.MustCompile(`xMax="([0-9.]+)"`).FindAllSubmatch(placed, -1)
	if len(words) == 0 {
		t.Fatal("no word has a place")
	}
	for _, word := range words {
		if right, _ := strconv.ParseFloat(string(word[1]), 64); right > pdf.WideWidth-edge+0.5 {
			t.Errorf("a word ends at %.1f, beyond the margin at %.1f", right, pdf.WideWidth-edge)
		}
	}
}

// What the charts are given is the document's: its values at their moments, and its gaps.
func TestChartsHaveTheDocumentsValues(t *testing.T) {
	on := func(name, id string) (*printer, *ShownTrend) {
		content := fixture(t, name)
		p := &printer{Document: pdf.NewWide("", "", issuedOn), content: content, zone: time.UTC}
		var err error
		if p.zone, err = time.LoadLocation(content.Timezone); err != nil {
			t.Fatal(err)
		}
		first, _ := dayOf(content.Period.StartsOn)
		last, _ := dayOf(content.Period.EndsOn)
		p.from, p.to = span{first, last}.moments(p.zone)
		i := slices.IndexFunc(content.Pages, func(page ContentPage) bool { return page.ID == id })

		return p, content.Pages[i].Trend
	}
	for _, one := range [][2]string{{"management-month", "p3"}, {"cold-chain-month", "p4"}, {"maintenance-week", "p4"}, {"day", "p2"}} {
		p, shown := on(one[0], one[1])
		looks, given, slots := make([]int, len(shown.Series)), 0, 0
		if shown.Kind == "use" {
			uses := p.useChart(shown, pdf.Scale{}, nil, looks)
			for _, slot := range uses.Slots {
				given += len(slot.Bars)
			}
			slots = len(uses.Slots)
		} else {
			for _, line := range p.lineChart(shown, pdf.Scale{}, nil, looks).Lines {
				slots = max(slots, len(line.Points))
				for i, point := range line.Points {
					if point.Value != nil {
						given++
					}
					if point.At < 0 || point.At > 1 || i > 0 && point.At <= line.Points[i-1].At {
						t.Errorf("%s: point %d is at %.3f", one[0], i, point.At)
					}
				}
			}
		}
		known, all := 0, 0
		for _, series := range shown.Series {
			all = max(all, len(series.Points))
			for _, point := range series.Points {
				if point.Value != nil {
					known++
				}
			}
		}
		if known == 0 || given != known || slots < all {
			t.Errorf("%s: of %d values %d are drawn, and of %d moments %d", one[0], known, given, all, slots)
		}
	}
}

func TestWhatThePDFCannotPrint(t *testing.T) {
	content := fixture(t, "management-month")
	if found, err := content.unprintable(); err != nil || len(found) != 0 {
		t.Fatalf("%v: %v", found, err)
	}
	content.Title = "Überprüfung für Łódź, Αθήνα и Москва"
	if found, err := content.unprintable(); err != nil || len(found) != 0 {
		t.Errorf("Latin, Greek and Cyrillic are refused: %v, %v", found, err)
	}
	content.Subtitle = new("مراجعة")
	content.Pages[1].Message.Text = "Compressed air 圧縮空気 圧縮空気"
	found, err := content.unprintable()
	if err != nil || len(found) != 2 || found[0].page != nil || *found[1].page != content.Pages[1].ID || !slices.Equal(found[1].words, []string{"圧縮空気"}) {
		t.Errorf("found %+v: %v", found, err)
	}
}

// The first week of a period stands beside the first of the period before, whatever days they
// begin on.
func TestWeeksStandSideBySide(t *testing.T) {
	content := fixture(t, "quarter")
	at := slices.IndexFunc(content.Pages, func(page ContentPage) bool { return page.Trend != nil })
	zone, _ := time.LoadLocation(content.Timezone)
	first, _ := dayOf(content.Period.StartsOn)
	chart := (&printer{content: content, zone: zone, from: midnight(first, zone)}).useChart(content.Pages[at].Trend, pdf.Scale{}, nil, []int{0, 0})
	if len(chart.Slots) != 14 {
		t.Errorf("%d weeks", len(chart.Slots))
	}
	for i, slot := range chart.Slots {
		if len(slot.Bars) != 2 {
			t.Errorf("week %d has %d bars", i, len(slot.Bars))
		}
	}
}

// A time has its target like any figure: on its row, on the total, and as a mark on the bars.
func TestATimeAgainstItsTarget(t *testing.T) {
	content := fixture(t, "cold-chain-month")
	content.Pages = content.Pages[1:2]
	times := content.Pages[0].Times
	if times.targeted() {
		t.Fatal("the example has a target already")
	}
	pages, _ := drawn(t, content, printing{At: issuedOn, Version: 1})
	if strings.Contains(pages[0], "Against") {
		t.Errorf("without a target there is a column for one: %s", pages[0])
	}
	times.Combined.Target = &ShownTarget{Value: 18000, Text: "5 h", DifferenceText: "50 min under target", Met: new(true)}
	if pages, _ = drawn(t, content, printing{At: issuedOn, Version: 1}); !strings.Contains(pages[0], "50 min under target") || strings.Contains(pages[0], "October 2026 Target") {
		t.Errorf("a target of the total alone is drawn as %s", pages[0])
	}
	times.Rows[0].Target = &ShownTarget{Value: 3600, Text: "1 h", DifferenceText: "1 h 10 min over target", Met: new(false)}
	pages, _ = drawn(t, content, printing{At: issuedOn, Version: 1})
	says(t, pages[0], "Against its target", "1 h 10 min over target", "50 min under target")
	file := slidesOf(t, content, printing{At: issuedOn, Version: 1})
	if whole := strings.Join(slices.Collect(maps.Values(file.parts)), ""); !strings.Contains(whole, "1 h 10 min over target") || !strings.Contains(whole, "50 min under target") {
		t.Error("the slides do not say it")
	}
}

// The devices of each group follow a doughnut or a pie as they follow bars.
func TestTheDevicesOfGroupsFollowTheirShares(t *testing.T) {
	for _, draw := range []string{"bars", "doughnut", "pie"} {
		content := fixture(t, "management-month")
		content.Pages = content.Pages[1:2]
		shown := content.Pages[0].Comparison
		shown.PrintDevices = false
		if draw != "bars" {
			shown.Draw, shown.Columns = draw, shown.Columns[:1]
			shown.Shares = fixture(t, "shares-month").Pages[0].Comparison.Shares
			shown.Shares.Parts, shown.Shares.Others, shown.Shares.LeftOut = shown.Shares.Parts[:len(shown.Rows)], nil, nil
			for i := range shown.Rows {
				shown.Rows[i].Cells = shown.Rows[i].Cells[:1]
				for j := range shown.Rows[i].Devices {
					shown.Rows[i].Devices[j].Cells = shown.Rows[i].Devices[j].Cells[:1]
				}
			}
			shown.Combined.Cells = shown.Combined.Cells[:1]
		}
		without, _ := drawn(t, content, printing{At: issuedOn, Version: 1})
		shown.PrintDevices = true
		with, _ := drawn(t, content, printing{At: issuedOn, Version: 1})
		if len(with) <= len(without) || strings.Contains(strings.Join(without, " "), "Packer 6") || !strings.Contains(strings.Join(with, " "), "Packer 6") {
			t.Errorf("%s: %d pages with the devices, %d without", draw, len(with), len(without))
		}
	}
}

// Devices of one line often begin alike. Beside the strips they can still be told apart.
func TestLongNamesBesideTheStripsStayDifferent(t *testing.T) {
	for _, names := range [][2]string{{"Cold store of the plant, south", "Cold store of the plant, north"},
		{"Refrigerated room for finished goods in the old building, south", "Refrigerated room for finished goods in the old building, north"}} {
		content := fixture(t, "cold-chain-month")
		content.Pages = content.Pages[1:2]
		times := content.Pages[0].Times
		spans := []TimeSpan{{From: time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC), So: new(true)}}
		times.Rows = times.Rows[:2]
		for i := range times.Rows {
			times.Rows[i].Name, times.Rows[i].Spans = names[i], spans
		}
		pages, _ := drawn(t, content, printing{At: issuedOn, Version: 1})
		_, strips, found := strings.Cut(strings.Join(pages, " "), "When ")
		if !found || strings.Count(strips, "south") != 1 || strings.Count(strips, "north") != 1 {
			t.Errorf("beside the strips stands %s", strips)
		}
	}
}
