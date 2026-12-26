package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/adapters"
	"app/domain/authorization"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

const (
	adapterProposalClass = `App\Domain\DeviceAdapters\Models\AdapterProposal`
	deviceAdapterClass   = `App\Domain\DeviceAdapters\Models\DeviceAdapter`
	// maxFixtures is OnboardingProposals::MAX_FIXTURES, the same limit as a save.
	maxFixtures = 10
	// starter is OnboardingProposals::STARTER, the decoder a new data source gets when
	// the proposal has none.
	starter = "function decode(input) {\n  const p = input.payload;\n  return {\n    sourceDeviceId: String(p.deviceId),\n    metrics: [],\n  };\n}"
)

// adapterProposalRow is a device_adapter_proposals row.
type adapterProposalRow struct {
	ID              int64
	UUID            string
	DeviceAdapterID *int64
	ConversationID  string
	UserID          int64
	OrganizationID  *int64
	Kind            string
	Name            *string
	ArtifactUUID    *string
	Code            *string
	Source          *string
	Fixtures        *string
	RemovedFixtures *string
	Summary         string
	Evidence        *string
	ContentHash     string
	DraftRevision   *int64
	Status          string
	CreatedAt       *time.Time
	SubjectID       *string
}

const adapterProposalColumns = `id, uuid::text as uuid, device_adapter_id, conversation_id::text as conversation_id, user_id, organization_id, kind, name,
	artifact_uuid::text as artifact_uuid, code, source::text as source, fixtures::text as fixtures, removed_fixtures::text as removed_fixtures, summary,
	evidence::text as evidence, content_hash, draft_revision, status, created_at, subject_id::text as subject_id
	from public.device_adapter_proposals`

func adapterProposalWhere(ctx context.Context, where string, args ...any) (*adapterProposalRow, error) {
	found, err := db.Select[adapterProposalRow](ctx, `select `+adapterProposalColumns+` where `+where, args...)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// listOf is a JSON column holding a list, as the `array` cast reads it, or nil.
func listOf(column *string) php.List {
	if value, isArray := php.ObjectOf(decoded(column)); isArray {
		list := php.List{}
		for _, key := range value.Keys {
			list = append(list, value.Values[key])
		}

		return list
	}

	return nil
}

// adapterProposalView is OnboardingProposals::view.
func adapterProposalView(ctx context.Context, p *adapterProposalRow) (*php.Object, error) {
	var adapterUUID, adapterName php.Value
	if p.DeviceAdapterID != nil {
		found, err := db.Select[struct {
			UUID string
			Name string
		}](ctx, `select uuid::text as uuid, name from public.device_adapters where id = ?`, *p.DeviceAdapterID)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			adapterUUID, adapterName = found[0].UUID, found[0].Name
		}
	}

	return object("uuid", p.UUID, "kind", p.Kind, "name", p.Name, "artifact_uuid", p.ArtifactUUID, "code", p.Code,
		"source", decoded(p.Source), "fixtures", decoded(p.Fixtures), "removed_fixtures", decoded(p.RemovedFixtures), "summary", p.Summary,
		"evidence", decoded(p.Evidence), "content_hash", p.ContentHash, "draft_revision", p.DraftRevision, "status", p.Status,
		"adapter_uuid", adapterUUID, "adapter_name", adapterName, "created_at", api.TimeOrNull(p.CreatedAt)), nil
}

// mergedFixtures is OnboardingProposals::merged: the data source's samples without the
// removed ones, with the proposed ones it lacks added.
func mergedFixtures(saved, proposed, removed php.List) php.List {
	fixtures := php.List{}
	for _, fixture := range saved {
		if !containsIdentical(removed, fixture) {
			fixtures = append(fixtures, fixture)
		}
	}
	for _, fixture := range proposed {
		if !containsIdentical(fixtures, fixture) {
			fixtures = append(fixtures, fixture)
		}
	}

	return fixtures
}

// containsIdentical is `in_array($value, $list, true)`.
func containsIdentical(list php.List, value php.Value) bool {
	for _, item := range list {
		if php.Identical(item, value) {
			return true
		}
	}

	return false
}

