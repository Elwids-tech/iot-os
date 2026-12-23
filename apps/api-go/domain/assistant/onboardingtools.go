package assistant

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/adapters"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// The device onboarding assistant's tools (OnboardingTools, spec 020, spec 038 US5).
// Every action checks the reply, the conversation and the person's permissions again.
// Nothing here saves a data source, enters a credential, deploys or activates: changes
// are proposals a person applies, and Fetch now only reads the vendor's API.

const (
	onboardingToolName = "OnboardingTools"
	// longestArguments is how large arguments_json may be.
	longestArguments = 128000
	// assistantBrowses is how many OPC UA calls a minute a connection takes from the
	// assistant (`adapters.opcua.browse_per_minute`'s default).
	assistantBrowses = 60

	adapterMissing = "Nothing with that uuid exists here. Use uuids exactly as find returned them: adapter_uuid for an existing adapter (mode reuse), artifact_uuid of a published profile (mode create)."
	nameConnection = "Name the connection with connection_uuid; opcua_browse {} lists them."
)

//go:embed onboarding_tools.txt
var onboardingToolDescription string

func onboardingTool(a *workspaceReply) tool {
	return tool{
		Name: onboardingToolName, Description: onboardingToolDescription,
		Properties: object(
			"action", object("enum", php.List{"find", "ask_questions", "recommend_path", "propose_adapter", "status", "samples", "fetch_now", "test_decoder", "propose_change", "repropose", "next_step", "read_source", "offer_firmware", "opcua_browse", "opcua_read", "propose_point_map"}, "type", "string"),
			"arguments_json", object("description", "A JSON object with the action arguments. Use {} when there are none.", "type", "string"),
		),
		Required: php.List{"action", "arguments_json"},
		Handle: func(ctx context.Context, arguments php.Value) (string, error) {
			result, refusal := a.onboardingAction(ctx, arguments)
			if refusal == nil {
				encoded := php.EncodeFlags(result, true, false)
				if len(encoded) > maxContextCharacters {
					return `{"error":"The result is too large. Ask for fewer samples or a smaller page."}`, nil
				}

				return encoded, nil
			}
			reason := refusal.Reason
			if reason == nil && strings.HasPrefix(refusal.cause, "No query results for model") {
				reason = adapterMissing
			}

			return php.EncodeFlags(object("error", "The onboarding action did not complete.", "reason", reason, "details", orList(refusal.Details)), false, false), nil
		},
	}
}

// missing is a ModelNotFoundException.
func missing(class string) *toolRefusal {
	return toolFailed(errors.New("No query results for model [" + class + "]."))
}

const artifactClass = `App\Domain\DeviceProfiles\Models\DeviceProfileArtifact`

// onboarding is one tool call: the conversation as it was when the call began, and its
// data source.
type onboarding struct {
	*workspaceReply
	c  *conversation
	in *access.Context
}

// onboardingAction is OnboardingTools::handle.
func (a *workspaceReply) onboardingAction(ctx context.Context, arguments php.Value) (php.Value, *toolRefusal) {
	ctx, c, refusal := a.tooled(ctx)
	if refusal != nil {
		return nil, refusal
	}
	if c.Scope != "onboarding" {
		return nil, refusedAs("")
	}
	action, fields, refusal := toolArguments(arguments, longestArguments)
	if refusal != nil {
		return nil, refusal
	}
	o := &onboarding{workspaceReply: a, c: c, in: access.In(ctx)}
	switch action {
	case "find":
		return o.find(ctx, fields)
	case "ask_questions":
		return a.ask(ctx, c, fields)
	case "recommend_path":
		return o.recommend(ctx, fields)
	case "propose_adapter":
		return o.proposeAdapter(ctx, fields)
	case "status":
		return o.status(ctx)
	case "samples":
		limit := int64(5)
		if given := fields.Values["limit"]; given != nil {
			limit = rules.Whole(given)
		}

		return o.samples(ctx, limit)
	case "fetch_now":
		return o.fetch(ctx)
	case "test_decoder":
		return o.test(ctx, fields)
	case "propose_change":
		return o.proposeChange(ctx, fields)
	case "repropose":
		uuid := fields.Values["proposal_uuid"]
		if uuid == nil {
			uuid = fields.Values["uuid"]
		}

		return o.repropose(ctx, rules.String(uuid))
	case "next_step":
		return o.nextStep(ctx, fields)
	case "read_source":
		return o.selectedSource(ctx, rules.String(fields.Values["source_id"]))
	case "offer_firmware":
		return a.offerFirmware(ctx, c, fields)
	case "opcua_browse":
		return o.browse(ctx, fields)
	case "opcua_read":
		return o.read(ctx, fields)
	case "propose_point_map":
		return o.proposePointMap(ctx, fields)
	}

	return nil, toolFailed(errors.New("Unhandled match case"))
}

/* ------------------------------------------------------------------ OPC UA */

// connection is the OPC UA connection to browse: the one named, or the bound OPC UA data
// source's. Browsing is held to the same rate as a person's.
func (o *onboarding) connection(ctx context.Context, named php.Value) (*adapters.Server, *toolRefusal) {
	if !rules.Truthy(named) {
		bound, err := boundAdapter(ctx, o.c)
		if err != nil {
			return nil, toolFailed(err)
		}
		if bound != nil && lookup(bound.Source, "type") == "opcua" {
			named = lookup(bound.Source, "connection_uuid")
		}
	}
	if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
		return nil, refusedWith(refused)
	}
	if !rules.Truthy(named) {
		return nil, nil
	}
	uuid := rules.String(named)
	if !api.IsUUID(uuid) {
		return nil, refusedAs("connection_uuid must be a uuid from the list of connections.")
	}
	server, err := adapters.ServerByUUID(ctx, o.c.OrganizationID, uuid)
	if err != nil {
		return nil, toolFailed(err)
	}
	if server == nil {
		return nil, missing(`App\Domain\DeviceAdapters\Models\AdapterConnection`)
	}
	refused, _, err := api.Attempt(ctx, "opcua-assistant:"+server.UUID, api.PerMinute(assistantBrowses, "connection", nil))
	if err != nil {
		return nil, toolFailed(err)
	}
	if refused {
		return nil, refusedAs("The server is being browsed too often. Wait a minute, then browse less widely: search instead of opening every folder.")
	}

	return server, nil
}

