package assistant

import (
	"context"
	_ "embed"
	"errors"
	"net/http"
	"strings"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/firmware"
	"app/domain/profiles"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// The profile assistant's tools (ProfileAssistantTools and ApplyProfileSection), which
// the device onboarding assistant has too: they read the conversation's profile, its
// files and the organization's profiles, ask questions, and make review proposals. Only
// ApplyProfileSection saves, and only once a person approved the proposal it names.

const (
	profileToolName      = "ProfileAssistantTools"
	applyToolName        = "ApplyProfileSection"
	applyToolDescription = "Request human review and approval of exactly one previously previewed profile section. Execution requires an authenticated review-card approval of its content hash. Never call this for a proposal with blocking diagnostics."
)

//go:embed profile_tools.txt
var profileToolDescription string

func profileTool(a *workspaceReply) tool {
	return tool{
		Name: profileToolName, Description: profileToolDescription,
		Properties: object(
			"action", object("enum", php.List{"schema", "read_target", "find_profiles", "read_profile", "source", "record_facts", "ask_questions", "preview_section", "validate", "test_calculation", "offer_firmware"}, "type", "string"),
			"arguments_json", object("description", "A JSON object with the action arguments. Use {} when no arguments are needed.", "type", "string"),
		),
		Required: php.List{"action", "arguments_json"},
		Handle: func(ctx context.Context, arguments php.Value) (string, error) {
			result, refusal := a.profileAction(ctx, arguments)
			if refusal == nil {
				return php.EncodeFlags(result, true, false), nil
			}

			return php.EncodeFlags(object("error", "The requested profile operation was not completed.", "details", orList(refusal.Details), "reason", refusal.Reason,
				"next", "Fix the named arguments and call again. These details are for you; tell the person only what you need from them, in plain words."), false, false), nil
		},
	}
}

func applyTool(a *workspaceReply) tool {
	return tool{
		Name: applyToolName, Description: applyToolDescription,
		Properties: object("proposal_id", object("type", "string"), "content_hash", object("type", "string")),
		Required:   php.List{"proposal_id", "content_hash"},
		Handle:     a.applySection, Approval: true,
	}
}

// applySection is ApplyProfileSection::handle, run once a person approved the call: the
// error it returns is what the model is told.
func (a *workspaceReply) applySection(ctx context.Context, arguments php.Value) (string, error) {
	if err := a.running(ctx); err != nil {
		if errors.Is(err, errCancelled) {
			return "", errors.New("This run has stopped.")
		}

		return "", err
	}
	c, in, refusal := a.allowed(ctx)
	if refusal != nil {
		return "", refusal
	}
	ctx = access.With(ctx, in)
	id := rules.String(lookup(arguments, "proposal_id"))
	var proposal *proposalRow
	if api.IsUUID(id) {
		found, err := proposalByID(ctx, id, false)
		if err != nil {
			return "", err
		}
		proposal = found
	}
	if proposal == nil || proposal.ConversationID != c.ID {
		return "", errors.New("No query results for model [" + proposalClass + "] " + id)
	}
	var result php.Value
	err := db.Transaction(ctx, func(ctx context.Context) error {
		saved, err := applyProposal(ctx, in, proposal.ID, rules.String(lookup(arguments, "content_hash")))
		result = saved

		return err
	})
	if err == nil {
		return php.EncodeFlags(result, false, false), nil
	}
	answer := answerIn(err)
	if answer == nil {
		return "", err
	}
	// Validation failures are an ordinary result, for the model to correct.
	decodedAnswer, _ := php.Decode(answer.Body)
	if invalid, isArray := php.ObjectOf(lookup(decodedAnswer, "errors")); isArray {
		var messages []string
		for _, field := range invalid.Keys {
			for _, message := range values(invalid.Values[field]) {
				messages = append(messages, rules.String(message))
			}
		}

		return strings.Join(messages, " "), nil
	}

	return "", refusalError(answer)
}

// profileAction is ProfileAssistantTools::handle.
func (a *workspaceReply) profileAction(ctx context.Context, arguments php.Value) (php.Value, *toolRefusal) {
	ctx, c, refusal := a.tooled(ctx)
	if refusal != nil {
		return nil, refusal
	}
	action, fields, refusal := toolArguments(arguments, 0)
	if refusal != nil {
		return nil, refusal
	}
	in := access.In(ctx)
	switch action {
	case "schema":
		schema, _ := php.Decode(profileKnowledge)

		return schema, nil
	case "read_target":
		return shown(profiles.ProposalSnapshot(ctx, profileOf(c)))
	case "find_profiles":
		return findProfiles(ctx, in, rules.String(fields.Values["query"]))
	case "read_profile":
		if !in.Can("DeviceProfile.view") {
			return nil, refusedAs("")
		}
		uuid := rules.String(fields.Values["uuid"])
		if !api.IsUUID(uuid) {
			return nil, toolFailed(errors.New("the profile's uuid is not a UUID"))
		}
		found, err := db.Select[int64](ctx, `select id from public.device_profiles where organization_id = ? and uuid = ?::uuid and deleted_at is null`, in.OrganizationID, uuid)
		if err != nil {
			return nil, toolFailed(err)
		}
		if len(found) == 0 {
			return nil, toolFailed(errors.New("No query results for model [" + profileClass + "]."))
		}

		return shown(profiles.ProposalSnapshot(ctx, &found[0]))
	case "source":
		return a.readSource(ctx, c, rules.String(fields.Values["source_id"]))
	case "ask_questions":
		return a.ask(ctx, c, fields)
	case "record_facts":
		return a.recordFacts(ctx, c, fields)
	case "preview_section":
		return a.previewSection(ctx, in, c, fields)
	case "validate":
		id := profileOf(c)
		if id == nil {
			return object("diagnostics", php.List{object("code", "profile.required", "message", "Create the profile identity first.")}), nil
		}
		found, err := profiles.Diagnose(ctx, *id)
		if err != nil {
			return nil, toolFailed(err)
		}

		return object("diagnostics", found), nil
	case "test_calculation":
		sent, refusal := checked(fields, [][2]string{{"expression", "required|array"}, {"samples", "required|array"}})
		if refusal != nil {
			return nil, refusal
		}
		result, err := profiles.TryCalculation(sent.Values["expression"], sent.Values["samples"])
		if err != nil {
			return nil, toolFailed(err)
		}

		return result, nil
	case "offer_firmware":
		return a.offerFirmware(ctx, c, fields)
	}

	return nil, toolFailed(errors.New("Unhandled match case"))
}

func shown(value php.Value, err error) (php.Value, *toolRefusal) {
	if err != nil {
		return nil, toolFailed(err)
	}

	return value, nil
}

func findProfiles(ctx context.Context, in *access.Context, query string) (php.Value, *toolRefusal) {
	if !in.Can("DeviceProfile.view-any") {
		return nil, refusedAs("")
	}
	found, err := db.Select[struct{ UUID, Name, Code, Status string }](ctx, `select uuid::text as uuid, name, code, status from public.device_profiles
		where organization_id = ? and name::text like ? and deleted_at is null order by id limit 10`, in.OrganizationID, "%"+runes(query, 100)+"%")
	if err != nil {
		return nil, toolFailed(err)
	}
	list := php.List{}
	for _, one := range found {
		list = append(list, object("uuid", one.UUID, "name", one.Name, "code", one.Code, "status", one.Status))
	}

	return list, nil
}

func (a *workspaceReply) readSource(ctx context.Context, c *conversation, id string) (php.Value, *toolRefusal) {
	if !api.IsUUID(id) {
		return nil, toolFailed(errors.New("the source's id is not a UUID"))
	}
	found, err := sourceByID(ctx, c.ID, id)
	if err != nil {
		return nil, toolFailed(err)
	}
	if found == nil {
		return nil, toolFailed(errors.New("No query results for model [" + sourceClass + "] " + id))
	}
	view := object("id", found.ID, "name", found.Name, "mime", found.Mime, "size", found.Size, "pages", found.Pages)
	if !found.readable() {
		view.Set("note", "Use the attached source to inspect images or PDF pages. If it is not in this turn, ask the user to attach/select it.")

		return view, nil
	}
	text, err := found.text(ctx, 20000)
	if err != nil {
		return nil, toolFailed(err)
	}
	view.Set("text", text)

	return view, nil
}

// ask is AssistantQuestions::ask: one to three questions with choices, shown to the
// person as a card.
func (a *workspaceReply) ask(ctx context.Context, c *conversation, fields *php.Object) (php.Value, *toolRefusal) {
	sent, refusal := checked(fields, [][2]string{
		{"questions", "required|array|min:1|max:3"},
		{"questions.*.id", "required|string|max:80"},
		{"questions.*.prompt", "required|string|max:800"},
		{"questions.*.required", "required|boolean"},
		{"questions.*.options", "required|array|max:7"},
		{"questions.*.options.*", "string|max:200"},
	})
	if refusal != nil {
		return nil, refusal
	}
	questions := sent.Values["questions"]
	if err := remembers(ctx, c.ID, "questions", questions); err != nil {
		return nil, toolFailed(err)
	}
	if err := emit(ctx, c.ID, &a.run.ID, "questions", sent); err != nil {
		return nil, toolFailed(err)
	}

	return object("shown", true, "questions", questions), nil
}

// recordFacts keeps what the assistant read or was told, a fact for each field and
// file, the latest standing.
func (a *workspaceReply) recordFacts(ctx context.Context, c *conversation, fields *php.Object) (php.Value, *toolRefusal) {
	sent, refusal := checked(fields, [][2]string{
		{"facts", "required|array|min:1|max:30"},
		{"facts.*.field", "required|string|max:200"},
		{"facts.*.value", "required|string|max:1000"},
		{"facts.*.source_id", "nullable|uuid"},
		{"facts.*.location", "nullable|string|max:200"},
		{"facts.*.certainty", "required|in:explicit,inferred,uncertain"},
	})
	if refusal != nil {
		return nil, refusal
	}
	facts := php.List{}
	for _, value := range values(sent.Values["facts"]) {
		fact, _ := php.ObjectOf(value)
		id := rules.String(fact.Values["source_id"])
		if id == "" {
			// A fact without a source is something the person said in this conversation.
			fact = clone(fact)
			fact.Set("source_id", nil)
			fact.Set("origin", "user_stated")
			facts = append(facts, fact)

			continue
		}
		known, err := sourceByID(ctx, c.ID, id)
		if err != nil {
			return nil, toolFailed(err)
		}
		if known == nil {
			return nil, refusedAs("The source is unavailable in this conversation.")
		}
		facts = append(facts, fact)
	}
	kept := php.NewObject()
	for _, fact := range append(values(lookup(decoded(c.OnboardingState), "source_facts")), facts...) {
		from := "message"
		if id := lookup(fact, "source_id"); id != nil {
			from = rules.String(id)
		}
		kept.Set(from+"/"+rules.String(lookup(fact, "field")), fact)
	}
	if err := remembers(ctx, c.ID, "source_facts", values(kept)); err != nil {
		return nil, toolFailed(err)
	}
	if err := emit(ctx, c.ID, &a.run.ID, "source_facts", object("facts", facts)); err != nil {
		return nil, toolFailed(err)
	}

	return object("recorded", len(facts)), nil
}

func (a *workspaceReply) previewSection(ctx context.Context, in *access.Context, c *conversation, fields *php.Object) (php.Value, *toolRefusal) {
	sent := clone(fields)
	sent.Set("evidence", sectionEvidence(fields.Values["evidence"]))
	made, err := makeProposal(ctx, in, c, sent, &a.run.ID)
	if err != nil {
		return nil, refusalOf(err)
	}

	return object("section", made.Section, "summary", made.Summary, "changes", decoded(made.Changes), "diagnostics", decoded(made.Diagnostics),
		"content_hash", made.ContentHash, "id", made.ID), nil
}

// statedOrigins are the words a model uses for what the person said in the chat.
var statedOrigins = map[string]bool{"user_stated": true, "user": true, "chat": true, "message": true, "conversation": true, "user_message": true, "person": true}

// sectionEvidence is the evidence as the review card shows it. What the person typed is
// evidence too: it is user_stated and cites no file. Loose entries from the model become
// suggestions.
func sectionEvidence(evidence php.Value) php.List {
	entries, isList := evidence.(php.List)
	if !isList && evidence != nil {
		entries = php.List{evidence}
	}
	out := php.List{}
	for _, entry := range entries {
		if !filledValue(entry) {
			continue
		}
		if len(out) == 100 {
			break
		}
		fields, isObject := php.ObjectOf(entry)
		if !isObject {
			out = append(out, object("field", "section", "origin", "suggested", "note", runes(textOf(entry), 1000)))

			continue
		}
		origin := "suggested"
		if given := fields.Values["origin"]; given != nil {
			origin = strings.ToLower(rules.String(given))
		}
		switch {
		case statedOrigins[origin]:
			origin = "user_stated"
		case origin != "source" && origin != "user_confirmed" && origin != "unresolved":
			origin = "suggested"
		}
		field := "section"
		if given := fields.Values["field"]; given != nil {
			field = rules.String(given)
		}
		item := object("field", runes(field, 255), "origin", origin)
		citation(item, fields, 255, "note", "text", "quote")
		out = append(out, item)
	}

	return out
}

// citation adds an evidence entry's file, place and note, those it has.
func citation(item, fields *php.Object, location int, notes ...string) {
	if id, isText := fields.Values["source_id"].(string); isText && api.IsUUID(id) {
		item.Set("source_id", id)
	}
	if place := fields.Values["location"]; place != nil {
		item.Set("location", runes(rules.String(place), location))
	}
	for _, key := range notes {
		note := fields.Values[key]
		if note == nil {
			continue
		}
		text := textOf(note)
		if isArray(note) {
			text = php.EncodeFlags(note, false, false)
		}
		item.Set("note", runes(text, 1000))

		break
	}
}

// offerFirmware is FirmwareOffers::offer: a card the person presses to download a
// starter with their own session. The model sees names only.
func (a *workspaceReply) offerFirmware(ctx context.Context, c *conversation, fields *php.Object) (php.Value, *toolRefusal) {
	sent, refusal := checked(fields, [][2]string{{"profile_uuid", "required|uuid"}, {"target", "required|string|max:40"}, {"role", "required|in:direct,gateway"}})
	if refusal != nil {
		return nil, refusal
	}
	in := access.In(ctx)
	if !in.Can("DeviceProfile.view") {
		return nil, refusedAs("This person may not view device profiles, so no firmware can be offered.")
	}
	found, err := db.Select[struct {
		UUID, Name string
		Revision   *int64
	}](ctx, `select p.uuid::text as uuid, p.name, (select max(revision) from public.device_profile_artifacts where device_profile_id = p.id) as revision
		from public.device_profiles p where p.organization_id = ? and p.uuid = ?::uuid and p.deleted_at is null`, in.OrganizationID, rules.String(sent.Values["profile_uuid"]))
	if err != nil {
		return nil, toolFailed(err)
	}
	if len(found) == 0 {
		return nil, refusedWith(api.Message(http.StatusNotFound, "No device profile with that uuid exists here. Use the profile uuid exactly as find returned it."))
	}
	profile := found[0]
	if profile.Revision == nil {
		return nil, refusedAs(profile.Name + " has no published version, and starters are built from one. Ask the person to publish it first.")
	}
	offered, err := firmware.Offers(ctx)
	if err != nil {
		return nil, toolFailed(err)
	}
	var target *firmware.Offered
	var names []string
	for i := range offered {
		names = append(names, offered[i].ID()+" ("+offered[i].Name()+")")
		if offered[i].ID() == sent.Values["target"] {
			target = &offered[i]
		}
	}
	if target == nil {
		return nil, refusedAs("Unknown firmware target. Available targets: " + strings.Join(names, ", ") + ".")
	}
	role := rules.String(sent.Values["role"])
	if !target.Role(role) {
		return nil, refusedAs(target.Name() + " does not support the " + role + " role.")
	}
	offer := object("profile_uuid", profile.UUID, "target", target.ID(), "role", role, "at", iso(ctx))
	if err := remembers(ctx, c.ID, "firmware_offer", offer); err != nil {
		return nil, toolFailed(err)
	}
	if err := emit(ctx, c.ID, &a.run.ID, "firmware_offer", offer); err != nil {
		return nil, toolFailed(err)
	}

	return object("shown", true, "profile", object("name", profile.Name, "revision", profile.Revision), "target", object("name", target.Name(), "kind", target.Kind()),
		"note", "The person sees a card that downloads the starter with their own access. It holds no credentials: connection settings come from the device's or gateway's page."), nil
}
