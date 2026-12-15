package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// SamePDF compares two PDFs by their text, read as it stands on the page: two
// typesetters write the same document as other bytes (spec 041, research R17). With
// API_GO_KEEP_PDFS set to a folder, both are kept there to look at side by side.
func SamePDF(t testing.TB, name string, got, want []byte) string {
	t.Helper()
	if folder := os.Getenv("API_GO_KEEP_PDFS"); folder != "" {
		for build, content := range map[string][]byte{"go": got, "php": want} {
			if err := os.WriteFile(filepath.Join(folder, name+"."+build+".pdf"), content, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	gotWords, wantWords := strings.Fields(PDFText(t, got)), strings.Fields(PDFText(t, want))
	for i := range max(len(gotWords), len(wantWords)) {
		if i >= len(gotWords) || i >= len(wantWords) || gotWords[i] != wantWords[i] {
			from := max(0, i-5)

			return fmt.Sprintf("after %d words, %q, the PHP application writes %q", i,
				gotWords[min(from, len(gotWords)):min(i+5, len(gotWords))], wantWords[min(from, len(wantWords)):min(i+5, len(wantWords))])
		}
	}

	return ""
}

// PDFText is a PDF's text as poppler reads it, laid out as on the page.
func PDFText(t testing.TB, content []byte) string {
	t.Helper()
	command := exec.Command("pdftotext", "-layout", "-", "-")
	command.Stdin = bytes.NewReader(content)
	var problems bytes.Buffer
	command.Stderr = &problems
	text, err := command.Output()
	if err != nil {
		t.Fatalf("pdftotext (poppler-utils): %v: %s", err, problems.String())
	}

	return string(text)
}
