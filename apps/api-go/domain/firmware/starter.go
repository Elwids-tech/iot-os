package firmware

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"app/support/php"
)

// Composes a firmware starter (StarterBuilder, spec 027 starter layout) from a target, a
// role and published profile revisions: no database, no authorization and no
// credentials.

// replaceable are the paths an update replaces.
var replaceable = []string{"sdk/", "generated/", ".iotos/", "AGENTS.md", "CLAUDE.md"}

// sdkPaths are what a starter's sdk/ holds: no tests, tools or other boards' examples.
var sdkPaths = []string{
	"CHANGELOG.md", "CMakeLists.txt", "LICENSE", "README.md", "THIRD_PARTY.md", "VERSION",
	"cmake", "examples/desktop-simulator", "include", "ports", "src", "starter", "third_party",
}

var sdkExcluded = []string{"examples/desktop-simulator/sample-config/"}

// refusal is a ValidationException on one field.
type refusal struct{ field, message string }

func (r *refusal) Error() string { return r.message }

// profileInput is a published revision with every one up to it.
type profileInput struct {
	ArtifactUUID string
	ProfileUUID  string
	Revisions    []revision
}

// file is one file of an archive.
type file struct {
	path, contents string
}

// starter is a built starter.
type starter struct {
	root     string
	files    []file
	manifest *php.Object
}

// builder builds starters from a firmware root and the contracts.
type builder struct {
	registry  registry
	contracts string
	// brand is the product's name for the organization (Brands::nameFor).
	brand string
	now   time.Time
}

func (b builder) starters() string { return b.registry.root + "/starters" }

func (b builder) sdkVersion() (string, error) {
	version, err := readFile(b.registry.root + "/sdk/VERSION")

	return strings.TrimSpace(version), err
}

// configReadme is the config/README.md starters and connection settings share.
func (b builder) configReadme() (string, error) {
	return readFile(b.starters() + "/templates/config-README.md")
}

// profile is a profile's last listed revision as a type, with its history.
func profileOf(input profileInput) (deviceType, error) {
	revisions := append([]revision(nil), input.Revisions...)
	sort.SliceStable(revisions, func(i, j int) bool { return revisions[i].Number < revisions[j].Number })
	definition := revisions[len(revisions)-1].Definition
	metrics, err := metricsOf(definition)
	if err != nil {
		return deviceType{}, err
	}
	past, err := historyOf(revisions)
	if err != nil {
		return deviceType{}, err
	}
	artifact := input.ArtifactUUID

	return deviceType{
		Code:         text(lookup(definition, "profile", "code")),
		Name:         text(lookup(definition, "profile", "name")),
		Revision:     integer(lookup(definition, "profile", "revision")),
		ArtifactUUID: &artifact,
		Metrics:      metrics,
		History:      past,
	}, nil
}

func defaultHealth() deviceType {
	return deviceType{Code: "gateway-health", CIdentifier: "gateway_health", Name: "Gateway health", Revision: 1,
		Metrics: healthMetrics(), DefaultHealth: true, IsNode: true}
}

