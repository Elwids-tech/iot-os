package feature_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"app/tests"
)

// The deployment and fixture commands the release tooling runs do what PHP's do:
// tooling/api-go/record/zz-deployment.php ran each on the same rows, and recorded what
// it said, its exit code, the files it wrote, what it asked broker-admin and what it
// left. Random passwords keep only their length, made UUIDs read as `UUID`.
func Test_deployment_commands_do_what_PHP_does(t *testing.T) {
	for _, key := range []string{
		"quarantine-refused", "quarantine",
		"administrator-taken", "administrator-invalid", "administrator",
		"staging-refused", "staging", "staging-again",
		"water-meter", "environment-sensor", "example-refused",
		"simulator", "simulator-sparkplug", "simulator-rgb", "simulator-gps", "simulator-gps-profiles", "simulator-refused", "simulator-paths",
		"activate-refused", "activate-done",
	} {
		t.Run(key, func(t *testing.T) {
			replayDeploymentCommand(t, "deployment."+key)
		})
	}
}

var madeUUID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// brokerAdmin is a fake broker-admin that keeps what it was asked.
type brokerAdmin struct {
	mu    sync.Mutex
	asked []any
}

func (b *brokerAdmin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var decoded any
	_ = json.Unmarshal(body, &decoded)
	b.mu.Lock()
	b.asked = append(b.asked, map[string]any{"method": r.Method, "path": r.URL.Path, "body": decoded})
	b.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

// hiddenPasswords is the recorder's: a password keeps only its length.
func hiddenPasswords(value any) any {
	switch value := value.(type) {
	case map[string]any:
		for key, item := range value {
			if text, isText := item.(string); key == "password" && isText {
				value[key] = fmt.Sprintf("password of %d", len(text))
			} else {
				value[key] = hiddenPasswords(item)
			}
		}
	case []any:
		for i, item := range value {
			value[i] = hiddenPasswords(item)
		}
	}

	return value
}

var passwordField = regexp.MustCompile(`"password": ?"([^"]*)"`)

func replayDeploymentCommand(t *testing.T, key string) {
	var env map[string]string
	if err := json.Unmarshal(tests.Recorded(t, key+".env").Request.Body, &env); err != nil {
		t.Fatal(err)
	}
	broker := &brokerAdmin{}
	server := httptest.NewServer(broker)
	t.Cleanup(server.Close)
	deployment := map[string]string{"APP_ENV": "local", "IOT_STAGING_DEMO_ENABLED": "", "IOT_RECOVERY_MODE": "",
		"DEVICE_BROKER_ADMIN_URL": server.URL, "DEVICE_BROKER_ADMIN_TOKEN": tests.BrokerAdminToken,
		"IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts")}
	for name, value := range env {
		deployment[name] = value
	}
	client := tests.NewWithEnv(t, deployment)

	var setup, left string
	for into, name := range map[*string]string{&setup: key + ".setup", &left: key + ".left"} {
		if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, into); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, client, setup)

	recorded := tests.Recorded(t, key+".output")
	var repeat int
	if err := json.Unmarshal(recorded.Request.Body, &repeat); err != nil {
		t.Fatal(err)
	}
	var php struct {
		Codes []int    `json:"codes"`
		Said  []string `json:"said"`
	}
	if err := json.Unmarshal(recorded.Response.Body, &php); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for run := 0; run < repeat; run++ {
		line := strings.NewReplacer("{dir}", dir, "{run}", fmt.Sprint(run)).Replace(recorded.Request.Path)
		result := client.Command(line)
		if result.Code != php.Codes[run] {
			t.Errorf("run %d: exit code %d, PHP's %d: %s%s %v", run, result.Code, php.Codes[run], result.Stdout, result.Stderr, result.Err)
		}
		said := madeUUID.ReplaceAllString(strings.ReplaceAll(result.Stdout+result.Stderr, dir, "{dir}"), "UUID")
		// The command's own line is its last: before it, PHP's deployment:staging shows
		// the permission seeder it calls, which this build does not run.
		lines := strings.Split(strings.TrimSpace(php.Said[run]), "\n")
		want := madeUUID.ReplaceAllString(strings.TrimSpace(lines[len(lines)-1]), "UUID")
		if !strings.Contains(said, want) {
			t.Errorf("run %d: the command did not say %q: %s", run, want, said)
		}
	}

	// The files, their modes, their JSON and their bytes but for the passwords.
	var phpFiles map[string]struct {
		Mode string          `json:"mode"`
		JSON json.RawMessage `json:"json"`
		Text string          `json:"text"`
	}
	if err := json.Unmarshal(tests.Recorded(t, key+".files").Response.Body, &phpFiles); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != len(phpFiles) {
		t.Errorf("wrote %d files, PHP %d", len(written), len(phpFiles))
	}
	for _, entry := range written {
		want, ok := phpFiles[entry.Name()]
		if !ok {
			t.Errorf("wrote %s, which PHP did not", entry.Name())

			continue
		}
		info, _ := entry.Info()
		if mode := fmt.Sprintf("%o", info.Mode().Perm()); mode != want.Mode {
			t.Errorf("%s: mode %s, PHP's %s", entry.Name(), mode, want.Mode)
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		text := passwordField.ReplaceAllStringFunc(string(raw), func(field string) string {
			value := passwordField.FindStringSubmatch(field)[1]

			return strings.Replace(field, value, strings.Repeat("x", len(value)), 1)
		})
		if strings.ReplaceAll(text, dir, "{dir}") != want.Text {
			t.Errorf("%s holds\n%s\nPHP's\n%s", entry.Name(), text, want.Text)
		}
		var got, wanted any
		_ = json.Unmarshal(raw, &got)
		_ = json.Unmarshal(want.JSON, &wanted)
		if got = hiddenPasswords(got); !reflect.DeepEqual(got, wanted) {
			t.Errorf("%s: %v, PHP's %v", entry.Name(), got, wanted)
		}
	}

	// What broker-admin was asked.
	var phpAsked []any
	if err := json.Unmarshal(tests.Recorded(t, key+".broker").Response.Body, &phpAsked); err != nil {
		t.Fatal(err)
	}
	broker.mu.Lock()
	asked := hiddenPasswords(append([]any{}, broker.asked...))
	broker.mu.Unlock()
	if phpAsked == nil {
		phpAsked = []any{}
	}
	if !reflect.DeepEqual(asked, any(phpAsked)) {
		got, _ := json.Marshal(asked)
		want, _ := json.Marshal(phpAsked)
		t.Errorf("asked broker-admin %s, PHP asked %s", got, want)
	}

	effects := tests.Recorded(t, key+".left")
	if got := value[string](t, client, left); !jsonEqual(t, got, string(effects.Response.Body)) {
		t.Errorf("the command left\n%s\nPHP left\n%s", got, effects.Response.Body)
	}
}
