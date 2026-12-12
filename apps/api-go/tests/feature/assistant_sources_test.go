package feature_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"app/support/finfo"
	"app/tests"
)

// A profile conversation's sources (spec 041, T077, Part 12k), replayed against what
// the PHP application answered: what an upload must be, each type taken as finfo reads
// its content, a PDF's pages counted by pdfinfo, and each file sent back as it was
// given; then the sources the uploads kept.
func Test_assistant_sources(t *testing.T) {
	var names []string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-sources.order").Request.Body, &names); err != nil {
		t.Fatal(err)
	}
	environment := map[string]string{"IOT_ADAPTERS_ENABLED": "false"}
	for name, value := range conversationsEnvironment {
		environment[name] = value
	}
	client := tests.NewWithEnv(t, environment)
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-sources.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	exec(t, client, setup)

	// One map for every browser: the member asks for a source the administrator kept.
	rewrite := map[string]string{}
	var browser *tests.Browser
	for _, name := range names {
		if strings.HasSuffix(name, ".csrf-cookie") || browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			browser.Learn, browser.Rewrite = true, rewrite
		}
		browser.Replay(name)
	}
	organizationEffects(t, client, "assistant-sources.effects")
}

// Every content the recorder asked PHP's finfo about is given the same type here:
// JSON and CSV as PHP's own libmagic reads them, and the rest from the file command.
func Test_assistant_source_types_are_finfo_s(t *testing.T) {
	var types [][2]string
	if err := json.Unmarshal(tests.Recorded(t, "assistant-sources.types").Response.Body, &types); err != nil {
		t.Fatal(err)
	}
	for _, pair := range types {
		content, err := base64.StdEncoding.DecodeString(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		got, err := finfo.MimeType(t.Context(), content)
		if err != nil {
			t.Fatal(err)
		}
		if got != pair[1] {
			t.Errorf("finfo calls %q %s, this build %s", content, pair[1], got)
		}
	}
}