func (b builder) build(t target, role string, node *profileInput, deviceTypes []profileInput) (*starter, error) {
	gateway := role == "gateway"
	if err := check(t, role, node, deviceTypes); err != nil {
		return nil, err
	}
	var profiles []deviceType
	inputs := deviceTypes
	if node != nil {
		inputs = append([]profileInput{*node}, deviceTypes...)
	}
	codes := map[string]bool{}
	var codeList []string
	for _, input := range inputs {
		profile, err := profileOf(input)
		if err != nil {
			return nil, err
		}
		if codes[profile.Code] {
			return nil, &refusal{"device_type_artifact_uuids", "Each profile can appear only once in a starter."}
		}
		codes[profile.Code] = true
		codeList = append(codeList, profile.Code)
		profiles = append(profiles, profile)
	}
	var taken []string
	if node == nil {
		taken = []string{"gateway_health"}
	}
	for i, id := range identifiers(codeList, taken...) {
		profiles[i].CIdentifier = id
	}
	var nodeType deviceType
	types := profiles
	if node != nil {
		nodeType = profiles[0]
		nodeType.IsNode = true
		types = profiles[1:]
	} else {
		nodeType = defaultHealth()
	}
	for i, typ := range append([]deviceType{nodeType}, types...) {
		if len(typ.Metrics) > maxMetrics {
			field := "device_type_artifact_uuids"
			if i == 0 {
				field = "node_artifact_uuid"
			}

			return nil, &refusal{field, fmt.Sprintf("%s has %d reported metrics; a device type holds at most %d (IOTOS_MAX_METRICS_PER_TYPE). Raise IOTOS_MAX_METRICS_PER_TYPE when building, or report fewer parameters.",
				typ.Name, len(typ.Metrics), maxMetrics)}
		}
	}

	developer := t.developerPaths()[0]
	rootCode := nodeType.Code
	if gateway {
		rootCode = types[0].Code
	}
	root := rootCode + "-" + t.ID() + "-starter"
	manifest, err := b.manifest(t, role, nodeType, types)
	if err != nil {
		return nil, err
	}
	facts, err := b.facts(t, gateway, nodeType, types, developer, root)
	if err != nil {
		return nil, err
	}

	files, err := b.sdkFiles()
	if err != nil {
		return nil, err
	}
	product := comment(b.brand)
	generated := &tables{product: product}
	made, err := generated.files(nodeType, types, gateway)
	if err != nil {
		return nil, err
	}
	for name, contents := range made {
		files["generated/"+name] = contents
	}
	add := func(at, source string) error {
		contents, err := readFile(source)
		files[at] = contents

		return err
	}
	if err := add(".iotos/device-brief.schema.json", b.contracts+"/firmware/v1/device-brief.schema.json"); err != nil {
		return nil, err
	}
	if err := add(".iotos/porting.md", b.starters()+"/templates/porting.md"); err != nil {
		return nil, err
	}
	if t.Kind() == "built" {
		example, err := b.exampleFiles(t)
		if err != nil {
			return nil, err
		}
		for name, contents := range example {
			files[name] = contents
		}
	} else {
		if t.entry.Values["family_notes"] != nil {
			if err := add(".iotos/family.md", b.starters()+"/"+t.familyNotes()); err != nil {
				return nil, err
			}
		}
		if err := add(".iotos/reference/main.c", b.registry.root+"/sdk/examples/linux-app/app/main.c"); err != nil {
			return nil, err
		}
		ports, err := directory(b.registry.root + "/sdk/ports/templates")
		if err != nil {
			return nil, err
		}
		for name, contents := range ports {
			files[developer+"ports/"+name] = contents
		}
	}
	field := &stubs{product: product}
	written, err := field.files(nodeType, types, gateway)
	if err != nil {
		return nil, err
	}
	for name, contents := range written {
		files[developer+name] = contents
	}
	for at, template := range map[string]string{"README.md": "README.md.tmpl", "AGENTS.md": "AGENTS.md.tmpl", ".gitignore": "gitignore.tmpl"} {
		if files[at], err = b.render(template, facts); err != nil {
			return nil, err
		}
	}
	if err := add("CLAUDE.md", b.starters()+"/templates/CLAUDE.md.tmpl"); err != nil {
		return nil, err
	}
	if err := add("config/README.md", b.starters()+"/templates/config-README.md"); err != nil {
		return nil, err
	}
	if files["iotos-starter.json"], err = prettyJSON(manifest); err != nil {
		return nil, err
	}

	return &starter{root: root, files: sorted(files), manifest: manifest}, nil
}

// sorted is ksort with SORT_STRING: by path, byte by byte.
func sorted(files map[string]string) []file {
	out := make([]file, 0, len(files))
	for name, contents := range files {
		out = append(out, file{name, contents})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })

	return out
}

func check(t target, role string, node *profileInput, deviceTypes []profileInput) error {
	supported := false
	for _, allowed := range t.roles() {
		supported = supported || allowed == role
	}
	switch {
	case !supported:
		return &refusal{"role", t.Name() + " does not support the " + role + " role."}
	case role == "direct" && (node == nil || len(deviceTypes) > 0):
		return &refusal{"node_artifact_uuid", "A direct device needs its own profile and no device types."}
	case role == "gateway" && (len(deviceTypes) == 0 || len(deviceTypes) > maxTypes):
		return &refusal{"device_type_artifact_uuids", fmt.Sprintf("A gateway starter needs 1 to %d device types (IOTOS_MAX_DEVICE_TYPES). Raise IOTOS_MAX_DEVICE_TYPES when building to go beyond %d.", maxTypes, maxTypes)}
	}

	return nil
}

