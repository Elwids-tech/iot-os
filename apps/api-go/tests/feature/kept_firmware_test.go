package feature_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"

	"app/tests"
)

// The firmware downloads where the recorded answers (firmware_*_test.go) have no case:
// every target, and a registry that is not the repository's.

// firmwareZip is a download's files, by path, and its manifest.
func firmwareZip(t *testing.T, body string) (map[string]string, map[string]any) {
	t.Helper()
	var answer struct {
		Data struct {
			Archive  string `json:"archive_base64"`
			Manifest map[string]any
		}
	}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatal(err)
	}
	archive, err := base64.StdEncoding.DecodeString(answer.Data.Archive)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, file := range reader.File {
		opened, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		read, _ := io.ReadAll(opened)
		opened.Close()
		files[file.Name] = string(read)
	}

	return files, answer.Data.Manifest
}

var (
	briefHeading  = regexp.MustCompile(`(?m)^## (.+)$`)
	briefFence    = regexp.MustCompile("(?ms)^```.*?^```")
	briefMention  = regexp.MustCompile("`([^`\n]+)`")
	sdkIdentifier = regexp.MustCompile(`\biotos_[a-z0-9_]+\b`)
	briefSDKName  = regexp.MustCompile(`^iotos_[a-z0-9_]+$`)
)

// Every target builds a whole starter for both roles, with no credential or connection in
// it, and a brief that names only what the SDK declares.
func Test_v1_firmware_starters_EveryTarget(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_FIRMWARE_PATH": filepath.Join(tests.Root(), "firmware"), "IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts")})
	exec(t, client, recordedSQL(t, "firmware-starters.setup"))
	secrets := []string{"mqtt.example.test", "BEGIN CERTIFICATE", "firmware-1"}
	for _, column := range []string{"g.username", "g.password", "c.username", "c.password", "c.group_id"} {
		stored := value[string](t, client, `select coalesce(`+column+`, '') from public.sparkplug_gateways g join public.sparkplug_connections c on c.id = g.sparkplug_connection_id where g.id = 992101`)
		if opened, err := crypt.DecryptString(client.Context(), stored); err == nil {
			stored = opened
		}
		if stored != "" {
			secrets = append(secrets, stored)
		}
	}
	if len(secrets) < 6 {
		t.Fatalf("the gateway has no credentials to look for: %d", len(secrets))
	}
	headers, _ := filepath.Glob(filepath.Join(tests.Root(), "firmware", "sdk", "include", "iotos", "*.h"))
	declared := map[string]bool{}
	for _, header := range headers {
		source, err := os.ReadFile(header)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range sdkIdentifier.FindAllString(string(source), -1) {
			declared[name] = true
		}
	}

	manager := signedInPerson(t, client, "admin@example.test")
	res := manager.Send(http.MethodGet, acmeManagedPath+"/firmware/targets", nil, nil)
	var targets struct {
		Data []struct{ ID, Kind string }
	}
	if err := json.Unmarshal([]byte(res.Body), &targets); err != nil || len(targets.Data) < 7 {
		t.Fatalf("the targets answered %d %s", res.Status, res.Body)
	}
	sections := []string{"1. What this project is", "2. Rules", "3. Already known: do not ask", "4. Interview", "5. Device brief", "6. Port", "7. Field side", "8. Verify", "9. Later changes"}
	for _, target := range targets.Data {
		// Past the limit of ten a minute.
		client.Travel(61 * time.Second)
		for role, body := range map[string]map[string]any{
			"direct":  {"node_artifact_uuid": "00000000-0000-4000-8000-0000000f2012"},
			"gateway": {"device_type_artifact_uuids": []string{"00000000-0000-4000-8000-0000000f2012"}, "gateway_uuid": "00000000-0000-4000-8000-0000000f2101"},
		} {
			body["target"], body["role"] = target.ID, role
			name := target.ID + "/" + role
			res := manager.Send(http.MethodPost, acmeManagedPath+"/firmware/starters", body, nil)
			if res.Status != http.StatusOK {
				t.Errorf("%s answered %d %s", name, res.Status, res.Body)

				continue
			}
			files, manifest := firmwareZip(t, res.Body)
			root := "fw-meter-" + target.ID + "-starter/"
			developer := list(t, manifest["developer_paths"])[0].(string)
			for _, path := range []string{"README.md", "AGENTS.md", "CLAUDE.md", "iotos-starter.json", ".gitignore", "config/README.md", "sdk/VERSION", "sdk/include/iotos/iotos.h",
				"generated/iotos_types.c", "generated/iotos_types.h", ".iotos/device-brief.schema.json", developer + "field.c", developer + "field.h", developer + "device-brief.example.yaml"} {
				if _, has := files[root+path]; !has {
					t.Errorf("%s has no %s", name, path)
				}
			}
			_, builds := files[root+"CMakeLists.txt"]
			_, ports := files[root+developer+"ports/stream-template.c"]
			if built := target.Kind == "built"; builds != built || ports == built {
				t.Errorf("%s is %s: a build %v, a port template %v", name, target.Kind, builds, ports)
			}
			if gateway := strings.Contains(files[root+"generated/iotos_types.h"], "#define IOTOS_KIT_ROLE_GATEWAY 1"); gateway != (role == "gateway") {
				t.Errorf("%s says gateway %v", name, gateway)
			}
			for path, contents := range files {
				if strings.Contains(path, "sample-config/") || strings.Contains(path, "/mcuxsdk/") || strings.Contains(path, "/managed_components/") {
					t.Errorf("%s holds %s", name, path)
				}
				for _, secret := range secrets {
					if !strings.Contains(path, "/sdk/third_party/") && strings.Contains(contents, secret) {
						t.Errorf("%s: %s holds %q", name, path, secret)
					}
				}
			}
			found := []string{}
			for _, heading := range briefHeading.FindAllStringSubmatch(files[root+"AGENTS.md"], -1) {
				found = append(found, heading[1])
			}
			if !slices.Equal(found, sections) {
				t.Errorf("%s: the brief's sections are %v", name, found)
			}
			for _, document := range []string{"AGENTS.md", "README.md"} {
				for _, mention := range briefMention.FindAllStringSubmatch(briefFence.ReplaceAllString(files[root+document], ""), -1) {
					if !briefSDKName.MatchString(mention[1]) || declared[mention[1]] {
						continue
					}
					// A name that ends in _ stands for a family of calls.
					family := false
					for one := range declared {
						family = family || strings.HasSuffix(mention[1], "_") && strings.HasPrefix(one, mention[1])
					}
					if !family {
						t.Errorf("%s: %s names %s, which the SDK does not declare", name, document, mention[1])
					}
				}
			}
		}
	}
}