// answerOf is a service's answer: its value, its refusal, or a failure.
func answerOf(value php.Value, refused *web.Response, err error) (php.Value, *toolRefusal) {
	switch {
	case err != nil:
		return nil, refusalOf(err)
	case refused != nil:
		return nil, refusedWith(refused)
	}

	return value, nil
}

func (o *onboarding) browse(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	sent, refusal := checked(fields, [][2]string{{"connection_uuid", "nullable|string"}, {"parent", "nullable|string|max:4200"}, {"cursor", "nullable|string|max:4096"}, {"search", "nullable|string|min:1|max:120"}})
	if refusal != nil {
		return nil, refusal
	}
	server, refusal := o.connection(ctx, sent.Values["connection_uuid"])
	if refusal != nil {
		return nil, refusal
	}
	if server == nil {
		saved, err := adapters.Servers(ctx, o.c.OrganizationID, 0)
		if err != nil {
			return nil, toolFailed(err)
		}
		list := php.List{}
		for _, one := range saved {
			list = append(list, object("uuid", one.UUID, "name", one.Name, "endpoint_url", one.EndpointURL, "state", one.State, "certificate_to_review", one.CertificateToReview))
		}
		note := "Browse one with connection_uuid."
		if len(list) == 0 {
			note = "No connection is saved. The person creates one on a new data source: Source, then OPC UA server. Certificates and passwords are entered there, never in the chat."
		}

		return object("connections", list, "note", note), nil
	}
	parent, refused := adapters.NodeAddress(sent.Values["parent"])
	if refused != nil {
		return nil, refusedWith(refused)
	}
	var found php.Value
	if text, _ := sent.Values["search"].(string); filled(text) {
		found, refusal = answerOf(server.Search(ctx, parent, text))
	} else {
		found, refusal = answerOf(server.Browse(ctx, parent, sent.Values["cursor"]))
	}
	if refusal != nil {
		return nil, refusal
	}

	return trimmedAnswer(server, found), nil
}

func (o *onboarding) read(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	sent, refusal := checked(fields, [][2]string{{"connection_uuid", "nullable|string"}, {"nodes", "required|array|min:1|max:50"}, {"nodes.*", "required|string|max:4200"}})
	if refusal != nil {
		return nil, refusal
	}
	server, refusal := o.connection(ctx, sent.Values["connection_uuid"])
	if refusal != nil {
		return nil, refusal
	}
	if server == nil {
		return nil, refusedAs(nameConnection)
	}
	nodes := php.List{}
	for _, node := range values(sent.Values["nodes"]) {
		address, refused := adapters.NodeAddress(node)
		if refused != nil {
			return nil, refusedWith(refused)
		}
		nodes = append(nodes, address)
	}
	found, refusal := answerOf(server.Read(ctx, nodes))
	if refusal != nil {
		return nil, refusal
	}

	return trimmedAnswer(server, found), nil
}

// trimmedAnswer is an answer of an OPC UA server cut to fit the context, saying so.
func trimmedAnswer(server *adapters.Server, found php.Value) php.Value {
	result := object("connection", object("uuid", server.UUID, "name", server.Name))
	if inside, isArray := php.ObjectOf(found); isArray {
		merge(result, inside)
	}
	for _, name := range []string{"items", "matches", "points", "results"} {
		for {
			list, isArray := php.ObjectOf(result.Values[name])
			if !isArray || len(list.Keys) < 2 || len(php.EncodeFlags(result, true, false)) <= maxContextCharacters-2000 {
				break
			}
			result.Set(name, values(list)[:len(list.Keys)/2])
			result.Set("truncated", true)
		}
	}
	if rules.Truthy(result.Values["truncated"]) {
		result.Set("note", "Only part of the answer fits. Search for what you need, or browse one folder deeper.")
	}

	return result
}

func reviewEvidence(evidence php.Value, note string) php.Value {
	if list, _ := evidence.(php.List); len(list) > 0 {
		return list
	}

	return php.List{object("origin", "suggested", "note", note)}
}

// proposePointMap proposes a point map: a change to the bound OPC UA data source, or a
// new data source for a published device type, checked as a saved one is.
func (o *onboarding) proposePointMap(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	fields = clone(fields)
	fields.Set("evidence", proposalEvidence(fields.Values["evidence"]))
	sent, refusal := checked(fields, [][2]string{{"summary", "required|string|max:1000"}, {"point_map", "required|array"}, {"connection_uuid", "nullable|string"}, {"mode", "nullable|in:change,create"},
		{"name", "required_if:mode,create|nullable|string|max:255"}, {"artifact_uuid", "required_if:mode,create|nullable|uuid"}, {"evidence", "present|array|max:20"}})
	if refusal != nil {
		return nil, refusal
	}
	server, refusal := o.connection(ctx, sent.Values["connection_uuid"])
	if refusal != nil {
		return nil, refusal
	}
	if server == nil {
		return nil, refusedAs(nameConnection)
	}
	bound, err := boundAdapter(ctx, o.c)
	if err != nil {
		return nil, toolFailed(err)
	}
	evidence := reviewEvidence(sent.Values["evidence"], "Review the points against the server before deploying.")
	var content []any
	if sent.Values["mode"] != "create" && bound != nil && lookup(bound.Source, "type") == "opcua" {
		if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
			return nil, refusedWith(refused)
		}
		if bound.Live && lookup(bound.Source, "connection_uuid") != server.UUID {
			return nil, refusedAs(bound.Name + " is live and reads through another connection. Propose mode create for a data source on this one.")
		}
		source, refusal := answerOf(adapters.PointMapSource(ctx, o.c.OrganizationID, server.UUID, sent.Values["point_map"], bound.Artifact, bound.ID))
		if refusal != nil {
			return nil, refusal
		}
		content = []any{"kind", "change", "device_adapter_id", php.Int(bound.ID), "draft_revision", php.Int(bound.DraftRevision), "source", source,
			"summary", sent.Values["summary"], "evidence", evidence}
	} else {
		if !filled(rules.String(sent.Values["name"])) || !filled(rules.String(sent.Values["artifact_uuid"])) {
			return nil, refusedAs("A new data source needs a name and the artifact_uuid of a published device type (find profiles). Each data source collects one device type.")
		}
		artifact, refusal := o.published(ctx, sent.Values["artifact_uuid"], true)
		if refusal != nil {
			return nil, refusal
		}
		source, refusal := answerOf(adapters.PointMapSource(ctx, o.c.OrganizationID, server.UUID, sent.Values["point_map"], artifact, 0))
		if refusal != nil {
			return nil, refusal
		}
		content = []any{"kind", "create", "name", sent.Values["name"], "artifact_uuid", artifact.UUID, "source", source, "summary", sent.Values["summary"], "evidence", evidence}
	}
	view, refusal := o.propose(ctx, content)
	if refusal != nil {
		return nil, refusal
	}
	view.Set("points", php.Int(adapters.PointCount(sent.Values["point_map"])))
	view.Set("note", "Shown to the person for review. Applying it saves a draft; the review check against the server, deployment and activation stay with them.")

	return view, nil
}

