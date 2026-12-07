package feature_test

import (
	"encoding/json"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/tests"
)

// Commanding a device (spec 040, spec 041 T058), replayed in the order the PHP
// application was asked, with the runtime's command checks faked on both sides and
// writing to a building turned on as it was for the recording. A command's UUID is made
// while answering, so a later request that names one names the UUID this build made in
// its place; what the commands left behind is compared at the end.
func Test_device_commands_prepare_confirm_cancel_and_overrides(t *testing.T) {
	client, runtime := tests.NewWithRuntimeEnv(t, map[string]string{"IOT_BUILDING_WRITES_ENABLED": "true"})
	sql := func(name string) string { return recordedSQL(t, name) }
	exec(t, client, sql("commands.setup"))

	made := map[string]string{}
	open := func() *tests.Browser {
		browser := tests.NewBrowser(t, client.Client)
		browser.Runtime, browser.Rewrite = runtime, made

		return browser
	}
	guest, asha, vik, reporter := open(), open(), open(), open()
	guest.Replay("commands.csrf-cookie")
	asha.Replay("commands.login.admin.csrf-cookie")
	asha.Replay("commands.login.admin")
	vik.Replay("commands.login.viewer.csrf-cookie")
	vik.Replay("commands.login.viewer")

	var order []string
	if err := json.Unmarshal(tests.Recorded(t, "commands.order").Request.Body, &order); err != nil {
		t.Fatal(err)
	}
	for _, name := range order {
		var browser *tests.Browser
		switch {
		case name == "commands.grant":
			exec(t, client, sql(name))

			continue
		case name == "commands.prepare.not-configured":
			// Answered by a build with no runtime, below.
			continue
		case strings.HasSuffix(name, ".guest"):
			browser = guest
		case name == "commands.building.observed" || name == "overrides.release.observed":
			browser = reporter
		case strings.Contains(name, "viewer") || strings.Contains(name, "not-theirs") || strings.Contains(name, "vik-"):
			browser = vik
		default:
			browser = asha
		}
		res := browser.Replay(name)
		// The UUID this build gave a new command stands in for PHP's from here on.
		var got, recorded struct {
			Data struct {
				UUID string `json:"uuid"`
			} `json:"data"`
		}
		json.Unmarshal([]byte(res.Body), &got)
		json.Unmarshal(tests.Recorded(t, name).Response.Body, &recorded)
		if got.Data.UUID != "" && recorded.Data.UUID != "" && got.Data.UUID != recorded.Data.UUID {
			made[recorded.Data.UUID] = got.Data.UUID
		}
	}

	// An override whose time ran out is put back by the platform, once; one whose server
	// takes no writes is marked failed, and the people who command devices are told.
	exec(t, client, sql("overrides.due.setup"))
	releaseRun(t, client, runtime, "overrides.due.run")
	releaseRun(t, client, runtime, "overrides.due.again")

	organizationEffects(t, client, "commands.effects")
}

// releaseRun runs `overrides:release` as a recorded run did: what it asked the runtime
// and what it said.
func releaseRun(t *testing.T, client *laraveltest.Client, runtime *tests.Runtime, name string) {
	t.Helper()
	example := tests.Recorded(t, name)
	runtime.Expect(name, example.Runtimes)
	result := client.Command("overrides:release").AssertSuccessful()
	runtime.Done()
	var said string
	if err := json.Unmarshal(example.Response.Body, &said); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(said), "\n") {
		if !strings.Contains(result.Stdout+result.Stderr, line) {
			t.Errorf("%s: the command did not say %q: %s%s", name, line, result.Stdout, result.Stderr)
		}
	}
}

// A build with no runtime to ask cannot check a command, and says so.
func Test_command_prepare_NeedsARuntime(t *testing.T) {
	client := tests.New(t)
	exec(t, client, recordedSQL(t, "commands.setup"))
	asha := tests.NewBrowser(t, client.Client)
	asha.Replay("commands.login.admin.csrf-cookie")
	asha.Replay("commands.login.admin")

	asha.Replay("commands.prepare.not-configured")
}

// recordedSQL is the SQL a recorded example carries.
func recordedSQL(t *testing.T, name string) string {
	var text string
	if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &text); err != nil {
		t.Fatal(err)
	}

	return text
}