// A target is offered once its files are there, and a registry with a mistake is refused.
func Test_v1_firmware_targets_NeedTheirFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "starters", "families"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sdk", "examples", "linux-app"), 0o700); err != nil {
		t.Fatal(err)
	}
	client := tests.NewWithEnv(t, map[string]string{"APP_DEBUG": "false", "IOT_FIRMWARE_PATH": root, "IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts")})
	manager := signedInPerson(t, client, "admin@example.test")
	built := func(change map[string]any) map[string]any {
		entry := map[string]any{"id": "linux", "name": "Linux", "kind": "built", "roles": []string{"direct", "gateway"}, "example": "linux-app",
			"developer_paths": []string{"app/"}, "toolchain": "GCC 13", "build": "cmake --build build", "run": "./build/app", "order": 30}
		for key, now := range change {
			entry[key] = now
			if now == nil {
				delete(entry, key)
			}
		}

		return entry
	}
	assisted := func(id string, notes any, order int) map[string]any {
		return map[string]any{"id": id, "name": id, "kind": "ai_assisted", "roles": []string{"direct"}, "developer_paths": []string{"app/"}, "family_notes": notes, "order": order}
	}
	body := ""
	offered := func(targets ...map[string]any) (int, string) {
		t.Helper()
		written, err := json.Marshal(map[string]any{"format": 1, "targets": targets})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "starters", "targets.json"), written, 0o600); err != nil {
			t.Fatal(err)
		}
		res := manager.Send(http.MethodGet, acmeManagedPath+"/firmware/targets", nil, nil)
		body = res.Body
		var answer struct{ Data []struct{ ID string } }
		_ = json.Unmarshal([]byte(body), &answer)
		ids := []string{}
		for _, one := range answer.Data {
			ids = append(ids, one.ID)
		}

		return res.Status, strings.Join(ids, ",")
	}
	all := []map[string]any{built(nil), assisted("stm32", "families/stm32.md", 10), assisted("other", nil, 90)}
	if status, ids := offered(all...); status != http.StatusOK || ids != "other" {
		t.Errorf("without their files the targets are %d %q", status, ids)
	}
	for _, path := range []string{"sdk/examples/linux-app/CMakeLists.txt", "starters/families/stm32.md"} {
		if err := os.WriteFile(filepath.Join(root, path), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if status, ids := offered(all...); status != http.StatusOK || ids != "linux,stm32,other" {
		t.Errorf("with their files the targets are %d %q", status, ids)
	}

	tests.ExpectServerError(t)
	notes := assisted("other", nil, 90)
	notes["build_notes"] = "Run menuconfig first."
	for name, targets := range map[string][]map[string]any{
		"an id with capitals": {built(map[string]any{"id": "Linux"})}, "an unknown kind": {built(map[string]any{"kind": "simulated"})},
		"no roles": {built(map[string]any{"roles": []string{}})}, "an unknown role": {built(map[string]any{"roles": []string{"broker"}})},
		"a developer path without a slash":     {built(map[string]any{"developer_paths": []string{"app"}})},
		"a built target without a build":       {built(map[string]any{"build": nil})},
		"family notes on a built target":       {built(map[string]any{"family_notes": "families/x.md"})},
		"empty build notes":                    {built(map[string]any{"build_notes": " "})},
		"a .gitignore line with a newline":     {built(map[string]any{"gitignore_extra": []string{"sdkconfig\nbuild/"}})},
		"build notes on an AI-assisted target": {notes},
		"one id twice":                         {built(nil), built(nil)},
	} {
		if status, ids := offered(targets...); status != http.StatusInternalServerError {
			t.Errorf("%s answered %d %q", name, status, ids)
		} else if strings.TrimSpace(body) != `{"message":"Server Error"}` {
			// The cause names a path on the server.
			t.Errorf("%s says %s", name, body)
		}
	}
}

// Ten downloads a minute for one person.
func Test_v1_firmware_starters_TenAMinute(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"IOT_FIRMWARE_PATH": filepath.Join(tests.Root(), "firmware"), "IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts")})
	exec(t, client, recordedSQL(t, "firmware-starters.setup"))
	client.Freeze()
	manager := signedInPerson(t, client, "admin@example.test")
	body := map[string]any{"target": "other", "role": "direct", "node_artifact_uuid": "00000000-0000-4000-8000-0000000f2012"}
	for range 10 {
		if res := manager.Send(http.MethodPost, acmeManagedPath+"/firmware/starters", body, nil); res.Status != http.StatusOK {
			t.Fatalf("a starter answered %d %s", res.Status, res.Body)
		}
	}
	if res := manager.Send(http.MethodPost, acmeManagedPath+"/firmware/starters", body, nil); res.Status != http.StatusTooManyRequests {
		t.Errorf("the eleventh starter answered %d", res.Status)
	}
}