func (b builder) manifest(t target, role string, node deviceType, types []deviceType) (*php.Object, error) {
	version, err := b.sdkVersion()
	if err != nil {
		return nil, err
	}
	metrics, retired := php.NewObject(), php.NewObject()
	for _, typ := range append([]deviceType{node}, types...) {
		if typ.DefaultHealth {
			continue
		}
		metrics.Set(typ.Code, *typ.History.Metrics)
		retired.Set(typ.Code, *typ.History.Retired)
	}
	warnings := php.List{}
	for _, typ := range append([]deviceType{node}, types...) {
		if size := birthBytes(typ.Metrics); size > txBuffer {
			warning := php.NewObject()
			warning.Set("code", "birth_over_tx_buffer")
			warning.Set("message", fmt.Sprintf("A birth of %s can reach about %d bytes, more than the default IOTOS_TX_BUFFER of %d. Raise IOTOS_TX_BUFFER when building, or the SDK refuses the birth.", typ.Name, size, txBuffer))
			warning.Set("subject", typ.Code)
			warnings = append(warnings, warning)
		}
	}
	shownTarget := php.NewObject()
	shownTarget.Set("id", t.ID())
	shownTarget.Set("kind", t.Kind())
	shownTarget.Set("name", t.Name())
	shownNode := php.NewObject()
	if node.DefaultHealth {
		shownNode.Set("default_health", true)
		shownNode.Set("c_identifier", "gateway_health")
	} else {
		shownNode.Set("default_health", false)
		shownNode.Set("code", node.Code)
		shownNode.Set("c_identifier", node.CIdentifier)
		shownNode.Set("name", node.Name)
		shownNode.Set("revision", php.Int(node.Revision))
		shownNode.Set("artifact_uuid", textOrNil(node.ArtifactUUID))
	}
	shownTypes := php.List{}
	for _, typ := range types {
		shown := php.NewObject()
		shown.Set("code", typ.Code)
		shown.Set("c_identifier", typ.CIdentifier)
		shown.Set("name", typ.Name)
		shown.Set("revision", php.Int(typ.Revision))
		shown.Set("artifact_uuid", textOrNil(typ.ArtifactUUID))
		shownTypes = append(shownTypes, shown)
	}
	paths := php.List{}
	for _, path := range replaceable {
		paths = append(paths, path)
	}
	manifest := php.NewObject()
	manifest.Set("format", php.Int(1))
	manifest.Set("sdk_version", version)
	manifest.Set("target", shownTarget)
	manifest.Set("role", role)
	manifest.Set("generated_at", b.now.UTC().Format("2006-01-02T15:04:05Z"))
	manifest.Set("node", shownNode)
	manifest.Set("device_types", shownTypes)
	manifest.Set("metrics", metrics)
	manifest.Set("retired", retired)
	manifest.Set("replaceable", paths)
	manifest.Set("developer_paths", t.entry.Values["developer_paths"])
	manifest.Set("warnings", warnings)

	return manifest, nil
}

func (b builder) facts(t target, gateway bool, node deviceType, types []deviceType, developer, root string) (map[string]string, error) {
	built := t.Kind() == "built"
	describe := func(typ deviceType) string {
		return typ.Name + " (`" + typ.Code + "`), revision " + strconv.FormatInt(typ.Revision, 10) + ", " + strconv.Itoa(len(typ.Metrics)) + " metrics, in `generated/profiles/" + typ.Code + ".json`"
	}
	var profiles []string
	if gateway {
		own := "the SDK's default health table, filled by the SDK."
		if !node.DefaultHealth {
			own = describe(node) + ". The SDK fills the standard health metrics."
		}
		profiles = append(profiles, "- **This gateway's own metrics**: "+own)
		for _, typ := range types {
			profiles = append(profiles, "- **Device type**: "+describe(typ)+".")
		}
	} else {
		profiles = append(profiles, "- **This device**: "+describe(node)+".")
	}
	family := ""
	if t.entry.Values["family_notes"] != nil {
		family = " and `.iotos/family.md`"
	}
	version, err := b.sdkVersion()
	if err != nil {
		return nil, err
	}
	pick := func(yes bool, a, c string) string {
		if yes {
			return a
		}

		return c
	}
	title := node.Name
	if gateway {
		title = types[0].Name + " gateway"
	}
	buildSection := t.Name() + " has no tested project yet. The coding agent sets one up for your toolchain and fills the ports in `" + developer + "ports/`, following `.iotos/porting.md`" + family + "."
	if built {
		buildSection = "```sh\n" + t.text("build") + "\n" + t.text("run") + "\n```\n\n"
		if t.has("build_notes") {
			buildSection += t.text("build_notes") + "\n\n"
		}
		buildSection += "Tested with " + t.text("toolchain") + "."
	}
	projectFiles := ""
	if built {
		if projectFiles, err = b.projectFileList(t); err != nil {
			return nil, err
		}
	}
	simulator := ""
	if gateway {
		simulator = " --devices " + types[0].Code + "=10"
	}
	portSection := "This target's ports are built and tested, so there is nothing to port: skip this step. Change the build files only when the developer asks."
	if !built {
		portSection = strings.Join([]string{
			t.Name() + " has no tested port yet, so write it before the field side:",
			"",
			"1. Read `.iotos/porting.md`" + family + ", and agree the plan with the developer.",
			"2. Fill the templates in `" + developer + "ports/` for the board's network, TLS, clock, flash and RTOS.",
			"3. Write `" + developer + "main.c` following `.iotos/reference/main.c`, which shows how a program runs the SDK, and set up the build as `.iotos/porting.md` describes.",
			"4. Check the port against the platform as `.iotos/porting.md` describes: connect, then the birth, then a command.",
		}, "\n")
	}

	return map[string]string{
		"title":              title + " firmware starter for " + t.Name(),
		"root":               root,
		"target_name":        t.Name(),
		"role_text":          pick(gateway, "a gateway that publishes the devices behind it", "a device that connects directly and publishes its own metrics"),
		"role_word":          pick(gateway, "a gateway", "a direct device"),
		"sdk_version":        version,
		"project_text":       pick(built, "a project that builds with "+t.text("toolchain"), "port templates for a coding agent to fill"),
		"profiles_list":      "The profiles in this starter:\n\n" + strings.Join(profiles, "\n"),
		"developer_path":     developer,
		"build_section":      buildSection,
		"build_command":      pick(built, "`"+t.text("build")+"`", "the build set up in step 6"),
		"settings_section":   pick(gateway, "On the gateway's page in "+b.brand+", open **Firmware** and choose **Download settings**.", "On the device's page in "+b.brand+", choose **Firmware**, then **Download settings**."),
		"simulator_args":     simulator,
		"developer_extra":    pick(built, ", `main.c` runs the SDK, and `device-brief.yaml` records the hardware", ", `"+developer+"ports/` connects the SDK to the board, and `device-brief.yaml` records the hardware"),
		"project_files":      projectFiles,
		"project_files_text": pick(built, ", build files", ""),
		"replaceable":        strings.Join(replaceable, " "),
		"gitignore_extra":    strings.Join(t.strings("gitignore_extra"), "\n"),
		"hardware_note":      pick(built, " This starter is already set up for "+t.Name()+": confirm the board and its peripherals, and skip the questions about porting.", ""),
		"gateway_note":       pick(gateway, ", and how each device's ID is formed (unique on this gateway, at most 24 characters)", ""),
		"devices_note":       pick(gateway, "`field_devices` in `field.c` lists each device behind the gateway, from the brief's addressing: its ID and its profile's code;", "`field_devices` stays empty: a direct device publishes its own metrics;"),
		"port_section":       portSection,
	}, nil
}

