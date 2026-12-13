package feature_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	"app/tests"
)

// A data source reached through the adapter manager (spec 041, Part 13e): a platform
// source's credentials and connection kits, Fetch now and the connection test,
// replayed in the order the PHP application was asked with the manager faked as it
// was; then the credentials, tenant, fetch health and events held against PHP's.
func Test_domain_deviceAdapters_credentials_fetch_and_connection_test(t *testing.T) {
	var setup, noCursor string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-reads.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(tests.Recorded(t, "adapter-sources.no-cursor").Request.Body, &noCursor); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "adapter-sources.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	if len(order) < 30 {
		t.Fatalf("only %d requests were recorded", len(order))
	}
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_ADAPTERS_ENABLED": "true"})
	exec(t, client, setup)
	browsers := map[string]*tests.Browser{}
	for _, name := range order {
		person := "admin@example.test"
		switch rest := strings.TrimPrefix(name, "adapter-sources."); {
		case strings.HasPrefix(rest, "viewer."):
			person = "viewer@example.test"
		case strings.HasPrefix(rest, "guest."):
			person = ""
		}
		browser := browsers[person]
		if browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			if person != "" {
				browser.SignIn(person)
			} else {
				browser.Replay("adapter-sources.guest.csrf-cookie")
			}
			browser.Runtime = runtime
			browsers[person] = browser
		}
		if name == "adapter-sources.fetch.first" {
			exec(t, client, noCursor)
		}
		res := browser.Replay(name)
		if name == "adapter-sources.kit" {
			sameKit(t, []byte(res.Body), tests.Recorded(t, name).Response.Body)
		}
	}
	organizationEffects(t, client, "adapter-sources.effects")
}

// sameKit holds a connection kit's zip against PHP's: the same three files, the
// settings as the answer gives them, the CA and the quick start word for word.
func sameKit(t *testing.T, got, recorded []byte) {
	t.Helper()
	files := func(answer []byte) (map[string]string, map[string]any) {
		var body struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(answer, &body); err != nil {
			t.Fatal(err)
		}
		encoded, isText := body.Data["archive_base64"].(string)
		if !isText {
			t.Fatalf("the kit has no archive: %s", answer)
		}
		archive, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, file := range reader.File {
			opened, err := file.Open()
			if err != nil {
				t.Fatal(err)
			}
			content, _ := io.ReadAll(opened)
			opened.Close()
			out[file.Name] = string(content)
		}
		delete(body.Data, "filename")
		delete(body.Data, "archive_base64")

		return out, body.Data
	}
	mine, answer := files(got)
	theirs, _ := files(recorded)
	if len(mine) != 3 || mine["device-config.json"] != theirs["device-config.json"] || mine["ca.crt"] != theirs["ca.crt"] || mine["quickstart.md"] != theirs["quickstart.md"] {
		t.Errorf("the kit holds %v, PHP's %v", mine, theirs)
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(mine["device-config.json"]), &settings); err != nil || !reflect.DeepEqual(settings, answer) {
		t.Errorf("the kit's settings %s are not the answer's %v", mine["device-config.json"], answer)
	}
}