/* ------------------------------------------------------------- what exists */

// adapter is the conversation's data source, which the action needs.
func (o *onboarding) adapter(ctx context.Context) (*adapters.Source, *toolRefusal) {
	adapter, err := boundAdapter(ctx, o.c)
	if err != nil {
		return nil, toolFailed(err)
	}
	if adapter == nil {
		return nil, refusedAs("No adapter is chosen yet. Propose reusing or creating one first.")
	}

	return adapter, nil
}

// published is one of the organization's published device type revisions.
func (o *onboarding) published(ctx context.Context, uuid php.Value, current bool) (*adapters.Published, *toolRefusal) {
	artifact, err := adapters.PublishedByUUID(ctx, o.c.OrganizationID, rules.String(uuid))
	if err != nil {
		return nil, toolFailed(err)
	}
	if artifact == nil {
		return nil, missing(artifactClass)
	}
	if refused := artifact.Archived(); current && refused != nil {
		return nil, refusedWith(refused)
	}

	return artifact, nil
}

// propose makes a proposal for the person to review and gives its view.
func (o *onboarding) propose(ctx context.Context, content []any) (*php.Object, *toolRefusal) {
	made, err := createAdapterProposal(ctx, o.c.ID, &o.c.SubjectID, &o.run.ID, o.c.OrganizationID, o.c.UserID, content)
	if err != nil {
		return nil, refusalOf(err)
	}

	return o.proposed(ctx, made)
}

func (o *onboarding) proposed(ctx context.Context, made *adapterProposalRow) (*php.Object, *toolRefusal) {
	view, err := adapterProposalView(ctx, made)
	if err != nil {
		return nil, toolFailed(err)
	}

	return view, nil
}

// searchWords are the words of a search: models search with several, any may match and
// more matches rank higher.
func searchWords(query string) []string {
	var words []string
	for _, word := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }) {
		if utf8.RuneCountInString(word) >= 3 && !slices.Contains(words, word) && len(words) < 12 {
			words = append(words, word)
		}
	}

	return words
}

func wordsIn(name string, words []string) int {
	name, count := strings.ToLower(name), 0
	for _, word := range words {
		if strings.Contains(name, word) {
			count++
		}
	}

	return count
}

func (o *onboarding) find(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	sent, refusal := checked(fields, [][2]string{{"kind", "required|in:adapters,profiles"}, {"query", "nullable|string|max:200"}})
	if refusal != nil {
		return nil, refusal
	}
	words := searchWords(rules.String(sent.Values["query"]))
	if sent.Values["kind"] == "adapters" {
		found, err := adapters.FindSources(ctx, o.c.OrganizationID, words)
		if err != nil {
			return nil, toolFailed(err)
		}
		sort.SliceStable(found, func(i, j int) bool { return wordsIn(found[i].Name, words) > wordsIn(found[j].Name, words) })
		list := php.List{}
		for _, one := range found[:min(len(found), 20)] {
			source := decoded(one.Source)
			list = append(list, object("uuid", one.UUID, "name", one.Name, "source_type", lookup(source, "type"), "source", endpointOf(source), "profile", one.ProfileName,
				"profile_uuid", one.ProfileUUID, "status", one.Status, "live", one.Live, "devices", one.Devices))
		}

		return object("adapters", list), nil
	}
	all, err := adapters.FindPublished(ctx, o.c.OrganizationID, words)
	if err != nil {
		return nil, toolFailed(err)
	}
	seen := map[int64]bool{}
	var found []adapters.FoundType
	for _, one := range all {
		if !seen[one.ProfileID] {
			seen[one.ProfileID] = true
			found = append(found, one)
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return wordsIn(found[i].Name, words) > wordsIn(found[j].Name, words) })
	list := php.List{}
	for _, one := range found[:min(len(found), 20)] {
		list = append(list, object("uuid", one.UUID, "artifact_uuid", one.ArtifactUUID, "name", one.Name, "revision", one.Revision,
			"parameters", reportedParameters(decoded(&one.Definition), 60, false)))
	}

	return object("profiles", list, "note", "Only published profiles are listed. To create an adapter for one, call propose_adapter with mode create and its artifact_uuid. Reuse an adapter only when its profile_uuid is this profile's uuid and its source matches the devices' source."), nil
}

