package firmware

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"app/support/php"
)

// The firmware targets in firmware/starters/targets.json (TargetRegistry, spec 027 R2):
// a built target is offered once its example is in the SDK copy, an AI-assisted one once
// its family notes are there.

// target is one registry entry, as written.
type target struct {
	entry *php.Object
}

func (t target) text(key string) string {
	value, _ := t.entry.Values[key].(string)

	return value
}

func (t target) has(key string) bool {
	_, present := t.entry.Get(key)

	return present
}

func (t target) ID() string   { return t.text("id") }
func (t target) Name() string { return t.text("name") }
func (t target) Kind() string { return t.text("kind") }

func (t target) strings(key string) []string {
	var out []string
	for _, item := range items(t.entry.Values[key]) {
		value, _ := item.(string)
		out = append(out, value)
	}

	return out
}

func (t target) roles() []string          { return t.strings("roles") }
func (t target) developerPaths() []string { return t.strings("developer_paths") }

// familyNotes is the AI-assisted target's notes, or "" when it has none.
func (t target) familyNotes() string { return t.text("family_notes") }

func (t target) order() int64 {
	order, _ := t.entry.Values["order"].(php.Int)

	return int64(order)
}

// view is the entry as `GET firmware/targets` shows it.
func (t target) view() *php.Object {
	out := php.NewObject()
	out.Set("id", t.entry.Values["id"])
	out.Set("name", t.entry.Values["name"])
	out.Set("kind", t.entry.Values["kind"])
	out.Set("roles", t.entry.Values["roles"])
	out.Set("toolchain", t.entry.Values["toolchain"])

	return out
}

// registry reads the targets under a firmware root.
type registry struct {
	root string
}

var (
	targetID       = regexp.MustCompile(`^[a-z0-9-]{2,40}$`)
	developerPath  = regexp.MustCompile(`^[a-z0-9_-]+/$`)
	exampleName    = regexp.MustCompile(`^[a-z0-9-]+$`)
	familyNotePath = regexp.MustCompile(`^families/[a-z0-9-]+\.md$`)
)

// all is every valid entry, available or not; a broken registry is a server error.
func (r registry) all() ([]target, error) {
	path := r.root + "/starters/targets.json"
	raw, err := os.ReadFile(path)
	var decoded php.Value
	if err == nil {
		decoded, _ = php.Decode(raw)
	}
	listed, isList := lookup(decoded, "targets").(php.List)
	if format, _ := lookup(decoded, "format").(php.Int); err != nil || format != 1 || !isList {
		return nil, fmt.Errorf("The firmware target registry at %s is missing or is not format 1.", path)
	}
	seen := map[string]bool{}
	targets := make([]target, 0, len(listed))
	for index, item := range listed {
		problem := problemOf(item)
		entry, _ := item.(*php.Object)
		if problem == "" && seen[target{entry}.ID()] {
			problem = "duplicate id " + target{entry}.ID()
		}
		if problem != "" {
			return nil, fmt.Errorf("Firmware target %d: %s.", index, problem)
		}
		seen[target{entry}.ID()] = true
		targets = append(targets, target{entry})
	}

	return targets, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)

	return err == nil && info.Mode().IsRegular()
}

// available are the targets offered: built first, then AI-assisted, each by order.
func (r registry) available() ([]target, error) {
	all, err := r.all()
	if err != nil {
		return nil, err
	}
	var out []target
	for _, t := range all {
		if t.Kind() == "built" {
			if isFile(r.root + "/sdk/examples/" + t.text("example") + "/CMakeLists.txt") {
				out = append(out, t)
			}

			continue
		}
		if notes := t.entry.Values["family_notes"]; notes == nil || isFile(r.root+"/starters/"+t.familyNotes()) {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Kind() != "built") != (b.Kind() != "built") {
			return a.Kind() == "built"
		}
		if a.order() != b.order() {
			return a.order() < b.order()
		}

		return a.ID() < b.ID()
	})

	return out, nil
}

