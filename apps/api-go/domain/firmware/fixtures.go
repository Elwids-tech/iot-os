package firmware

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"go.laravel.com/date"

	"app/support/php"
	"app/support/settings"
)

// Starters and connection settings built from contracts/firmware/fixtures, with no
// database: what CI compiles for every target (spec 027, research R16), and the golden
// outputs a change to the generator is reviewed against (R19).

// fixtureStarters are the starters built for every target that supports their role.
var fixtureStarters = []struct {
	name, role string
	profiles   []string
}{
	{"direct-direct-sensor", "direct", []string{"direct-sensor"}},
	{"direct-relay", "direct", []string{"relay"}},
	{"gateway-water-energy", "gateway", []string{"water-meter", "energy-meter"}},
}

// goldenStarters are the starters kept as golden outputs, for the target `linux`.
var goldenStarters = []struct{ name, starter string }{
	{"direct-relay-r2-linux", "direct-relay"},
	{"gateway-water-energy-linux", "gateway-water-energy"},
}

// goldenDeveloperFiles are the developer's files among them, beside generated/ and the
// manifest.
var goldenDeveloperFiles = []string{"field.c", "field.h", "device-brief.example.yaml"}

// Fixtures builds from the fixtures of a repository's contracts.
type Fixtures struct {
	made builder
	// Revision is the newest profile revision used; 0 means all of them.
	Revision int64
}

// FixturesFrom reads the paths from the settings, as the API does.
func FixturesFrom(ctx context.Context) Fixtures {
	from := settings.From(ctx)

	return Fixtures{made: builder{
		registry:  registry{root: strings.TrimRight(from.FirmwarePath, "/")},
		contracts: strings.TrimRight(from.ContractsPath, "/"),
		brand:     "IoT OS",
		now:       date.Now(ctx),
	}}
}

func (f Fixtures) path() string { return f.made.contracts + "/firmware/fixtures" }

// profile is a fixture profile as the builder takes it.
func (f Fixtures) profile(code string) (*profileInput, error) {
	raw, err := os.ReadFile(f.path() + "/profiles/" + code + ".json")
	if err != nil {
		return nil, err
	}
	decoded, _ := php.Decode(raw)
	input := &profileInput{ProfileUUID: text(lookup(decoded, "profile", "uuid"))}
	for _, item := range items(lookup(decoded, "revisions")) {
		number := integer(lookup(item, "revision"))
		if f.Revision > 0 && number > f.Revision {
			continue
		}
		input.Revisions = append(input.Revisions, revision{Number: number, Definition: lookup(item, "definition")})
		input.ArtifactUUID = text(lookup(item, "artifact_uuid"))
	}
	if len(input.Revisions) == 0 {
		return nil, fmt.Errorf("the fixture profile %s has no revision up to %d", code, f.Revision)
	}

	return input, nil
}

func (f Fixtures) build(t target, role string, codes []string) (*starter, error) {
	var profiles []profileInput
	for _, code := range codes {
		input, err := f.profile(code)
		if err != nil {
			return nil, err
		}
		profiles = append(profiles, *input)
	}
	if role == "direct" {
		return f.made.build(t, role, &profiles[0], nil)
	}

	return f.made.build(t, role, nil, profiles)
}

// Write puts every fixture starter in <output>/<target>/<starter>/ and returns the
// folders.
func (f Fixtures) Write(output string) ([]string, error) {
	targets, err := f.made.registry.available()
	if err != nil {
		return nil, err
	}
	var written []string
	for _, t := range targets {
		for _, wanted := range fixtureStarters {
			if !slices.Contains(t.roles(), wanted.role) {
				continue
			}
			made, err := f.build(t, wanted.role, wanted.profiles)
			if err != nil {
				return nil, err
			}
			folder := filepath.Join(output, t.ID(), wanted.name)
			if err := writeFiles(folder, made.files); err != nil {
				return nil, err
			}
			written = append(written, folder)
		}
	}

	return written, nil
}

// goldenCase is one golden output: its name and its files, by path.
type goldenCase struct {
	Name  string   `json:"name"`
	Files []string `json:"files"`
	files []file
}