func (o *onboarding) status(ctx context.Context) (php.Value, *toolRefusal) {
	adapter, refusal := o.adapter(ctx)
	if refusal != nil {
		return nil, refusal
	}
	current, err := adapter.Revision(ctx)
	if err != nil {
		return nil, toolFailed(err)
	}
	kind := lookup(adapter.Source, "type")
	saved := php.List{}
	if kind != "platform" && kind != "webhook" {
		if saved, err = adapter.SavedCredentials(ctx); err != nil {
			return nil, toolFailed(err)
		}
	}
	summary, err := adapter.Summary(ctx)
	if err != nil {
		return nil, toolFailed(err)
	}
	counts, err := adapter.Counts(ctx)
	if err != nil {
		return nil, toolFailed(err)
	}
	pending, err := pendingProposals(ctx, o.c, adapter)
	if err != nil {
		return nil, toolFailed(err)
	}
	seen, err := adapter.Discovered(ctx, 20)
	if err != nil {
		return nil, toolFailed(err)
	}
	var revision, tested php.Value
	if current != nil {
		revision = php.Int(current.Revision)
		if rules.Truthy(current.TestResult) {
			failures := php.List{}
			for _, result := range values(lookup(current.TestResult, "results")) {
				if failure := lookup(result, "error"); rules.Truthy(failure) && len(failures) < 5 {
					failures = append(failures, failure)
				}
			}
			valid := lookup(current.TestResult, "valid")
			if valid == nil {
				valid = false
			}
			tested = object("valid", valid, "tested_at", api.TimeOrNull(current.TestedAt), "errors", failures)
		}
	}
	discovered := php.List{}
	for _, one := range seen {
		discovered = append(discovered, object("source_device_id", one.SourceDeviceID, "status", one.Status, "last_seen_at", stampOrNull(one.LastSeenAt)))
	}
	out := object("adapter", object("uuid", adapter.UUID, "name", adapter.Name, "draft_revision", adapter.DraftRevision, "revision", revision, "status", adapter.Status,
		"source_type", kind, "fixtures", len(adapter.Fixtures), "fixture_limit", maxFixtures, "samples_saved", savedSamples(adapter.Fixtures, 160), "credentials_saved", saved))
	merge(out, summary)
	merge(out, object("counts", counts, "last_test", tested, "pending_proposals", pending, "discovered", discovered))

	return out, nil
}

func (o *onboarding) samples(ctx context.Context, limit int64) (php.Value, *toolRefusal) {
	adapter, refusal := o.adapter(ctx)
	if refusal != nil {
		return nil, refusal
	}
	kept, err := adapter.Samples(ctx, int(max(1, min(limit, 10))), false)
	if err != nil {
		return nil, toolFailed(err)
	}
	samples := php.List{}
	for _, one := range kept {
		input, refusal := excerptOf(decoded(one.Input))
		if refusal != nil {
			return nil, refusal
		}
		samples = append(samples, object("uuid", one.UUID, "kind", one.Kind, "received_at", api.TimeOrNull(one.ReceivedAt), "error", one.Error, "input", input))
	}
	seen, err := adapter.Discovered(ctx, 5)
	if err != nil {
		return nil, toolFailed(err)
	}
	previews := php.List{}
	for _, one := range seen {
		previews = append(previews, object("source_device_id", one.SourceDeviceID, "preview", decoded(one.Preview)))
	}

	return object("samples", samples, "previews", previews, "fixtures", firstOf(adapter.Fixtures, 3)), nil
}

// excerptOf is a sample with the start of its payload as text. A payload that is not
// text cannot be written in the answer, as in PHP.
func excerptOf(input php.Value) (php.Value, *toolRefusal) {
	fields, isArray := php.ObjectOf(input)
	if !isArray || len(fields.Keys) == 0 {
		return nil, nil
	}
	content, err := base64.StdEncoding.DecodeString(rules.String(fields.Values["payload_base64"]))
	if err != nil {
		if content, err = base64.RawStdEncoding.DecodeString(rules.String(fields.Values["payload_base64"])); err != nil {
			content = nil
		}
	}
	text := runes(string(content), 4096)
	if !utf8.ValidString(text) {
		return nil, toolFailed(errors.New("Malformed UTF-8 characters, possibly incorrectly encoded"))
	}
	shown := clone(fields)
	shown.Delete("payload_base64")
	shown.Set("payload_text", text)
	var truncated php.Value = true
	if len(content) <= 4096 {
		if truncated = fields.Values["truncated"]; truncated == nil {
			truncated = false
		}
		truncated = rules.Truthy(truncated)
	}
	shown.Set("truncated", truncated)

	return shown, nil
}

func (o *onboarding) selectedSource(ctx context.Context, id string) (php.Value, *toolRefusal) {
	if !api.IsUUID(id) {
		return nil, toolFailed(errors.New("the source's id is not a UUID"))
	}
	found, err := sourceByID(ctx, o.c.ID, id)
	if err != nil {
		return nil, toolFailed(err)
	}
	if found == nil {
		return nil, missing(sourceClass)
	}
	if !o.chose(found.ID) {
		return nil, refusedAs("Select this source in the current message.")
	}
	text := "Inspect the selected image or PDF attachment supplied with this turn."
	if found.readable() {
		if text, err = found.text(ctx, 16000); err != nil {
			return nil, toolFailed(err)
		}
	}
	view := found.view()
	view.Set("text", text)

	return view, nil
}

/* ------------------------------------------------------- showing the person */

func (o *onboarding) recommend(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	sent, refusal := checked(fields, [][2]string{{"path", "required|in:direct,gateway,adapter"}, {"source_type", "nullable|required_if:path,adapter|in:platform,vendor,webhook,poll"}, {"reason", "required|string|max:600"}})
	if refusal != nil {
		return nil, refusal
	}
	if err := remembers(ctx, o.c, "path", sent.Values["path"], "source_type", sent.Values["source_type"]); err != nil {
		return nil, toolFailed(err)
	}
	if err := emit(ctx, o.c.ID, &o.run.ID, "onboarding_path", sent); err != nil {
		return nil, toolFailed(err)
	}
	out := object("shown", true)
	merge(out, sent)
	next := "The person continues in the Add device form; nothing else is needed from you."
	if sent.Values["path"] == "adapter" {
		next = "Find or propose the adapter."
	}
	out.Set("next", next)

	return out, nil
}