// adapterNotFound is the answer to a data source findOrFail misses: its id, when it
// was given one.
func adapterNotFound(id *int64) *web.Response {
	if id == nil {
		return api.Message(http.StatusNotFound, "No query results for model ["+deviceAdapterClass+"].")
	}

	return api.Message(http.StatusNotFound, "No query results for model ["+deviceAdapterClass+"] "+strconv.FormatInt(*id, 10))
}

// pathAdapterProposal is the route's conversation and adapter proposal, bound as
// Laravel binds them, and the person let into the conversation.
func pathAdapterProposal(r *web.Request) (*access.Context, *conversation, *adapterProposalRow, *web.Response) {
	in := access.In(r.Context())
	c, err := conversationByID(r, r.PathValue("conversation"))
	if err != nil {
		return nil, nil, nil, failed(r, err)
	}
	if c == nil {
		return nil, nil, nil, api.Message(http.StatusNotFound, "No query results for model ["+conversationClass+"] "+r.PathValue("conversation"))
	}
	proposal, err := adapterProposalWhere(r, `uuid::text = ?`, r.PathValue("adapterProposal"))
	if err != nil {
		return nil, nil, nil, failed(r, err)
	}
	if proposal == nil {
		return nil, nil, nil, api.Early(api.Message(http.StatusNotFound, "No query results for model ["+adapterProposalClass+"] "+r.PathValue("adapterProposal")))
	}
	// The proposal's own subject decides who may apply it, not the one last worked on.
	if proposal.ConversationID == c.ID && proposal.SubjectID != nil {
		if c, err = conversationAbout(r, c.ID, proposal.SubjectID); err != nil || c == nil {
			return nil, nil, nil, failed(r, cmpErr(err))
		}
	}
	refused, err := allowed(r, in, c)
	if err != nil {
		return nil, nil, nil, failed(r, err)
	}
	if refused != nil {
		return nil, nil, nil, refused
	}

	return in, c, proposal, nil
}

// DecideAdapterProposal is `assistant.decideAdapterProposal`: a proposal from the
// device onboarding assistant applied or rejected, then the assistant asked to go on.
func DecideAdapterProposal(r *web.Request) *web.Response {
	in, c, proposal, refused := pathAdapterProposal(r)
	if refused != nil {
		return refused
	}
	if c.Scope != "onboarding" || proposal.ConversationID != c.ID {
		return api.Message(http.StatusNotFound, "")
	}
	fields := allFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"action", "required|in:apply,reject"}, {"content_hash", "required|string|size:64"}, {"request_id", "required|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	action, hash := rules.String(fields.Values["action"]), rules.String(fields.Values["content_hash"])
	busy, err := replying(r, c.ID)
	if err != nil {
		return failed(r, err)
	}
	if busy {
		return api.Message(http.StatusConflict, "Wait for the current response before deciding.")
	}
	// Dismissing a change made against an older draft is housekeeping: the assistant is
	// not asked to respond, so several outdated proposals can be cleared one after another.
	outdated := false
	if action == "reject" && proposal.Kind == "change" {
		var current *int64
		if proposal.DeviceAdapterID != nil {
			found, err := db.Select[int64](r, `select draft_revision from public.device_adapters where id = ?`, *proposal.DeviceAdapterID)
			if err != nil {
				return failed(r, err)
			}
			if len(found) > 0 {
				current = &found[0]
			}
		}
		// `$proposal->draft_revision !== $current`.
		outdated = (proposal.DraftRevision == nil) != (current == nil) || proposal.DraftRevision != nil && *proposal.DraftRevision != *current
	}
	result, saved, err := decideAdapterProposal(r, in, proposal, action, hash)
	if err != nil {
		return answered(r, err)
	}
	if saved != 0 {
		if err := adapters.SyncSaved(r, saved); err != nil {
			return failed(r, err)
		}
	}
	// The event that announced the proposal names the call it came from.
	by, err := db.Select[*string](r, `select run_id::text from public.assistant_events where conversation_id = ?::uuid and type = 'adapter_proposal' and payload ->> 'uuid' = ?`, c.ID, proposal.UUID)
	if err != nil {
		return failed(r, err)
	}
	outside, err := preparedOutside(r, c.ID, append(by, nil)[0])
	if err != nil {
		return failed(r, err)
	}
	if outdated || outside {
		result.Set("run", nil)
		result.Set("notice", nil)

		return respondData(result, http.StatusOK)
	}
	kind := map[string]string{"reuse": "chose this adapter", "create": "created this adapter draft", "change": "applied this change to the draft"}[proposal.Kind]
	if kind == "" {
		kind = "applied this proposal"
	}
	prompt := "I rejected this proposal. Ask me what to change."
	if action == "apply" {
		prompt = "I " + kind + ". Continue onboarding."
	}
	fresh, err := conversationByID(r, c.ID)
	if err != nil {
		return failed(r, err)
	}
	var run, notice php.Value
	data, refusedRun := queueRun(r, fresh, queuing{request: rules.String(fields.Values["request_id"]), prompt: prompt, continues: true})
	if refusedRun != nil {
		if refusedRun.Status >= http.StatusInternalServerError && refusedRun.Status != http.StatusServiceUnavailable {
			return refusedRun
		}
		notice = "Your decision was recorded. Continue the conversation when the assistant is available."
	} else {
		run = data
	}
	result.Set("run", run)
	result.Set("notice", notice)

	return respondData(result, http.StatusOK)
}

