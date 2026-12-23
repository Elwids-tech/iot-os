package tests

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// RenderedByPHP is what the PHP application's mails look like (tooling/api-go/render-mail.php),
// frozen: the answer to the input is read from testdata/php beside the test, under the
// test's name. An input that has changed since fails the test. PHP is asked again, and the
// file written anew, when API_GO_RECORD_PHP is set.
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

	if os.Getenv("API_GO_RECORD_PHP") != "" {
		command := exec.Command("php", filepath.Join(Root(), "tooling", "api-go", "render-mail.php"))
		command.Stdin = bytes.NewReader(asked)
		answer, err := command.Output()
		if err != nil {
			t.Fatalf("PHP failed: %v\n%s", err, answer)
		}
		written, err := json.MarshalIndent(frozen{asked, answer}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(written, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}

		return answer
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no frozen PHP answer (record it with API_GO_RECORD_PHP=1): %v", err)
	}
	var kept frozen
	if err := json.Unmarshal(content, &kept); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var before, now bytes.Buffer
	if json.Compact(&before, kept.Input) != nil || json.Compact(&now, asked) != nil || !bytes.Equal(before.Bytes(), now.Bytes()) {
		t.Fatalf("%s answers another input than this test gives: record it again with API_GO_RECORD_PHP=1", path)
	}

	return kept.Answer
}