func (o *onboarding) nextStep(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	adapter, refusal := o.adapter(ctx)
	if refusal != nil {
		return nil, refusal
	}
	step, refusal := checked(fields, [][2]string{{"step", "required|in:credentials,secret,test,deploy,activate,cursor"}, {"message", "required|string|max:300"}})
	if refusal != nil {
		return nil, refusal
	}
	step.Set("adapter_uuid", adapter.UUID)
	step.Set("at", iso(ctx))
	if err := remembers(ctx, o.c, "next_step", step); err != nil {
		return nil, toolFailed(err)
	}
	if err := emit(ctx, o.c.ID, &o.run.ID, "next_step", step); err != nil {
		return nil, toolFailed(err)
	}

	return object("shown", true, "note", "The person sees a button that opens that step. Do not claim it is done until status says so."), nil
}

/* ------------------------------------------------------ trying and proposing */

func (o *onboarding) proposeAdapter(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	fields = clone(fields)
	fields.Set("evidence", proposalEvidence(fields.Values["evidence"]))
	sent, refusal := checked(fields, [][2]string{{"mode", "required|in:reuse,create"}, {"summary", "required|string|max:1000"}, {"adapter_uuid", "required_if:mode,reuse|nullable|uuid"}, {"name", "required_if:mode,create|nullable|string|max:255"},
		{"artifact_uuid", "required|uuid"}, {"source", "required|array"}, {"fixtures", "sometimes|array|max:10"}, {"code", "nullable|string|max:64000"}, {"evidence", "sometimes|array|max:20"}})
	if refusal != nil {
		return nil, refusal
	}
	artifact, refusal := o.published(ctx, sent.Values["artifact_uuid"], true)
	if refusal != nil {
		return nil, refusal
	}
	evidence := orList(sent.Values["evidence"])
	var content []any
	if sent.Values["mode"] == "reuse" {
		adapter, err := adapters.SourceByUUID(ctx, o.c.OrganizationID, rules.String(sent.Values["adapter_uuid"]))
		if err != nil {
			return nil, toolFailed(err)
		}
		if adapter == nil {
			return nil, missing(deviceAdapterClass)
		}
		if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
			return nil, refusedWith(refused)
		}
		if mismatch := reuseMismatch(adapter, artifact, sent.Values["source"]); mismatch != "" {
			return nil, refusedAs("Do not reuse " + adapter.Name + ": " + mismatch + " Propose mode create with a new adapter for these devices instead.")
		}
		content = []any{"kind", "reuse", "device_adapter_id", php.Int(adapter.ID), "name", adapter.Name, "summary", sent.Values["summary"], "evidence", evidence}
	} else {
		code, hasCode := sent.Values["code"].(string)
		if hasCode {
			if refusal := o.testedCode(ctx, code); refusal != nil {
				return nil, refusal
			}
		}
		var fixtures php.List
		if given := sent.Values["fixtures"]; given != nil {
			if fixtures, refusal = proposedFixtures(given); refusal != nil {
				return nil, refusal
			}
		} else if hasCode {
			if fixtures, refusal = o.tested(ctx, nil, artifact); refusal != nil {
				return nil, refusal
			}
		}
		source, refused := adapters.NormalizeSource(ctx, sent.Values["source"])
		if refused != nil {
			return nil, refusedWith(refused)
		}
		content = []any{"kind", "create", "name", sent.Values["name"], "artifact_uuid", artifact.UUID, "source", source, "code", sent.Values["code"],
			"fixtures", orNull(fixtures), "summary", sent.Values["summary"], "evidence", evidence}
	}
	view, refusal := o.propose(ctx, content)
	if refusal != nil {
		return nil, refusal
	}
	view.Set("note", "Shown to the person for review. Nothing is created until they apply it.")

	return view, nil
}

// orNull is `$list ?: null`.
func orNull(list php.List) php.Value {
	if len(list) == 0 {
		return nil
	}

	return list
}

// proposedFixtures is OnboardingProposals::fixtures: samples the assistant proposes, held
// to the rules of a save.
func proposedFixtures(given php.Value) (php.List, *toolRefusal) {
	if _, refusal := checked(object("fixtures", given), [][2]string{{"fixtures", "array|max:10"}, {"fixtures.*.topic", "nullable|string|max:255"}, {"fixtures.*.payload", "nullable"},
		{"fixtures.*.payload_base64", "nullable|string|max:1398104"}, {"fixtures.*.expect_error", "sometimes|boolean"}, {"fixtures.*.expected", "sometimes|array"}, {"fixtures.*.source", "sometimes|in:mqtt,webhook,poll"},
		{"fixtures.*.received_at", "sometimes|nullable|date"}, {"fixtures.*.http", "sometimes|nullable|array"}, {"fixtures.*.poll", "sometimes|nullable|array"}}); refusal != nil {
		return nil, refusal
	}
	fixtures := values(given)
	for _, fixture := range fixtures {
		fields, isArray := php.ObjectOf(fixture)
		if !isArray {
			return nil, toolFailed(errors.New("a fixture is not an array"))
		}
		if _, has := fields.Get("payload"); !has && !filled(rules.String(fields.Values["payload_base64"])) {
			return nil, refusedAs("Each fixture requires a payload.")
		}
	}

	return fixtures, nil
}

func (o *onboarding) fetch(ctx context.Context) (php.Value, *toolRefusal) {
	adapter, refusal := o.adapter(ctx)
	if refusal != nil {
		return nil, refusal
	}
	if refused := access.Authorize(ctx, authorization.DeviceConnections); refused != nil {
		return nil, refusedWith(refused)
	}
	fetched, refused, err := adapter.Fetch(ctx)
	if err != nil {
		return nil, refusalOf(err)
	}
	if refused != nil {
		return nil, refusedWith(refused)
	}
	or := func(key string, otherwise php.Value) php.Value {
		if value := fetched.Values[key]; value != nil {
			return value
		}

		return otherwise
	}
	summary := object("adapter_uuid", adapter.UUID, "status", or("status", nil), "record_count", or("record_count", php.Int(0)), "next_cursor", or("next_cursor", nil), "error", or("error", nil), "at", iso(ctx))
	if err := remembers(ctx, o.c, "last_fetch", summary); err != nil {
		return nil, toolFailed(err)
	}
	if err := emit(ctx, o.c.ID, &o.run.ID, "fetch_now", summary); err != nil {
		return nil, toolFailed(err)
	}

	return object("status", or("status", nil), "duration_ms", or("duration_ms", nil), "error", or("error", nil), "record_count", or("record_count", php.Int(0)),
		"records", firstOf(values(fetched.Values["records"]), 3), "next_cursor", or("next_cursor", nil), "more", or("more", false),
		"excerpt", runes(rules.String(fetched.Values["excerpt"]), 4096), "note", "Credentials are redacted. The stored cursor did not move. Use these records as fixtures in propose_change."), nil
}