// decideAdapterProposal is OnboardingProposals::decide: the result, and the data source
// it saved, which the caller syncs once the save is committed.
func decideAdapterProposal(ctx context.Context, in *access.Context, proposal *adapterProposalRow, action, hash string) (*php.Object, int64, error) {
	if proposal.UserID != in.User.ID || proposal.OrganizationID == nil || *proposal.OrganizationID != in.OrganizationID {
		return nil, 0, refuse(api.Message(http.StatusNotFound, ""))
	}
	var result *php.Object
	var saved int64
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := lockConversation(ctx, proposal.ConversationID); err != nil {
			return err
		}
		p, err := adapterProposalWhere(ctx, `id = ? for update`, proposal.ID)
		if err != nil {
			return err
		}
		if p == nil {
			return refuse(api.Message(http.StatusNotFound, "No query results for model ["+adapterProposalClass+"]."))
		}
		if p.ContentHash != hash {
			return refuse(api.Message(http.StatusConflict, "This proposal changed. Review the latest one."))
		}
		if p.Status == "applied" && action == "apply" || p.Status == "rejected" && action == "reject" {
			var adapter php.Value
			if p.DeviceAdapterID != nil {
				view, err := adapters.View(ctx, *p.DeviceAdapterID)
				if err != nil {
					return err
				}
				if view == nil {
					return refuse(adapterNotFound(p.DeviceAdapterID))
				}
				adapter = view
			}
			result = object("status", p.Status, "adapter", adapter)

			return nil
		}
		if p.Status != "pending" {
			return refuse(api.Message(http.StatusConflict, "This proposal was already reviewed."))
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if action == "reject" {
			if _, err := db.Exec(ctx, `update public.device_adapter_proposals set status = 'rejected', updated_at = ? where id = ?`, now, p.ID); err != nil {
				return err
			}
			result = object("status", "rejected", "adapter", nil)

			return nil
		}
		var id int64
		switch p.Kind {
		case "reuse":
			draft, err := adapterHere(ctx, in, p.DeviceAdapterID)
			if err != nil {
				return err
			}
			if refused := access.Authorize(ctx, authorization.DeviceManage); refused != nil {
				return refuse(refused)
			}
			id = draft.ID
		case "create":
			for _, permission := range []string{authorization.DeviceManage, authorization.DeviceConnections} {
				if refused := access.Authorize(ctx, permission); refused != nil {
					return refuse(refused)
				}
			}
			source := decoded(p.Source)
			// An OPC UA data source has a point map in place of a decoder and samples (spec 038).
			kind, _ := objectKey(source, "type")
			var code, fixtures php.Value = starter, listOf(p.Fixtures)
			if p.Code != nil {
				code = *p.Code
			}
			if fixtures == nil {
				fixtures = php.List{}
			}
			if kind == "opcua" {
				code, fixtures = "", php.List{}
			}
			fields := object("request_uuid", uuid.NewString(), "name", p.Name, "artifact_uuid", p.ArtifactUUID, "code", code, "fixtures", fixtures, "source", source)
			made, refused, err := adapters.SaveDraft(ctx, in.OrganizationID, fields, in.User.ID, 0, nil)
			if err != nil {
				return err
			}
			if refused != nil {
				return refuse(refused)
			}
			id, saved = made, made
		default:
			draft, err := adapterHere(ctx, in, p.DeviceAdapterID)
			if err != nil {
				return err
			}
			for _, permission := range []string{authorization.DeviceManage, authorization.DeviceConnections} {
				if refused := access.Authorize(ctx, permission); refused != nil {
					return refuse(refused)
				}
			}
			fixtures := mergedFixtures(draft.Fixtures, listOf(p.Fixtures), listOf(p.RemovedFixtures))
			if len(fixtures) > maxFixtures {
				return refuse(api.Message(http.StatusUnprocessableEntity, "An adapter keeps at most "+strconv.Itoa(maxFixtures)+" fixtures. Remove some before applying."))
			}
			var code, source php.Value = draft.Code, draft.Source
			if p.Code != nil {
				code = *p.Code
			}
			if p.Source != nil {
				source = decoded(p.Source)
			}
			var expected php.Value
			if p.DraftRevision != nil {
				expected = php.Int(*p.DraftRevision)
			}
			fields := object("name", draft.Name, "artifact_uuid", draft.ArtifactUUID, "code", code, "fixtures", fixtures, "source", source)
			made, refused, err := adapters.SaveDraft(ctx, in.OrganizationID, fields, in.User.ID, draft.ID, expected)
			if err != nil {
				return err
			}
			if refused != nil {
				return refuse(refused)
			}
			id, saved = made, made
		}
		if _, err := db.Exec(ctx, `update public.device_adapter_proposals set status = 'applied', device_adapter_id = ?, updated_at = ? where id = ?`, id, now, p.ID); err != nil {
			return err
		}
		// A data source's page keeps proposals of conversations that were deleted.
		c, err := conversationAbout(ctx, p.ConversationID, p.SubjectID)
		if err != nil {
			return err
		}
		if c != nil && c.UserID == in.User.ID && c.Scope == "onboarding" {
			if err := c.bindAdapter(ctx, id); err != nil {
				return err
			}
		}
		view, err := adapters.View(ctx, id)
		if err != nil {
			return err
		}
		result = object("status", "applied", "adapter", view)

		return nil
	})
	if err != nil {
		return nil, 0, err
	}

	return result, saved, nil
}

