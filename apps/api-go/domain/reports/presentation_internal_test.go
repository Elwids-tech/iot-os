package reports

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The presentation of an issued edition (spec 046, story 7). The files here also pass the format's
// own schemas; which programs opened them stands in research R14.

var presented = []string{"management-month", "cold-chain-month", "maintenance-week", "shares-month", "day", "quarter", "no-readings", "long"}

// slideFile is a presentation taken apart.
type slideFile struct {
	parts  map[string]string
	slides []slideRead
}

type slideRead struct {
	title, notes string
	// texts are the slide's paragraphs, in order.
	texts  []string
	charts []string
}

func (s slideRead) all() string { return strings.Join(s.texts, "\n") }

// unpacked reads an archive's parts, and that each is well formed.
func unpacked(t *testing.T, file []byte) map[string]string {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	parts := map[string]string{}
	for _, one := range archive.File {
		opened, err := one.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(opened)
		if err != nil {
			t.Fatal(err)
		}
		_ = opened.Close()
		parts[one.Name] = string(content)
		if strings.HasSuffix(one.Name, ".xml") || strings.HasSuffix(one.Name, ".rels") {
			for reader := xml.NewDecoder(bytes.NewReader(content)); ; {
				if _, err := reader.Token(); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					t.Fatalf("%s: %v", one.Name, err)
				}
			}
		}
	}

	return parts
}

var (
	shapeOf     = regexp.MustCompile(`(?s)<p:sp>.*?</p:sp>`)
	paragraphOf = regexp.MustCompile(`(?s)<a:p>.*?</a:p>`)
	runOf       = regexp.MustCompile(`(?s)<a:t>(.*?)</a:t>`)
	targetOf    = regexp.MustCompile(`Target="([^"]+)"`)
)

func paragraphsOf(part string) []string {
	lines := []string{}
	for _, paragraph := range paragraphOf.FindAllString(part, -1) {
		text := ""
		for _, run := range runOf.FindAllStringSubmatch(paragraph, -1) {
			text += run[1]
		}
		lines = append(lines, strings.NewReplacer("&lt;", "<", "&gt;", ">", "&#34;", `"`, "&quot;", `"`, "&#39;", "'", "&amp;", "&").Replace(text))
	}

	return lines
}

func slidesOf(t *testing.T, content *Content, about printing) slideFile {
	t.Helper()
	file, err := content.present(about)
	if err != nil {
		t.Fatal(err)
	}
	read := slideFile{parts: unpacked(t, file)}
	for i := 1; ; i++ {
		name := fmt.Sprintf("ppt/slides/slide%d.xml", i)
		part, found := read.parts[name]
		if !found {
			return read
		}
		slide := slideRead{texts: paragraphsOf(part)}
		for _, shape := range shapeOf.FindAllString(part, -1) {
			if strings.Contains(shape, `type="title"`) {
				slide.title = strings.Join(paragraphsOf(shape), "\n")
			}
		}
		for _, target := range targetOf.FindAllStringSubmatch(read.parts["ppt/slides/_rels/"+path.Base(name)+".rels"], -1) {
			at := path.Join("ppt/slides", target[1])
			if strings.Contains(at, "/notesSlides/") {
				slide.notes = strings.Join(paragraphsOf(read.parts[at]), "\n")
			}
			if strings.Contains(at, "/charts/") {
				slide.charts = append(slide.charts, at)
			}
		}
		read.slides = append(read.slides, slide)
	}
}

// of are the slides under a page's message.
func (f slideFile) of(page ContentPage) []slideRead {
	return slices.DeleteFunc(slices.Clone(f.slides), func(one slideRead) bool { return one.title != page.Message.Text })
}