func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))

	return hex.EncodeToString(sum[:])
}

// test runs a decoder against the data source's fixtures, its captured samples, or
// samples given with the call. Those are kept, so the next decoder proposal adds them.
func (o *onboarding) test(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	adapter, err := boundAdapter(ctx, o.c)
	if err != nil {
		return nil, toolFailed(err)
	}
	// Models put pasted samples under inputs as often as under fixtures.
	if inputs := fields.Values["inputs"]; isArray(inputs) {
		fields = clone(fields)
		if fields.Values["fixtures"] == nil {
			fields.Set("fixtures", inputs)
		}
		fields.Delete("inputs")
	}
	if code, isText := fields.Values["code"].(string); !isText || strings.Trim(code, " \t\n\r\x00\x0b") == "" {
		return nil, refusedAs("Pass the complete decoder to test as code (the whole decode function), with the samples it must decode as fixtures.")
	}
	sent, refusal := checked(fields, [][2]string{{"code", "required|string|max:64000"}, {"inputs", "nullable|in:fixtures,samples"}, {"fixtures", "nullable|array|min:1|max:10"}, {"artifact_uuid", "nullable|uuid"}})
	if refusal != nil {
		return nil, refusal
	}
	var artifact *adapters.Published
	if adapter != nil {
		artifact = adapter.Artifact
	} else if sent.Values["artifact_uuid"] != nil {
		if artifact, refusal = o.published(ctx, sent.Values["artifact_uuid"], false); refusal != nil {
			return nil, refusal
		}
	}
	if artifact == nil {
		return nil, refusedAs("No adapter is chosen yet. Pass the artifact_uuid of the published profile to test against.")
	}
	var fixtures php.List
	inline := sent.Values["fixtures"] != nil
	switch {
	case inline:
		if fixtures, refusal = proposedFixtures(sent.Values["fixtures"]); refusal != nil {
			return nil, refusal
		}
	case adapter == nil:
		return nil, refusedAs(`Pass the samples to test as fixtures, for example [{"topic": "meters/WM-1/telemetry", "payload": {...}}].`)
	case sent.Values["inputs"] == "samples":
		kept, err := adapter.Samples(ctx, 10, true)
		if err != nil {
			return nil, toolFailed(err)
		}
		for _, one := range kept {
			if input := decoded(one.Input); !rules.Truthy(lookup(input, "truncated")) {
				fixtures = append(fixtures, input)
			}
		}
	default:
		fixtures = adapter.Fixtures
	}
	if len(fixtures) == 0 {
		return nil, refusedAs(`There are no saved fixtures or captured samples yet. Pass the samples the person pasted as fixtures: [{"topic": "...", "payload": {...}}].`)
	}
	code := rules.String(sent.Values["code"])
	result, refusal := answerOf(adapters.RunDecoder(ctx, code, firstOf(fixtures, 10), artifact.DefinitionValue()))
	if refusal != nil {
		return nil, refusal
	}
	// A decoder is proposed only after this exact code passed a test (testedCode).
	if err := remembers(ctx, o.c, "tested_code", object("hash", hashOf(code), "valid", lookup(result, "valid") == true, "artifact_uuid", artifact.UUID)); err != nil {
		return nil, toolFailed(err)
	}
	if !inline {
		return result, nil
	}
	var bound php.Value
	if adapter != nil {
		bound = adapter.UUID
	}
	if err := remembers(ctx, o.c, "tested", object("adapter_uuid", bound, "artifact_uuid", artifact.UUID, "fixtures", fixtures, "at", iso(ctx))); err != nil {
		return nil, toolFailed(err)
	}
	out := php.NewObject()
	if answered, isArray := php.ObjectOf(result); isArray {
		merge(out, answered)
	}
	out.Set("note", "Your next decoder proposal (propose_change, or propose_adapter create with code) adds these samples as fixtures unless you pass other fixtures.")

	return out, nil
}

// remembered reads a key of the conversation's onboarding state as it is now.
func (o *onboarding) remembered(ctx context.Context, key string) (php.Value, *toolRefusal) {
	c, err := o.c.again(ctx)
	if err != nil || c == nil {
		return nil, toolFailed(cmpErr(err))
	}

	return lookup(decoded(c.OnboardingState), key), nil
}

// testedCode refuses a decoder that has not passed test_decoder in this conversation, so
// no card offers untested code.
func (o *onboarding) testedCode(ctx context.Context, code string) *toolRefusal {
	tested, refusal := o.remembered(ctx, "tested_code")
	if refusal != nil {
		return refusal
	}
	if !isArray(tested) || rules.String(lookup(tested, "hash")) != hashOf(code) {
		return refusedAs("Run test_decoder with this exact code and the samples it must decode first; propose it only after every sample passes. Never tell the person what a decoder returns before a test showed it.")
	}
	if !rules.Truthy(lookup(tested, "valid")) {
		return refusedAs("The last test of this code failed. Fix the code, test it again until every sample passes, then propose it.")
	}

	return nil
}

// tested are the samples last tested with the call for this data source or device type,
// without those it already keeps.
func (o *onboarding) tested(ctx context.Context, adapter *adapters.Source, artifact *adapters.Published) (php.List, *toolRefusal) {
	tested, refusal := o.remembered(ctx, "tested")
	if refusal != nil || !rules.Truthy(tested) {
		return nil, refusal
	}
	if bound := lookup(tested, "adapter_uuid"); bound != nil {
		if adapter == nil || bound != adapter.UUID {
			return nil, nil
		}
	} else if lookup(tested, "artifact_uuid") != artifact.UUID {
		return nil, nil
	}
	kept := map[string]bool{}
	if adapter != nil {
		for _, fixture := range adapter.Fixtures {
			kept[php.EncodeCanonical(fixture)] = true
		}
	}
	var fixtures php.List
	for _, fixture := range values(lookup(tested, "fixtures")) {
		if !kept[php.EncodeCanonical(fixture)] {
			fixtures = append(fixtures, fixture)
		}
	}

	return fixtures, nil
}