// adapterHere is `DeviceAdapter::where('organization_id', ...)->whereKey(...)->firstOrFail()`.
func adapterHere(ctx context.Context, in *access.Context, id *int64) (*adapters.Draft, error) {
	if id == nil {
		return nil, refuse(api.Message(http.StatusNotFound, "No query results for model ["+deviceAdapterClass+"]."))
	}
	draft, err := adapters.DraftOf(ctx, *id)
	if err != nil {
		return nil, err
	}
	if draft == nil || draft.OrganizationID != in.OrganizationID {
		return nil, refuse(api.Message(http.StatusNotFound, "No query results for model ["+deviceAdapterClass+"]."))
	}

	return draft, nil
}

// RenewAdapterProposal is `assistant.renewAdapterProposal`: an outdated onboarding change
// made again against the data source's current draft, the old card retired.
func RenewAdapterProposal(r *web.Request) *web.Response {
	in, c, proposal, refused := pathAdapterProposal(r)
	if refused != nil {
		return refused
	}
	if c.Scope != "onboarding" || proposal.ConversationID != c.ID || proposal.UserID != in.User.ID {
		return api.Message(http.StatusNotFound, "")
	}
	busy, err := replying(r, c.ID)
	if err != nil {
		return failed(r, err)
	}
	if busy {
		return api.Message(http.StatusConflict, "Wait for the current response before deciding.")
	}
	made, err := renewAdapterProposal(r, proposal.ID, nil)
	if err != nil {
		return answered(r, err)
	}
	view, err := adapterProposalView(r, made)
	if err != nil {
		return failed(r, err)
	}

	return respondData(view, http.StatusOK)
}

