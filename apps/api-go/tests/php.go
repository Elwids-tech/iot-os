package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// RenderedByPHP is what the PHP application's mails looked like, frozen when it was
// removed (ADR-065): the answer to the input is read from testdata/php beside the test,
// under the test's name. An input that has changed since fails the test: a mail that is
// meant to change has its answer changed in the file, where the review shows it.
func RenderedByPHP(t testing.TB, input map[string]any) []byte {
	t.Helper()
	// The mails carry the year they are sent in.
	input["now"] = RecordedAt(t).UTC().Format("2006-01-02 15:04:05")
	asked, err := json.MarshalIndent(input, "  ", "  ")
	if err != nil {
		t.Fatal(err)
	}
	type frozen struct {
		Input  json.RawMessage `json:"input"`
		Answer json.RawMessage `json:"answer"`
	}
	path := filepath.Join("testdata", "php", t.Name()+".json")

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no frozen PHP answer; a new mail is tested by saying what it holds: %v", err)
	}
	var kept frozen
	if err := json.Unmarshal(content, &kept); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var before, now bytes.Buffer
	if json.Compact(&before, kept.Input) != nil || json.Compact(&now, asked) != nil || !bytes.Equal(before.Bytes(), now.Bytes()) {
		t.Fatalf("%s answers another input than this test gives: change its input and its answer together", path)
	}

	return kept.Answer
}