func (f Fixtures) golden() ([]goldenCase, error) {
	var cases []goldenCase
	add := func(name string, files []file) {
		made := goldenCase{Name: name, files: files}
		for _, one := range files {
			made.Files = append(made.Files, one.path)
		}
		cases = append(cases, made)
	}
	linux, err := f.made.registry.find("linux")
	if err != nil {
		return nil, err
	}
	if linux == nil {
		return nil, errors.New("the target linux is not available")
	}
	developer := linux.developerPaths()[0]
	for _, golden := range goldenStarters {
		wanted := fixtureStarters[slices.IndexFunc(fixtureStarters, func(one struct {
			name, role string
			profiles   []string
		}) bool {
			return one.name == golden.starter
		})]
		made, err := f.build(*linux, wanted.role, wanted.profiles)
		if err != nil {
			return nil, err
		}
		kept := map[string]string{}
		for _, one := range made.files {
			name, own := strings.CutPrefix(one.path, developer)
			if strings.HasPrefix(one.path, "generated/") || own && slices.Contains(goldenDeveloperFiles, name) {
				kept[one.path] = one.contents
			}
		}
		// The manifest without the moment it was made.
		manifest := php.NewObject()
		for _, key := range made.manifest.Keys {
			if key != "generated_at" {
				manifest.Set(key, made.manifest.Values[key])
			}
		}
		if kept["iotos-starter.json"], err = prettyJSON(manifest); err != nil {
			return nil, err
		}
		add(golden.name, sorted(kept))
	}
	ca, err := readFile(f.path() + "/settings/test-ca.crt")
	if err != nil {
		return nil, err
	}
	for _, role := range []string{"direct", "gateway"} {
		values := settingsValues{subject: `device "Fixture relay"`, host: "mqtt.example.test", port: 8883, groupID: "fixture-group", edgeNodeID: "fixture-relay",
			hostID: "fixture-host", username: "edge-fixture-" + role, password: "placeholder-fixture-password-" + role, ca: ca, gateway: role == "gateway"}
		if values.gateway {
			values.subject, values.edgeNodeID = `gateway "Fixture gateway"`, "fixture-gateway"
		}
		files, err := renderSettings(f.made, values)
		if err != nil {
			return nil, err
		}
		// config/README.md is the starters' own template.
		add("settings-"+role, slices.DeleteFunc(files, func(one file) bool { return one.path == "config/README.md" }))
	}

	return cases, nil
}

// WriteGolden writes contracts/firmware/fixtures/expected anew, and returns its path.
func (f Fixtures) WriteGolden() (string, error) {
	cases, err := f.golden()
	if err != nil {
		return "", err
	}
	expected := f.path() + "/expected"
	for _, golden := range cases {
		if err := writeFiles(filepath.Join(expected, golden.Name), golden.files); err != nil {
			return "", err
		}
	}
	listed, err := listedCases(cases)
	if err != nil {
		return "", err
	}

	return expected, os.WriteFile(expected+"/cases.json", listed, 0o644)
}

func listedCases(cases []goldenCase) ([]byte, error) {
	encoded, err := json.MarshalIndent(struct {
		Format int          `json:"format"`
		Cases  []goldenCase `json:"cases"`
	}{1, cases}, "", "    ")

	return append(encoded, '\n'), err
}

// Differences compares contracts/firmware/fixtures/expected with what the generator
// makes now, and names each file that differs, is missing or is no longer made.
func (f Fixtures) Differences() ([]string, error) {
	cases, err := f.golden()
	if err != nil {
		return nil, err
	}
	listed, err := listedCases(cases)
	if err != nil {
		return nil, err
	}
	made := map[string]string{"cases.json": string(listed)}
	for _, golden := range cases {
		for _, one := range golden.files {
			made[golden.Name+"/"+one.path] = one.contents
		}
	}
	expected := f.path() + "/expected"
	var differ []string
	err = filepath.WalkDir(expected, func(at string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		kept, err := os.ReadFile(at)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(expected, at)
		if name = filepath.ToSlash(name); made[name] != string(kept) {
			differ = append(differ, name)
		}
		delete(made, name)

		return err
	})
	for name := range made {
		differ = append(differ, name)
	}
	sort.Strings(differ)

	return differ, err
}

// writeFiles replaces a folder with the files.
func writeFiles(folder string, files []file) error {
	if err := os.RemoveAll(folder); err != nil {
		return err
	}
	for _, one := range files {
		at := filepath.Join(folder, filepath.FromSlash(one.path))
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(at, []byte(one.contents), 0o644); err != nil {
			return err
		}
	}

	return nil
}