func TestPresentationHasEachPageAndFigure(t *testing.T) {
	for _, name := range presented {
		t.Run(name, func(t *testing.T) {
			content := fixture(t, name)
			about := printing{At: issuedOn, Version: 1, Logo: logo(t)}
			file := slidesOf(t, content, about)
			// Each page's message is a title, in the order of the pages.
			order := []string{}
			for _, slide := range file.slides {
				if len(order) == 0 || order[len(order)-1] != slide.title {
					order = append(order, slide.title)
				}
			}
			messages := []string{}
			for _, page := range content.Pages {
				if len(messages) == 0 || messages[len(messages)-1] != page.Message.Text {
					messages = append(messages, page.Message.Text)
				}
			}
			if !slices.Equal(order, messages) {
				t.Errorf("the titles are %q, want %q", order, messages)
			}
			for _, page := range content.Pages {
				text := ""
				for _, slide := range file.of(page) {
					text += slide.all() + "\n"
				}
				for _, want := range saidOn(page) {
					if !strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
						t.Errorf("the slides of %q do not say %q", page.Message.Text, want)
					}
				}
			}
			// The same content gives the same file.
			first, _ := content.present(about)
			again, _ := content.present(about)
			if !bytes.Equal(first, again) {
				t.Error("the file differs from one time to the next")
			}
			if folder := os.Getenv("API_GO_KEEP_PDFS"); folder != "" {
				if err := os.WriteFile(filepath.Join(folder, name+".pptx"), first, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// saidOn are the texts of a page that a slide must have as they are.
func saidOn(page ContentPage) []string {
	texts := []string{}
	add := func(more ...*string) {
		for _, one := range more {
			if one != nil {
				texts = append(texts, *one)
			}
		}
	}
	for _, figure := range page.Figures {
		add(&figure.Text, figure.DifferenceText)
	}
	if shown := page.Comparison; shown != nil {
		rows := shown.Rows
		if shown.Combined != nil {
			rows = append(slices.Clone(rows), ShownRow{Name: shown.Combined.Name, Cells: shown.Combined.Cells})
		}
		for _, row := range rows {
			add(&row.Name)
			for _, cell := range row.Cells {
				if cell != nil {
					add(&cell.Text)
				}
			}
		}
		if shown.Shares != nil {
			for _, part := range shown.Shares.Parts {
				add(&part.Text)
			}
		}
	}
	if shown := page.Times; shown != nil {
		for _, row := range shown.Rows {
			add(&row.Name, &row.Text)
		}
	}
	for _, action := range page.Actions {
		add(&action.What)
	}
	add(page.Decision)
	for _, device := range page.Devices {
		add(&device.Device)
	}
	for _, note := range page.Notes {
		add(&note.Message)
	}

	return texts
}

func TestPresentationNamesItsSource(t *testing.T) {
	content := fixture(t, "cold-chain-month")
	file := slidesOf(t, content, printing{At: issuedOn, Version: 2})
	for i, slide := range file.slides {
		source := content.Title + " · " + content.Organization + " · November 2026, compared with October 2026 · version 2 · Issued on 3 December 2026"
		if !slices.ContainsFunc(slide.texts, func(line string) bool { return strings.HasPrefix(line, source) }) {
			t.Errorf("slide %d does not say where it is from: %q", i+1, slide.texts)
		}
	}
	// A page with a mark says so, and its notes say what is missing.
	first := file.slides[0]
	if !strings.Contains(first.all(), "* Some readings are missing or differ, see the notes") || !strings.Contains(first.notes, "Store 3") {
		t.Errorf("the gap is not told: %q, notes %q", first.all(), first.notes)
	}
}

func TestPresentationPutsAGroupsDevicesInTheNotes(t *testing.T) {
	content := fixture(t, "management-month")
	file, found := slidesOf(t, content, printing{At: issuedOn, Version: 1}), 0
	for _, page := range content.Pages {
		if page.Comparison == nil {
			continue
		}
		notes := ""
		for _, slide := range file.of(page) {
			notes += slide.notes + "\n"
		}
		for _, row := range page.Comparison.Rows {
			for _, device := range row.Devices {
				found++
				if !strings.Contains(notes, device.Name) || device.Cells[0] != nil && !strings.Contains(notes, device.Cells[0].Text) {
					t.Errorf("the notes lack %s of %s: %q", device.Name, row.Name, notes)
				}
			}
		}
	}
	if found == 0 {
		t.Fatal("the example has no devices in groups")
	}
}

var (
	seriesOf = regexp.MustCompile(`(?s)<c:ser>.*?</c:ser>`)
	heldOf   = regexp.MustCompile(`(?s)<c:(?:val|yVal)>.*?<c:f>Data!\$([A-Z]+)\$2:.*?</c:f>(.*?)</c:(?:val|yVal)>`)
	pointOf  = regexp.MustCompile(`<c:pt idx="(\d+)"><c:v>([^<]*)</c:v>`)
)

// chartValues are a chart's series as the slide shows them, each by its place, and that the
// workbook behind it has the same.
func chartValues(t *testing.T, file slideFile, chart string) []map[int]float64 {
	t.Helper()
	book := map[string]string{}
	for _, target := range targetOf.FindAllStringSubmatch(file.parts["ppt/charts/_rels/"+path.Base(chart)+".rels"], -1) {
		book = unpacked(t, []byte(file.parts[path.Join("ppt/charts", target[1])]))
	}
	sheet := book["xl/worksheets/sheet1.xml"]
	if sheet == "" {
		t.Fatalf("%s has no sheet to edit", chart)
	}
	series := []map[int]float64{}
	for _, one := range seriesOf.FindAllString(file.parts[chart], -1) {
		read, values := heldOf.FindStringSubmatch(one), map[int]float64{}
		if read == nil {
			t.Fatalf("a series of %s has no values: %s", chart, one)
		}
		for _, point := range pointOf.FindAllStringSubmatch(read[2], -1) {
			at, _ := strconv.Atoi(point[1])
			value, err := strconv.ParseFloat(point[2], 64)
			if err != nil {
				t.Fatal(err)
			}
			values[at] = value
			if cell := fmt.Sprintf(`r="%s%d"`, read[1], at+2); !regexp.MustCompile(regexp.QuoteMeta(cell) + `[^>]*><v>` + regexp.QuoteMeta(point[2]) + `</v>`).MatchString(sheet) {
				t.Errorf("%s shows %s at %s, and its sheet does not", chart, point[2], cell)
			}
		}
		series = append(series, values)
	}

	return series
}

func TestPresentationChartsHoldTheReportsValues(t *testing.T) {
	seen := map[string]int{}
	for _, name := range presented {
		content := fixture(t, name)
		file := slidesOf(t, content, printing{At: issuedOn, Version: 1})
		for _, page := range content.Pages {
			drawn := []float64{}
			for _, slide := range file.of(page) {
				for _, chart := range slide.charts {
					for _, one := range chartValues(t, file, chart) {
						drawn = append(drawn, slices.Collect(maps.Values(one))...)
					}
				}
			}
			has := func(kind string, value *float64) {
				t.Helper()
				if value == nil {
					return
				}
				seen[kind]++
				if !slices.ContainsFunc(drawn, func(one float64) bool { return math.Abs(one-*value) <= math.Abs(*value)*1e-9 }) {
					t.Errorf("%s, %q: no chart holds the %s %v", name, page.Message.Text, kind, *value)
				}
			}
			if shown := page.Comparison; shown != nil && shown.Bars != nil {
				for _, row := range shown.Rows {
					if cell := row.Cells[shown.Bars.Column]; cell != nil {
						has("bar", cell.Value)
						has("compared bar", cell.ComparedValue)
					}
				}
			}
			if shown := page.Trend; shown != nil && shown.Axis != nil {
				for _, one := range shown.Series {
					for _, point := range one.Points {
						has("point", point.Value)
					}
				}
			}
		}
	}
	for _, kind := range []string{"bar", "compared bar", "point"} {
		if seen[kind] == 0 {
			t.Errorf("no example has a %s", kind)
		}
	}
}

func TestPresentationDoughnutHasAColourAndAPercentageForEachPart(t *testing.T) {
	content := fixture(t, "shares-month")
	file := slidesOf(t, content, printing{At: issuedOn, Version: 1})
	kinds := map[string]bool{}
	for _, slide := range file.slides {
		for _, chart := range slide.charts {
			part := file.parts[chart]
			for _, kind := range []string{"doughnutChart", "pieChart"} {
				if !strings.Contains(part, "<c:"+kind+">") {
					continue
				}
				kinds[kind] = true
				total, colors := 0.0, map[string]bool{}
				for _, value := range chartValues(t, file, chart)[0] {
					total += value
				}
				points := regexp.MustCompile(`(?s)<c:dPt>.*?<c:spPr>(<a:solidFill>.*?</a:solidFill>)`).FindAllStringSubmatch(part, -1)
				for _, point := range points {
					colors[point[1]] = true
				}
				if math.Abs(total-100) > 0.2 {
					t.Errorf("the parts of the %s add up to %v", kind, total)
				}
				if len(points) < 2 || len(colors) != len(points) {
					t.Errorf("the %s has %d parts in %d colours", kind, len(points), len(colors))
				}
			}
		}
	}
	if len(kinds) != 2 {
		t.Errorf("the example shows %v, want a doughnut and a pie", kinds)
	}
}

// Another template brings its own colours and letters, so a slide names the theme's and none of
// its own (story 7, scenario 3). Nothing stands outside a slide.
func TestPresentationTakesTheLookOfATemplate(t *testing.T) {
	place := regexp.MustCompile(`<a:off x="(-?\d+)" y="(-?\d+)"/><a:ext cx="(\d+)" cy="(\d+)"/>`)
	for _, name := range presented {
		file := slidesOf(t, fixture(t, name), printing{At: issuedOn, Version: 1, Logo: logo(t)})
		for part, text := range file.parts {
			if !strings.HasPrefix(part, "ppt/slides/slide") && !strings.HasPrefix(part, "ppt/charts/chart") {
				continue
			}
			for _, own := range []string{"srgbClr", "<a:latin", "<p:pic>"} {
				if strings.Contains(text, own) {
					t.Errorf("%s: %s has %s", name, part, own)
				}
			}
			for _, at := range place.FindAllStringSubmatch(text, -1) {
				number := [4]int{}
				for i := range number {
					number[i], _ = strconv.Atoi(at[i+1])
				}
				if number[0] < 0 || number[1] < 0 || number[0]+number[2] > 12192000+12700 || number[1]+number[3] > 6858000 {
					t.Errorf("%s: %s has something outside the slide: %v", name, part, number)
				}
			}
		}
	}
}