// repropose makes an outdated change again against the current draft, and retires the
// old card.
func (o *onboarding) repropose(ctx context.Context, uuid string) (php.Value, *toolRefusal) {
	if _, refusal := o.adapter(ctx); refusal != nil {
		return nil, refusal
	}
	if !api.IsUUID(uuid) {
		return nil, toolFailed(errors.New("the proposal's uuid is not a UUID"))
	}
	old, err := adapterProposalWhere(ctx, `conversation_id = ?::uuid and `+ofSubject+` and uuid = ?::uuid and status = 'pending' and kind = 'change' limit 1`, o.c.ID, o.c.SubjectID, uuid)
	if err != nil {
		return nil, toolFailed(err)
	}
	if old == nil {
		return nil, refusedAs("No pending change with that uuid in this conversation. Use a uuid from pending_proposals.")
	}
	made, err := renewAdapterProposal(ctx, old.ID, &o.run.ID)
	if err != nil {
		return nil, refusalOf(err)
	}
	view, refusal := o.proposed(ctx, made)
	if refusal != nil {
		return nil, refusal
	}
	view.Set("replaced", old.UUID)
	view.Set("note", "The outdated card is gone and this card replaces it, made against the current draft. Tell the person to review and apply the new card. If the draft changed the decoder in between, this card puts the proposed decoder back: say so.")

	return view, nil
}

func (o *onboarding) proposeChange(ctx context.Context, fields *php.Object) (php.Value, *toolRefusal) {
	adapter, refusal := o.adapter(ctx)
	if refusal != nil {
		return nil, refusal
	}
	fields = clone(fields)
	fields.Set("evidence", proposalEvidence(fields.Values["evidence"]))
	sent, refusal := checked(fields, [][2]string{{"summary", "required|string|max:1000"}, {"code", "nullable|string|max:64000"}, {"source", "nullable|array"}, {"fixtures", "nullable|array|max:10"},
		{"remove_fixtures", "nullable|array|max:10"}, {"remove_fixtures.*", "integer|min:1"}, {"evidence", "present|array"}})
	if refusal != nil {
		return nil, refusal
	}
	given := func(key string) bool { return sent.Values[key] != nil }
	if !given("code") && !given("source") && !given("fixtures") && !given("remove_fixtures") {
		return nil, refusedAs("Propose a decoder, source settings or fixtures.")
	}
	if given("code") {
		if refusal := o.testedCode(ctx, rules.String(sent.Values["code"])); refusal != nil {
			return nil, refusal
		}
	}
	var removed php.List
	var numbers []int64
	for _, value := range values(sent.Values["remove_fixtures"]) {
		n := rules.Whole(value)
		if slices.Contains(numbers, n) {
			continue
		}
		numbers = append(numbers, n)
	}
	for _, n := range numbers {
		if n > int64(len(adapter.Fixtures)) {
			return nil, refusedAs(adapter.Name + " has no saved sample " + strconv.FormatInt(n, 10) + "; it keeps " + strconv.Itoa(len(adapter.Fixtures)) + ". Use the numbers n from samples_saved in status.")
		}
		removed = append(removed, adapter.Fixtures[n-1])
	}
	for _, entry := range values(sent.Values["evidence"]) {
		id := lookup(entry, "source_id")
		if id == nil {
			continue
		}
		known, err := sourceByID(ctx, o.c.ID, rules.String(id))
		if err != nil {
			return nil, toolFailed(err)
		}
		if known == nil {
			return nil, refusedAs("The cited source is unavailable.")
		}
	}
	var source php.Value
	if given("source") {
		normalized, refused := adapters.NormalizeSource(ctx, sent.Values["source"])
		if refused != nil {
			return nil, refusedWith(refused)
		}
		source = normalized
		if lookup(source, "type") != lookup(adapter.Source, "type") {
			return nil, refusedAs("Change the source type in the form; a proposal keeps the adapter's source type.")
		}
		// A live adapter keeps reading where its devices are: another account or topic is another adapter.
		if adapter.Live && !sourceCovers(source, adapter.Source) {
			return nil, refusedAs(adapter.Name + " is live and its devices depend on where it reads. Do not repoint it; propose_adapter with mode create for the other account, endpoint or topics.")
		}
	}
	keeps := adapter.Name + " keeps " + strconv.Itoa(len(adapter.Fixtures)) + " of at most " + strconv.Itoa(maxFixtures) + " fixtures"
	note := ""
	var fixtures php.List
	if given("fixtures") {
		if fixtures, refusal = proposedFixtures(sent.Values["fixtures"]); refusal != nil {
			return nil, refusal
		}
		// Applying merges these into the saved ones; refuse now rather than leave a proposal that cannot apply.
		if total := len(mergedFixtures(adapter.Fixtures, fixtures, removed)); total > maxFixtures {
			return nil, refusedAs(keeps + ", and this change would leave " + strconv.Itoa(total) + ". " +
				"Call propose_change again now, in this same turn, with remove_fixtures listing the numbers n of saved samples (status samples_saved) that the new ones make redundant, such as older samples of the same shape. Do not ask the person first: the card shows both lists and applying it is their approval. Then tell them which samples the card swaps and why. There is no admin action that raises the limit.")
		}
	} else if given("code") {
		if fixtures, refusal = o.tested(ctx, adapter, adapter.Artifact); refusal != nil {
			return nil, refusal
		}
		// Samples carried over from a test are a convenience: leave them out when they would not fit.
		if len(fixtures) > 0 && len(mergedFixtures(adapter.Fixtures, fixtures, removed)) > maxFixtures {
			fixtures = nil
			note = "The tested samples were not added: " + keeps + ". To keep them, propose again with these samples as fixtures and remove_fixtures naming saved samples they replace."
		}
	}
	view, refusal := o.propose(ctx, []any{"kind", "change", "device_adapter_id", php.Int(adapter.ID), "draft_revision", php.Int(adapter.DraftRevision), "code", sent.Values["code"], "source", source,
		"fixtures", orNull(fixtures), "removed_fixtures", orNull(removed), "summary", sent.Values["summary"],
		"evidence", reviewEvidence(sent.Values["evidence"], "Review against the vendor documentation and the samples.")})
	if refusal != nil {
		return nil, refusal
	}
	if len(removed) > 0 {
		var topics []string
		for _, fixture := range removed {
			topic := "without a topic"
			if given := lookup(fixture, "topic"); given != nil {
				topic = rules.String(given)
			}
			topics = append(topics, topic)
		}
		note = strings.TrimSpace(note + " The card swaps out saved samples " + strings.Join(topics, ", ") + ": name them to the person and say why.")
	}
	view.Set("note", strings.TrimSpace("Shown to the person for review. Applying it saves a new draft revision; tests and deployment stay with them. "+note))

	return view, nil
}

