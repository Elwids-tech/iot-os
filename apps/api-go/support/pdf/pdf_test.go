package pdf

import (
	"os"
	"strings"
	"testing"
	"time"
)

var plain = Style{Size: 7.5}

// A text the fonts have no glyph for, or that no column could hold, still makes a
// document.
func Test_a_document_takes_any_text(t *testing.T) {
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	document := New("Any 😀", at)
	ink := Color{1, 2, 3}
	document.Paragraph("Emoji 😀, 日本, \x00 control, ￿ and ￾", plain)
	document.Lines("One\n\n"+strings.Repeat("footer\n", 200), plain)
	document.Sides(Side{Heading: "A", Text: []string{strings.Repeat("line\n", 100)}}, Side{Heading: "B", Text: []string{strings.Repeat("W", 500)}}, plain, plain, 4, 9)
	document.Table(&Run{"Rows", plain}, 4, Table{Note: plain, Across: 4, Down: 3, Rows: []Row{
		{Cells: []Cell{{Text: ""}, {Text: "", End: true}}, Style: plain, Below: &ink},
		{Cells: []Cell{{Text: strings.Repeat("W", 1000), Note: strings.Repeat("note ", 300)}, {Text: strings.Repeat("9", 60), End: true}}, Style: plain, Above: &ink},
	}})
	body, err := document.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(body), "%PDF") {
		t.Fatal("not a PDF")
	}
	if folder := os.Getenv("API_GO_KEEP_PDFS"); folder != "" {
		_ = os.WriteFile(folder+"/any.go.pdf", body, 0o600)
	}
}

func Benchmark_a_document(b *testing.B) {
	for range b.N {
		document := New("One", time.Unix(0, 0))
		document.Paragraph("Text", plain)
		if _, err := document.Bytes(); err != nil {
			b.Fatal(err)
		}
	}
}
