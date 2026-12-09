package devices

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"unicode/utf8"

	"app/support/api"
	"app/support/php"

	"go.laravel.com/db"
)

// The models PHP names when a look-up finds nothing.
const (
	deviceProfileArtifactClass = `App\Domain\DeviceProfiles\Models\DeviceProfileArtifact`
	discoveryCandidateClass    = `App\Domain\Devices\Models\DiscoveryCandidate`
	adapterCandidateClass      = `App\Domain\DeviceAdapters\Models\AdapterCandidate`
)

// configuredDevice is what compiling a device's configuration reads of it.
type configuredDevice struct {
	ID                         int64
	UUID                       string
	OrganizationID             int64
	OrganizationUUID           string
	Draft                      *string
	DraftRevision              int64
	Lifecycle                  string
	DeploymentStatus           string
	DeploymentGeneration       int64
	StateRevision              int64
	CandidateID                *int64
	ReservedSourceUUID         *string
	AppliedConfigurationUUID   *string
	LastAppliedConfigurationID *string
	LimitPlaceAt               *string
}

const configuredDeviceColumns = `d.id, d.uuid::text as uuid, d.organization_id, o.uuid::text as organization_uuid, d.draft::text as draft,
	d.draft_revision, d.lifecycle, d.deployment_status, d.deployment_generation, d.state_revision,
	d.device_discovery_candidate_id as candidate_id, d.reserved_source_uuid::text as reserved_source_uuid,
	d.applied_configuration_uuid::text as applied_configuration_uuid,
	d.last_applied_configuration_uuid::text as last_applied_configuration_id, d.limit_place_at::text as limit_place_at`

// lockConfiguredDevice is DeviceConfigurationService::locked with what configuring
// reads: the device locked at the revision the person saw, not archived, not moving.
func lockConfiguredDevice(ctx context.Context, device, revision int64) (configuredDevice, error) {
	if _, err := lockDeviceForChange(ctx, device, revision); err != nil {
		return configuredDevice{}, err
	}

	return readConfiguredDevice(ctx, device)
}

func readConfiguredDevice(ctx context.Context, device int64) (configuredDevice, error) {
	found, err := db.Select[configuredDevice](ctx, `select `+configuredDeviceColumns+`
		from public.devices d join public.organizations o on o.id = d.organization_id where d.id = ?`, device)
	if err != nil {
		return configuredDevice{}, err
	}
	if len(found) == 0 {
		return configuredDevice{}, refuse(api.Message(http.StatusNotFound, "No query results for model ["+php.Device+"]."))
	}

	return found[0], nil
}

// profileArtifact is one published revision of a profile.
type profileArtifact struct {
	ID             int64
	UUID           string
	ProfileID      int64
	DefinitionHash string
	Definition     string
	ProfileStatus  string
}

// deviceArtifact is DeviceConfigurationService::artifact: a revision of a profile of the
// device's organization, else the model's 404.
func deviceArtifact(ctx context.Context, organization int64, uuid string) (profileArtifact, error) {
	var found []profileArtifact
	if api.IsUUID(uuid) {
		var err error
		found, err = db.Select[profileArtifact](ctx, `select a.id, a.uuid::text as uuid, a.device_profile_id as profile_id, a.definition_hash,
			a.definition::text as definition, p.status as profile_status
			from public.device_profile_artifacts a join public.device_profiles p on p.id = a.device_profile_id
			where a.uuid = ?::uuid and p.organization_id = ? and p.deleted_at is null`, uuid, organization)
		if err != nil {
			return profileArtifact{}, err
		}
	}
	if len(found) == 0 {
		return profileArtifact{}, refuse(api.Message(http.StatusNotFound, "No query results for model ["+deviceProfileArtifactClass+"]."))
	}

	return found[0], nil
}

// discoveredSource is a discovery candidate with its gateway and connection.
type discoveredSource struct {
	ID                 int64
	UUID               string
	OrganizationID     int64
	GatewayID          int64
	SourceDeviceID     string
	Status             string
	BirthRevision      *int64
	Metrics            *string
	EdgeNodeID         string
	ConnectionUUID     string
	GroupID            string
	SparkplugGatewayID int64
}