// projectFileList is the example's files and folders at the root, outside the
// developer paths.
func (b builder) projectFileList(t target) (string, error) {
	example, err := b.exampleFiles(t)
	if err != nil {
		return "", err
	}
	var list strings.Builder
	seen := map[string]bool{}
	for _, f := range sorted(example) {
		top := f.path
		if at := strings.Index(f.path, "/"); at >= 0 {
			top = f.path[:at+1]
		}
		inside := false
		for _, developer := range t.developerPaths() {
			inside = inside || developer == top
		}
		if !inside && !seen[top] {
			seen[top] = true
			list.WriteString(", `" + top + "`")
		}
	}

	return list.String(), nil
}

var placeholder = regexp.MustCompile(`\{\{([a-z_]+)\}\}`)

func (b builder) render(template string, facts map[string]string) (string, error) {
	source, err := readFile(b.starters() + "/templates/" + template)
	if err != nil {
		return "", err
	}
	var missing error
	rendered := placeholder.ReplaceAllStringFunc(source, func(match string) string {
		name := match[2 : len(match)-2]
		value, known := facts[name]
		if !known && missing == nil {
			missing = fmt.Errorf("Template %s uses an unknown placeholder %s.", template, name)
		}

		return value
	})

	return strings.TrimRight(rendered, "\n") + "\n", missing
}

func (b builder) sdkFiles() (map[string]string, error) {
	root := b.registry.root + "/sdk"
	files := map[string]string{}
	for _, name := range sdkPaths {
		if isFile(root + "/" + name) {
			contents, err := readFile(root + "/" + name)
			if err != nil {
				return nil, err
			}
			files["sdk/"+name] = contents

			continue
		}
		found, err := directory(root + "/" + name)
		if err != nil {
			return nil, err
		}
		for relative, contents := range found {
			full := name + "/" + relative
			excluded := false
			for _, prefix := range sdkExcluded {
				excluded = excluded || strings.HasPrefix(full, prefix)
			}
			if !excluded {
				files["sdk/"+full] = contents
			}
		}
	}

	return files, nil
}

// exampleFiles are a built target's example, but the field files, which are generated.
func (b builder) exampleFiles(t target) (map[string]string, error) {
	found, err := directory(b.registry.root + "/sdk/examples/" + t.text("example"))
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	for name, contents := range found {
		inDeveloper := false
		for _, prefix := range t.developerPaths() {
			inDeveloper = inDeveloper || strings.HasPrefix(name, prefix)
		}
		switch path.Base(name) {
		case "field.c", "field.h", "device-brief.example.yaml":
			if inDeveloper {
				continue
			}
		}
		files[name] = contents
	}

	return files, nil
}