// renewAdapterProposal is OnboardingProposals::renew: the change made again for the
// draft as it is now, and the old proposal rejected.
func renewAdapterProposal(ctx context.Context, id int64, runID *string) (*adapterProposalRow, error) {
	var made *adapterProposalRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		old, err := adapterProposalWhere(ctx, `id = ? for update`, id)
		if err != nil {
			return err
		}
		if old == nil {
			return refuse(api.Message(http.StatusNotFound, "No query results for model ["+adapterProposalClass+"]."))
		}
		if old.Status != "pending" || old.Kind != "change" {
			return refuse(api.Message(http.StatusConflict, "Only a pending change can be made again."))
		}
		var draft *adapters.Draft
		if old.DeviceAdapterID != nil {
			if draft, err = adapters.DraftOf(ctx, *old.DeviceAdapterID); err != nil {
				return err
			}
		}
		if draft == nil {
			return refuse(adapterNotFound(old.DeviceAdapterID))
		}
		if old.DraftRevision != nil && *old.DraftRevision == draft.DraftRevision {
			return refuse(api.Message(http.StatusConflict, "This card is for the current draft and can be applied as it is. If Apply is off, the person has unsaved edits on the page: they save or discard them first."))
		}
		var removed php.List
		for _, fixture := range listOf(old.RemovedFixtures) {
			if containsIdentical(draft.Fixtures, fixture) {
				removed = append(removed, fixture)
			}
		}
		if total := len(mergedFixtures(draft.Fixtures, listOf(old.Fixtures), removed)); total > maxFixtures {
			return refuse(api.Message(http.StatusConflict, "With today's draft this change would leave "+strconv.Itoa(total)+" samples, more than "+strconv.Itoa(maxFixtures)+". Ask the assistant for a new proposal that swaps out saved samples."))
		}
		found, err := db.Select[int64](ctx, `select organization_id from public.assistant_conversations where id = ?::uuid`, old.ConversationID)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return refuse(api.Message(http.StatusNotFound, "No query results for model ["+conversationClass+"] "+old.ConversationID))
		}
		// `$old->fixtures ?: null` and `$old->evidence ?: []`.
		var fixtures, evidence php.Value
		if list := listOf(old.Fixtures); len(list) > 0 {
			fixtures = list
		}
		evidence = decoded(old.Evidence)
		if list, isArray := php.ObjectOf(evidence); evidence == nil || isArray && len(list.Keys) == 0 {
			evidence = php.List{}
		}
		var removedValue, code, source php.Value
		if len(removed) > 0 {
			removedValue = removed
		}
		if old.Code != nil {
			code = *old.Code
		}
		source = decoded(old.Source)
		made, err = createAdapterProposal(ctx, old.ConversationID, old.SubjectID, runID, found[0], old.UserID, []any{"kind", "change", "device_adapter_id", php.Int(draft.ID),
			"draft_revision", php.Int(draft.DraftRevision), "code", code, "source", source, "fixtures", fixtures, "removed_fixtures", removedValue,
			"summary", old.Summary, "evidence", evidence})
		if err != nil {
			return err
		}
		_, err = db.Exec(ctx, `update public.device_adapter_proposals set status = 'rejected', updated_at = ? where id = ?`, date.Now(ctx).UTC().Truncate(time.Second), old.ID)

		return err
	})
	if err != nil {
		return nil, err
	}

	return made, nil
}