const discoveredSourceColumns = `c.id, c.uuid::text as uuid, c.organization_id, c.sparkplug_gateway_id as gateway_id, c.source_device_id, c.status,
	c.birth_revision, c.metrics::text as metrics, g.edge_node_id, n.uuid::text as connection_uuid, n.group_id, g.id as sparkplug_gateway_id`

func sourceByID(ctx context.Context, id int64) (*discoveredSource, error) {
	found, err := db.Select[discoveredSource](ctx, `select `+discoveredSourceColumns+`
		from public.device_discovery_candidates c join public.sparkplug_gateways g on g.id = c.sparkplug_gateway_id
		join public.sparkplug_connections n on n.id = g.sparkplug_connection_id where c.id = ?`, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// metricsOf is a candidate's birth metrics, decoded.
func (s *discoveredSource) metricsOf() php.Value {
	if s == nil || s.Metrics == nil {
		return nil
	}
	value, _ := php.Decode([]byte(*s.Metrics))

	return value
}

// keyedBy is Collection::keyBy over a list of objects: keyed by a field's text, in the
// order keys were first seen, each holding the last item with that key.
type keyedBy struct {
	keys  []string
	items map[string]php.Value
}

func keyBy(list php.Value, field string) keyedBy {
	keyed := keyedBy{items: map[string]php.Value{}}
	for _, item := range items(list) {
		key := phpStringOf(at(item, field))
		if _, seen := keyed.items[key]; !seen {
			keyed.keys = append(keyed.keys, key)
		}
		keyed.items[key] = item
	}

	return keyed
}

func (k keyedBy) get(key php.Value) (php.Value, bool) {
	text, isText := key.(string)
	if !isText {
		text = phpStringOf(key)
	}
	item, found := k.items[text]

	return item, found
}

// orderedErrors is a ValidationException's messages as PHP builds them in an array: a
// field set again keeps its first place and takes the new message.
type orderedErrors struct {
	fields   []string
	messages map[string]string
}

func (e *orderedErrors) set(field, message string) {
	if e.messages == nil {
		e.messages = map[string]string{}
	}
	if _, set := e.messages[field]; !set {
		e.fields = append(e.fields, field)
	}
	e.messages[field] = message
}

func (e *orderedErrors) refusal() error {
	invalid := &api.Invalid{}
	for _, field := range e.fields {
		invalid.Add(field, e.messages[field])
	}

	return refuse(invalid.Response())
}

// compileConfiguration is DeviceConfigurationService::compile: the device's draft
// checked against its profile revision and its source's birth, as the runtime's
// configuration document.
func compileConfiguration(ctx context.Context, device configuredDevice) (*php.Object, error) {
	var draft php.Value
	if device.Draft != nil {
		draft, _ = php.Decode([]byte(*device.Draft))
	}
	artifactUUID := at(draft, "artifact_uuid")
	if !truthy(artifactUUID) {
		return nil, refuse(api.Message(http.StatusUnprocessableEntity, "Select a published profile revision before validating or activating."))
	}
	artifact, err := deviceArtifact(ctx, device.OrganizationID, phpStringOf(artifactUUID))
	if err != nil {
		return nil, err
	}
	var candidate *discoveredSource
	if device.CandidateID != nil {
		if candidate, err = sourceByID(ctx, *device.CandidateID); err != nil {
			return nil, err
		}
	}
	if candidate == nil || at(draft, "candidate_uuid") != php.Value(candidate.UUID) {
		return nil, refuse(api.Message(http.StatusUnprocessableEntity, "Select a discovered source."))
	}
	if !sameBirthRevision(candidate.BirthRevision, at(draft, "birth_revision")) {
		return nil, refuse(api.Message(http.StatusConflict, "The source has a new birth certificate. Review its metrics before activating."))
	}
	definition, _ := php.Decode([]byte(artifact.Definition))
	parameters := keyBy(at(definition, "parameters"), "uuid")
	birth := candidate.metricsOf()
	metrics := keyBy(birth, "name")
	installation, err := openInstallation(ctx, device.ID)
	if err != nil {
		return nil, err
	}

	mappings := php.List{}
	used := map[string]bool{}
	errors := &orderedErrors{}
	keys, list := keysOf(at(draft, "mappings"))
	for i, mapping := range list {
		field := "mappings." + keys[i]
		parameter, known := parameters.get(at(mapping, "parameter_uuid"))
		if !known || !truthy(at(parameter, "reports_state")) || at(parameter, "kind") == php.Value("derived") {
			errors.set(field, "A mapping points to a parameter this profile revision does not report. Choose another parameter or remove the mapping.")

			continue
		}
		parameterUUID := phpStringOf(at(parameter, "uuid"))
		label := phpStringOf(at(parameter, "label"))
		metric, reported := metrics.get(at(mapping, "metric"))
		if !reported {
			// One problem per parameter: a mapping to a missing metric is not also "unmapped".
			used[parameterUUID] = true
			errors.set(field, label+" is mapped to "+phpStringOf(at(mapping, "metric"))+", which this source has not reported.")

			continue
		}
		if used[parameterUUID] {
			errors.set(field, "Each parameter can have only one input mapping.")
		}
		used[parameterUUID] = true
		conversion, err := resolveIngressConversion(parameter, mapping, field)
		if err != nil {
			return nil, err
		}
		dataType := phpStringOf(at(parameter, "data_type"))
		allowed := acceptedDatatypes(dataType, conversion.Values["ingress_conversion"] != nil)
		datatype := at(metric, "datatype")
		if !slices.Contains(allowed, datatypeText(datatype)) {
			errors.set(field, label+" expects "+dataType+", but this source reports "+phpStringOf(at(metric, "name"))+" as "+phpStringOf(datatype)+".")
		}
		command := at(mapping, "command_metric")
		var commandDatatype php.Value
		if truthy(command) {
			target, targetKnown := metrics.get(command)
			if !truthy(at(parameter, "accepts_command")) || !targetKnown || !slices.Contains(allowed, datatypeText(at(target, "datatype"))) {
				errors.set(field+".command_metric", "Commands require a writable profile parameter and a compatible discovered target metric.")
			}
			if targetKnown {
				commandDatatype = at(target, "datatype")
			}
		}
		row := php.NewObject()
		row.Set("conversion_mode", conversion.Values["conversion_mode"])
		row.Set("ingress_conversion", conversion.Values["ingress_conversion"])
		row.Set("parameter_uuid", at(parameter, "uuid"))
		row.Set("metric", at(metric, "name"))
		row.Set("datatype", datatype)
		row.Set("command_metric", command)
		row.Set("command_datatype", commandDatatype)
		mappings = append(mappings, row)
	}
	for _, key := range parameters.keys {
		parameter := parameters.items[key]
		uuid := phpStringOf(at(parameter, "uuid"))
		if !truthy(at(parameter, "reports_state")) || at(parameter, "kind") == php.Value("derived") || used[uuid] {
			continue
		}
		// An adapter announces only the fields its decoder has seen, so a reading this
		// source has not reported yet stays unmapped until the configuration is upgraded.
		if installation != nil {
			if _, reported := metrics.get(at(parameter, "key")); !reported {
				continue
			}
		}
		errors.set("mappings."+uuid, "Map "+phpStringOf(at(parameter, "label"))+" to one of this source's metrics before activation.")
	}
	if len(errors.fields) > 0 {
		return nil, errors.refusal()
	}

	compiled := php.NewObject()
	if installation != nil {
		physical, err := db.Select[struct {
			SparkplugDeviceID string
			GatewayID         *int64
			AdapterUUID       string
		}](ctx, `select c.sparkplug_device_id, a.sparkplug_gateway_id as gateway_id, a.uuid::text as adapter_uuid
			from public.device_adapter_candidates c join public.device_adapters a on a.id = c.device_adapter_id where c.id = ?`, installation.CandidateID)
		if err != nil {
			return nil, err
		}
		if len(physical) == 0 {
			return nil, refuse(api.Message(http.StatusNotFound, fmt.Sprintf("No query results for model [%s] %d", adapterCandidateClass, installation.CandidateID)))
		}
		if physical[0].SparkplugDeviceID != candidate.SourceDeviceID || physical[0].GatewayID == nil || *physical[0].GatewayID != candidate.SparkplugGatewayID {
			return nil, refuse(api.Message(http.StatusUnprocessableEntity, "The selected source differs from the active hardware installation."))
		}
		binding := php.NewObject()
		binding.Set("installation_uuid", installation.UUID)
		binding.Set("adapter_uuid", physical[0].AdapterUUID)
		binding.Set("manufacturer_serial", installation.ManufacturerSerial)
		compiled.Set("adapter", binding)
	}
	compiled.Set("schema_version", "device-configuration.v2")
	compiled.Set("device_uuid", device.UUID)
	compiled.Set("organization_uuid", device.OrganizationUUID)
	compiled.Set("profile_artifact_uuid", artifact.UUID)
	compiled.Set("profile_hash", artifact.DefinitionHash)
	compiled.Set("profile_canonical_json", php.EncodeCanonical(definition))
	source := php.NewObject()
	source.Set("connection_uuid", candidate.ConnectionUUID)
	source.Set("candidate_uuid", candidate.UUID)
	source.Set("group_id", candidate.GroupID)
	source.Set("edge_node_id", candidate.EdgeNodeID)
	source.Set("device_id", candidate.SourceDeviceID)
	compiled.Set("source", source)
	compiled.Set("birth_revision", intOrNull(candidate.BirthRevision))
	compiled.Set("mappings", mappings)

	return compiled, nil
}

// keysOf is a decoded array's keys as PHP's foreach gives them, with its items.
func keysOf(value php.Value) ([]string, []php.Value) {
	switch array := value.(type) {
	case php.List:
		keys := make([]string, len(array))
		for i := range array {
			keys[i] = fmt.Sprint(i)
		}

		return keys, array
	case *php.Object:
		list := make([]php.Value, len(array.Keys))
		for i, key := range array.Keys {
			list[i] = array.Values[key]
		}

		return array.Keys, list
	}

	return nil, nil
}

// sameBirthRevision is `$candidate->birth_revision === ($draft['birth_revision'] ?? null)`.
func sameBirthRevision(candidate *int64, draft php.Value) bool {
	if candidate == nil {
		return draft == nil
	}
	whole, isInt := draft.(php.Int)

	return isInt && int64(whole) == *candidate
}

func intOrNull(value *int64) php.Value {
	if value == nil {
		return nil
	}

	return php.Int(*value)
}

// datatypeText is a metric's datatype for an in_array(..., true) against names.
func datatypeText(value php.Value) string {
	text, isText := value.(string)
	if !isText {
		return "\x00not text"
	}

	return text
}

// openInstallation is the device's installation that has not ended.
type installationRow struct {
	ID                 int64
	UUID               string
	CandidateID        int64
	ManufacturerSerial string
}

func openInstallation(ctx context.Context, device int64) (*installationRow, error) {
	found, err := db.Select[installationRow](ctx, `select id, uuid::text as uuid, device_adapter_candidate_id as candidate_id, manufacturer_serial
		from public.device_installations where device_id = ? and ended_at is null order by id limit 1`, device)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// acceptedDatatypes is DeviceConfigurationService::acceptedDatatypes: the Sparkplug
// datatypes that can feed a parameter type; a conversion lets floats feed integers.
func acceptedDatatypes(dataType string, converted bool) []string {
	integers := []string{"Int8", "Int16", "Int32", "Int64", "UInt8", "UInt16", "UInt32", "UInt64"}
	var allowed []string
	switch dataType {
	case "boolean":
		allowed = []string{"Boolean"}
	case "integer":
		allowed = integers
	case "number":
		allowed = append([]string{"Float", "Double"}, integers...)
	case "enum", "string":
		allowed = []string{"String", "Text", "UUID"}
	case "timestamp":
		allowed = []string{"DateTime"}
	case "bytes":
		allowed = []string{"Bytes"}
	}
	if converted && dataType == "integer" {
		return append(append([]string{}, allowed...), "Float", "Double")
	}

	return allowed
}

// ingressEligible is IngressConversion::eligible.
func ingressEligible(parameter php.Value) bool {
	kind := at(parameter, "kind")
	dataType := at(parameter, "data_type")
	reports, set := objectHas(parameter, "reports_state")
	accepts, _ := objectHas(parameter, "accepts_command")

	return (kind == php.Value("measurement") || kind == php.Value("counter")) &&
		(dataType == php.Value("number") || dataType == php.Value("integer")) &&
		(!set || reports == nil || truthy(reports)) && !truthy(accepts)
}

// objectHas is `$array[$key] ?? ...`: the value, and whether it is set and not null.
func objectHas(value php.Value, key string) (php.Value, bool) {
	found := at(value, key)

	return found, found != nil
}

// resolveIngressConversion is IngressConversion::resolve: a mapping's conversion mode
// and the conversion it settles on, refused at once as PHP throws.
func resolveIngressConversion(parameter, mapping php.Value, field string) (*php.Object, error) {
	mode := at(mapping, "conversion_mode")
	if mode == nil {
		mode = "profile"
	}
	if mode != php.Value("profile") && mode != php.Value("custom") && mode != php.Value("none") {
		return nil, invalidValue(field+".conversion_mode", "Choose profile, custom, or none.")
	}
	sent := at(mapping, "ingress_conversion")
	if mode != php.Value("custom") && sent != nil {
		return nil, invalidValue(field, "Only a custom conversion can supply settings.")
	}
	if mode == php.Value("custom") && sent == nil {
		return nil, invalidValue(field, "Custom conversion settings are required.")
	}
	var conversion php.Value
	switch mode {
	case php.Value("profile"):
		conversion = at(parameter, "ingress_conversion")
	case php.Value("custom"):
		conversion = sent
	}
	checked, err := validateIngressConversion(parameter, conversion, field+".ingress_conversion")
	if err != nil {
		return nil, err
	}
	resolved := php.NewObject()
	resolved.Set("conversion_mode", mode)
	resolved.Set("ingress_conversion", checked)

	return resolved, nil
}

// validateIngressConversion is IngressConversion::validate.
func validateIngressConversion(parameter, conversion php.Value, field string) (php.Value, error) {
	if conversion == nil {
		return nil, nil
	}
	if !ingressEligible(parameter) {
		return nil, invalidValue(field, "Incoming conversion requires a read-only numeric measurement or counter.")
	}
	if !conversionKeysOnly(conversion) {
		return nil, invalidValue(field, "Use source_unit, multiplier, and offset for an incoming conversion.")
	}
	for _, key := range []string{"multiplier", "offset"} {
		if !finiteNumber(at(conversion, key)) {
			return nil, invalidValue(field, "Multiplier and offset must be finite numbers.")
		}
	}
	multiplier := conversionNumber(at(conversion, "multiplier"))
	if multiplier == 0 {
		return nil, invalidValue(field, "The multiplier must not be zero.")
	}
	monotonic := at(at(parameter, "counter_config"), "monotonic")
	if monotonic == nil {
		monotonic = at(at(parameter, "counter"), "monotonic")
	}
	if truthy(monotonic) && multiplier < 0 {
		return nil, invalidValue(field, "A monotonic counter requires a positive multiplier.")
	}
	unit := at(conversion, "source_unit")
	if unit != nil {
		text, isText := unit.(string)
		if !isText || utf8.RuneCountInString(text) > 255 {
			return nil, invalidValue(field, "The incoming unit must be text of at most 255 characters.")
		}
	}
	checked := php.NewObject()
	checked.Set("source_unit", unit)
	checked.Set("multiplier", at(conversion, "multiplier"))
	checked.Set("offset", at(conversion, "offset"))

	return checked, nil
}

// conversionKeysOnly is `is_array($conversion) && ! array_diff(array_keys($conversion),
// [...])`: an array, every key one of the three names (a list's 0, 1... are not).
func conversionKeysOnly(conversion php.Value) bool {
	switch value := conversion.(type) {
	case php.List:
		return len(value) == 0
	case *php.Object:
		for _, key := range value.Keys {
			if key != "source_unit" && key != "multiplier" && key != "offset" {
				return false
			}
		}

		return true
	}

	return false
}

func finiteNumber(value php.Value) bool {
	switch number := value.(type) {
	case php.Int:
		return true
	case php.Float:
		return !math.IsInf(float64(number), 0) && !math.IsNaN(float64(number))
	}

	return false
}

func conversionNumber(value php.Value) float64 {
	switch number := value.(type) {
	case php.Int:
		return float64(number)
	case php.Float:
		return float64(number)
	}

	return 0
}
