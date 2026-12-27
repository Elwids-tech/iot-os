package feature_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"app/tests"
	"os"
)

// Firmware starters (spec 041, Part 13f), replayed in the order the PHP application
// answered them, each at the time it was answered: the targets, starters for direct
// devices and gateways on built and AI-assisted targets, and the refusals. Each
// starter's zip holds PHP's files, byte for byte, under the same names and dated a day
// back as PHP's are; the gateways' saved selections are compared at the end.
func Test_v1_firmware_starters(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{
		"IOT_FIRMWARE_PATH":  filepath.Join(tests.Root(), "firmware"),
		"IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts"),
	})
	exec(t, client, recordedSQL(t, "firmware-starters.setup"))

	clock := func(at time.Time) { client.TravelTo(at) }
	open := func(login string) *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Clock = clock
		if login != "" {
			browser.Replay(login + ".csrf-cookie")
			browser.Replay(login)
		}

		return browser
	}
	guest := open("")
	asha, vik, nora := open("firmware-starters.login.admin"), open("firmware-starters.login.viewer"), open("firmware-starters.login.nobody")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "firmware-starters.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 35 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	for _, name := range order {
		step := strings.TrimPrefix(name, "firmware-starters.")
		browser := asha
		switch {
		case strings.HasPrefix(step, "guest."):
			browser = guest
		case strings.HasPrefix(step, "viewer."):
			browser = vik
		case strings.HasPrefix(step, "nobody."):
			browser = nora
		}
		res := browser.Replay(name)
		if recorded := tests.Recorded(t, name); recorded.Response.Status == 200 && recorded.Request.Method == "POST" {
			sameArchive(t, name, []byte(res.Body), recorded.Response.Body)
		}
	}
	organizationEffects(t, client, "firmware-starters.effects")
}

// changedSinceRecorded are the SDK's files that have changed since PHP's answers were
// recorded. A download holds these as the checkout has them; the recorded zips are
// never written again.
var changedSinceRecorded = []string{"sdk/CHANGELOG.md", "sdk/README.md", "sdk/ports/posix/stream_mbedtls.c"}

// sameArchive holds a download's zip against PHP's: the same files in the same order,
// each with the same contents. The zips' bytes differ: PHP's Phar writes its own.
func sameArchive(t *testing.T, name string, got, recorded []byte) {
	t.Helper()
	dated := map[string][2]uint16{}
	files := func(answer []byte) ([]string, map[string]string) {
		var body struct {
			Data struct {
				Archive string `json:"archive_base64"`
			} `json:"data"`
		}
		if err := json.Unmarshal(answer, &body); err != nil {
			t.Fatal(err)
		}
		archive, err := base64.StdEncoding.DecodeString(body.Data.Archive)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var names []string
		contents := map[string]string{}
		for _, file := range reader.File {
			opened, err := file.Open()
			if err != nil {
				t.Fatal(err)
			}
			read, _ := io.ReadAll(opened)
			opened.Close()
			names = append(names, file.Name)
			contents[file.Name] = string(read)
			dated[file.Name] = [2]uint16{file.ModifiedDate, file.ModifiedTime}
		}

		return names, contents
	}
	mineNames, mine := files(got)
	mineDated := dated
	dated = map[string][2]uint16{}
	theirNames, theirs := files(recorded)
	if !reflect.DeepEqual(mineNames, theirNames) {
		missing, extra := difference(theirNames, mineNames), difference(mineNames, theirNames)
		t.Errorf("%s: the zip lacks %v and has %v more than PHP's", name, missing, extra)

		return
	}
	for _, file := range theirNames {
		if mineDated[file] != dated[file] {
			t.Errorf("%s: %s is dated %v (DOS date, time), PHP's %v", name, file, mineDated[file], dated[file])
		}
		for _, changed := range changedSinceRecorded {
			if strings.HasSuffix(file, changed) {
				current, err := os.ReadFile(filepath.Join(tests.Root(), "firmware", changed))
				if err != nil {
					t.Fatal(err)
				}
				theirs[file] = string(current)
			}
		}
		if mine[file] != theirs[file] {
			t.Errorf("%s: %s differs from PHP's:\n--- Go\n%s\n--- PHP\n%s", name, file, mine[file], theirs[file])
		}
	}
}

func difference(a, b []string) []string {
	seen := map[string]bool{}
	for _, name := range b {
		seen[name] = true
	}
	var out []string
	for _, name := range a {
		if !seen[name] {
			out = append(out, name)
		}
	}
	sort.Strings(out)

	return out
}