// createAdapterProposal is OnboardingProposals::create: the proposal stored, hashed over
// its content, and announced in the conversation.
func createAdapterProposal(ctx context.Context, conversationID string, subject, runID *string, organization, user int64, pairs []any) (*adapterProposalRow, error) {
	content := php.NewObject()
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != nil {
			content.Set(pairs[i].(string), pairs[i+1])
		}
	}
	sum := sha256.Sum256([]byte(php.EncodeCanonical(php.Array(content))))
	hash := hex.EncodeToString(sum[:])
	summary, _ := content.Values["summary"].(string)
	if utf8.RuneCountInString(summary) > 1000 {
		summary = string([]rune(summary)[:1000])
	}
	evidence := content.Values["evidence"]
	if evidence == nil {
		evidence = php.List{}
	}
	stored := func(key string) any {
		if value, ok := content.Values[key]; ok {
			return php.EncodeStored(value, false)
		}

		return nil
	}
	column := func(key string) any { return content.Values[key] }
	now := date.Now(ctx).UTC().Truncate(time.Second)
	id, err := db.SelectOne[int64](ctx, `insert into public.device_adapter_proposals (uuid, kind, name, artifact_uuid, device_adapter_id, draft_revision, code, source, fixtures, removed_fixtures,
		summary, evidence, content_hash, status, organization_id, conversation_id, subject_id, user_id, created_at, updated_at)
		values (?::uuid, ?, ?, ?::uuid, ?, ?, ?, ?::json, ?::json, ?::json, ?, ?::json, ?, 'pending', ?, ?::uuid, ?::uuid, ?, ?, ?) returning id`,
		uuid.NewString(), column("kind"), column("name"), column("artifact_uuid"), column("device_adapter_id"), column("draft_revision"), column("code"), stored("source"), stored("fixtures"), stored("removed_fixtures"),
		summary, php.EncodeStored(evidence, false), hash, organization, conversationID, subject, user, now, now)
	if err != nil {
		return nil, err
	}
	made, err := adapterProposalWhere(ctx, `id = ?`, id)
	if err != nil {
		return nil, err
	}
	payload := object("uuid", made.UUID, "kind", made.Kind, "summary", made.Summary, "content_hash", made.ContentHash, "draft_revision", made.DraftRevision)
	if err := emit(ctx, conversationID, runID, "adapter_proposal", payload); err != nil {
		return nil, err
	}

	return made, nil
}

// AdapterProposalDecision is `adapter.proposalDecision`: a proposal for a data source
// applied or rejected from the adapter's page (AdapterController::proposalDecision),
// through the same OnboardingProposals::decide, with no assistant reply asked for.
func AdapterProposalDecision(r *web.Request) *web.Response {
	if refused := adapters.Allowed(r, authorization.DeviceManage); refused != nil {
		return refused
	}
	in := access.In(r.Context())
	proposal, err := adapterProposalWhere(r, `id = ?`, in.BoundAt("proposal").ID)
	if err != nil {
		return failed(r, err)
	}
	if proposal == nil || proposal.DeviceAdapterID == nil || *proposal.DeviceAdapterID != in.BoundAt("adapter").ID || proposal.UserID != in.User.ID {
		return api.Message(http.StatusNotFound, "")
	}
	fields := allFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"action", "required|in:apply,reject"}, {"content_hash", "required|string|size:64"}}); invalid.Any() {
		return invalid.Response()
	}
	action, hash := rules.String(fields.Values["action"]), rules.String(fields.Values["content_hash"])
	// A proposal made before proposals named their organization takes the adapter's.
	if proposal.OrganizationID == nil {
		adapter := in.BoundAt("adapter").OrganizationID
		if _, err := db.Exec(r, `update public.device_adapter_proposals set organization_id = ?, updated_at = ? where id = ?`,
			adapter, date.Now(r.Context()).UTC().Truncate(time.Second), proposal.ID); err != nil {
			return failed(r, err)
		}
		proposal.OrganizationID = &adapter
	}
	result, saved, err := decideAdapterProposal(r, in, proposal, action, hash)
	if err != nil {
		return answered(r, err)
	}
	if saved != 0 {
		if err := adapters.SyncSaved(r, saved); err != nil {
			return failed(r, err)
		}
	}
	if action == "reject" {
		return respondData(object("status", "rejected"), http.StatusOK)
	}
	adapter, _ := result.Get("adapter")

	return respondData(adapter, http.StatusOK)
}