/* ------------------------------------------------------ where a source reads */

var placeholderPattern = regexp.MustCompile(`\{(` + strings.Join(adapters.Placeholders(), "|") + `)\}`)

// endpointOf is where a source reads from, without secrets: the topics, broker, endpoint
// and account it is tied to.
func endpointOf(source php.Value) php.Value {
	fixed := func(pairs php.Value) php.Value {
		static := map[string]string{}
		var names []string
		for _, pair := range values(pairs) {
			value := rules.String(lookup(pair, "value"))
			if placeholderPattern.MatchString(value) {
				continue
			}
			name := strings.ToLower(rules.String(lookup(pair, "name")))
			if _, has := static[name]; !has {
				names = append(names, name)
			}
			static[name] = value
		}
		sort.Strings(names)
		out := php.NewObject()
		for _, name := range names {
			out.Set(name, static[name])
		}

		return php.Array(out)
	}
	topics := func() php.Value { return values(lookup(source, "topics")) }
	switch lookup(source, "type") {
	case "platform":
		return object("topics", topics())
	case "vendor":
		return object("url", strings.TrimRight(strings.ToLower(rules.String(lookup(source, "url"))), "/"), "topics", topics())
	case "webhook":
		header := lookup(source, "auth", "signature_header")
		if header != nil {
			header = strings.ToLower(rules.String(header))
		}

		return object("auth", lookup(source, "auth", "mode"), "signature_header", header)
	case "poll":
		method := "GET"
		if given := lookup(source, "request", "method"); given != nil {
			method = strings.ToUpper(rules.String(given))
		}

		return object("method", method, "url", strings.TrimRight(rules.String(lookup(source, "request", "url")), "/"),
			"query", fixed(lookup(source, "request", "query")), "headers", fixed(lookup(source, "request", "headers")))
	}

	return php.List{}
}

// sourceCovers is whether current already reads everything wanted needs: the same
// broker, endpoint or signature, and every wanted topic.
func sourceCovers(wanted, current php.Value) bool {
	kind := lookup(current, "type")
	if lookup(wanted, "type") != kind {
		return false
	}
	have, want := endpointOf(current), endpointOf(wanted)
	if kind != "platform" && kind != "vendor" {
		return php.Identical(want, have)
	}
	topics := values(lookup(want, "topics"))
	if lookup(want, "url") != lookup(have, "url") || len(topics) == 0 {
		return false
	}
	for _, topic := range topics {
		if !slices.ContainsFunc(values(lookup(have, "topics")), func(filter php.Value) bool { return topicMatches(rules.String(filter), rules.String(topic)) }) {
			return false
		}
	}

	return true
}

// reuseMismatch is why a data source cannot take these devices, or nothing when its
// device type and source fit them.
func reuseMismatch(adapter *adapters.Source, artifact *adapters.Published, source php.Value) string {
	if adapter.Artifact.ProfileID != artifact.ProfileID {
		return "it decodes " + adapter.Artifact.ProfileName + " devices, not " + artifact.ProfileName + "."
	}
	if wanted, has := lookup(source, "type"), lookup(adapter.Source, "type"); wanted != has {
		way := "unknown"
		if has != nil {
			way = rules.String(has)
		}

		return "it receives data another way (" + way + ", not " + rules.String(wanted) + ")."
	}
	if sourceCovers(source, adapter.Source) {
		return ""
	}

	return "it reads from " + php.EncodeFlags(endpointOf(adapter.Source), true, false) + ", not from where these devices send data."
}

// topicMatches is MQTT filter matching: + is one level, # the rest; a wanted filter
// matches only where it is no broader.
func topicMatches(filter, topic string) bool {
	levels, wanted := strings.Split(filter, "/"), strings.Split(topic, "/")
	for i, level := range levels {
		if level == "#" {
			return true
		}
		if i >= len(wanted) || wanted[i] == "#" || level != "+" && level != wanted[i] {
			return false
		}
	}

	return len(levels) == len(wanted)
}

// evidenceOrigins are the origins an onboarding proposal's evidence may have.
var evidenceOrigins = map[php.Value]bool{"source": true, "user_stated": true, "user_confirmed": true, "suggested": true, "unresolved": true}

// proposalEvidence is the evidence as the review card shows it; models send strings or
// loose objects.
func proposalEvidence(evidence php.Value) php.List {
	entries := values(evidence)
	if !isArray(evidence) && rules.Truthy(evidence) {
		entries = php.List{evidence}
	}
	out := php.List{}
	for _, entry := range firstOf(entries, 20) {
		fields, isObject := php.ObjectOf(entry)
		if !isObject {
			note := textOf(entry)
			if entry == nil {
				note = "null"
			}
			out = append(out, object("origin", "suggested", "note", runes(note, 1000)))

			continue
		}
		origin, isText := fields.Values["origin"].(string)
		if !isText || !evidenceOrigins[origin] {
			origin = "suggested"
		}
		item := object("origin", origin)
		citation(item, fields, 200, "note", "text", "description")
		out = append(out, item)
	}

	return out
}