func (r registry) find(id string) (*target, error) {
	available, err := r.available()
	if err != nil {
		return nil, err
	}
	for _, t := range available {
		if t.ID() == id {
			return &t, nil
		}
	}

	return nil, nil
}

func (r registry) ids() ([]string, error) {
	available, err := r.available()
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(available))
	for i, t := range available {
		ids[i] = t.ID()
	}

	return ids, nil
}

// problemOf is TargetRegistry::problem: what is wrong with an entry, or "".
func problemOf(value php.Value) string {
	entry, isObject := value.(*php.Object)
	if !isObject {
		if _, isList := value.(php.List); isList {
			return "id must match [a-z0-9-]{2,40}"
		}

		return "is not an object"
	}
	t := target{entry}
	if id, isText := entry.Values["id"].(string); !isText || !targetID.MatchString(id) {
		return "id must match [a-z0-9-]{2,40}"
	}
	if name, isText := entry.Values["name"].(string); !isText || name == "" {
		return "needs a name"
	}
	kind, _ := entry.Values["kind"].(string)
	if kind != "built" && kind != "ai_assisted" {
		return "kind must be built or ai_assisted"
	}
	listed, isList := entry.Values["roles"].(php.List)
	valid := isList && len(listed) > 0
	seen := map[string]bool{}
	for _, role := range listed {
		name, isText := role.(string)
		if !isText || (name != "direct" && name != "gateway") || seen[name] {
			valid = false
		}
		seen[name] = true
	}
	if !valid {
		return "roles must be a non-empty subset of direct and gateway"
	}
	paths, isList := entry.Values["developer_paths"].(php.List)
	valid = isList && len(paths) > 0
	for _, path := range paths {
		if text, isText := path.(string); !isText || !developerPath.MatchString(text) {
			valid = false
		}
	}
	if !valid {
		return "developer_paths must list folders such as app/"
	}
	if _, isInt := entry.Values["order"].(php.Int); !isInt {
		return "order must be an integer"
	}
	if ignored, present := entry.Get("gitignore_extra"); present && ignored != nil {
		lines, isList := ignored.(php.List)
		valid = isList
		for _, line := range lines {
			if text, isText := line.(string); !isText || text == "" || strings.Contains(text, "\n") {
				valid = false
			}
		}
		if !valid {
			return "gitignore_extra must list .gitignore lines"
		}
	}
	if kind == "built" {
		example, isText := entry.Values["example"].(string)
		_, toolchain := entry.Values["toolchain"].(string)
		_, build := entry.Values["build"].(string)
		_, run := entry.Values["run"].(string)
		if !isText || !exampleName.MatchString(example) || !toolchain || !build || !run {
			return "a built target needs an example, a toolchain, a build command and a run command"
		}
		if t.has("build_notes") {
			if notes, isText := entry.Values["build_notes"].(string); !isText || strings.TrimSpace(notes) == "" {
				return "build_notes must be text"
			}
		}
		if t.has("family_notes") {
			return "family_notes is only for AI-assisted targets"
		}

		return ""
	}
	for _, key := range []string{"example", "toolchain", "build", "run", "build_notes"} {
		if t.has(key) {
			return "example, toolchain, build, run and build_notes are only for built targets"
		}
	}
	notes, present := entry.Get("family_notes")
	if !present {
		return "family_notes must be null or families/<name>.md"
	}
	if notes != nil {
		if text, isText := notes.(string); !isText || !familyNotePath.MatchString(text) {
			return "family_notes must be null or families/<name>.md"
		}
	}

	return ""
}

// directory is every file under a folder but hidden ones, by path.
func directory(root string) (map[string]string, error) {
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("The firmware sources are missing %s.", root)
	}
	files := map[string]string{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		relative := filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator)))
		for _, part := range strings.Split(relative, "/") {
			if strings.HasPrefix(part, ".") {
				return nil
			}
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[relative] = string(contents)

		return nil
	})

	return files, err
}

func readFile(path string) (string, error) {
	contents, err := os.ReadFile(path)
	if err != nil || !isFile(path) {
		return "", fmt.Errorf("The firmware sources are missing %s.", path)
	}

	return string(contents), nil
}
