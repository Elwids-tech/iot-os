package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/support/conformance"
	"app/tests"
)

// What a person reads of an organization's device types (spec 041, Part 12l-3a): the
// answers the PHP application gave to each person, replayed operation by operation on
// the recording's fixtures.

// profileReadsPerson is who sent a recorded request, by its name: "" for nobody.
func profileReadsPerson(name string) string {
	switch rest := strings.TrimPrefix(name, "profile-reads."); {
	case strings.HasPrefix(rest, "viewer."), strings.HasPrefix(rest, "manager."):
		return "viewer@example.test"
	case strings.HasPrefix(rest, "nobody."):
		return "nobody@example.test"
	case strings.HasSuffix(rest, ".guest"):
		return ""
	}

	return "admin@example.test"
}

// replayProfileReads replays, in order, the recorded requests of one operation, each
// from the person it was recorded with.
func replayProfileReads(t *testing.T, operation string) {
	t.Helper()
	var setup string
	if err := json.Unmarshal(tests.Recorded(t, "profile-reads.setup").Request.Body, &setup); err != nil {
		t.Fatal(err)
	}
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "profile-reads.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, name := range order {
		example := tests.Recorded(t, name)
		path, _, _ := strings.Cut(example.Request.Path, "?")
		if id, _ := conformance.Operation(example.Request.Method, path); id == operation {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		t.Fatalf("no recorded request of %s", operation)
	}
	client := tests.New(t)
	exec(t, client, setup)
	browsers := map[string]*tests.Browser{}
	for _, name := range names {
		person := profileReadsPerson(name)
		browser := browsers[person]
		if browser == nil {
			browser = tests.NewBrowser(t, client.Client)
			if person != "" {
				browser.SignIn(person)
			}
			browsers[person] = browser
		}
		browser.Replay(name)
	}
}

func Test_deviceProfiles_index(t *testing.T) {
	replayProfileReads(t, "v1.organizations.device-profiles.index")
}
func Test_deviceProfiles_show(t *testing.T) {
	replayProfileReads(t, "v1.organizations.device-profiles.show")
}
func Test_deviceProfileArtifact_index(t *testing.T) {
	replayProfileReads(t, "deviceProfileArtifact.index")
}
func Test_deviceProfiles_artifacts_active(t *testing.T) {
	replayProfileReads(t, "v1.organizations.device-profiles.artifacts.active")
}
func Test_deviceProfiles_artifacts_show(t *testing.T) {
	replayProfileReads(t, "v1.organizations.device-profiles.artifacts.show")
}
func Test_transportBindings_index(t *testing.T) {
	replayProfileReads(t, "v1.organizations.transport-bindings.index")
}
func Test_units(t *testing.T) { replayProfileReads(t, "v1.units") }
