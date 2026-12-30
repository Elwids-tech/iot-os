package assistant

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/profiles"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
)

// A profile assistant's proposal for one section of the draft, made by a person from
// the review card or by the worker's tool, and its approval (AssistantController::preview,
// ::decide; ProfileProposalService).

const proposalClass = `App\Domain\Assistant\Models\AssistantProposal`

// proposalRow is an assistant_proposals row.
type proposalRow struct {
	ID             string
	ConversationID string
	Section        string
	Summary        string
	Status         string
	DraftRevision  *int64
	ContentHash    string
	Changes        *string
	Before         *string
	Evidence       *string
	Diagnostics    *string
	Result         *string
	CreatedAt      *time.Time
	SubjectID      *string
	RunID          *string
}

// about is whether the proposal is one of the conversation's subject: a proposal belongs
// to the one thing it changes, whatever else the conversation covers.
func (p *proposalRow) about(c *conversation) bool {
	return p.ConversationID == c.ID && (p.SubjectID == nil || *p.SubjectID == c.SubjectID)
}

const proposalColumns = `id::text as id, conversation_id::text as conversation_id, section, summary, status, draft_revision, content_hash,
	changes::text as changes, before::text as before, evidence::text as evidence, diagnostics::text as diagnostics, result::text as result, created_at,
	subject_id::text as subject_id, run_id::text as run_id from public.assistant_proposals`

func proposalByID(ctx context.Context, id string, lock bool) (*proposalRow, error) {
	locking := ""
	if lock {
		locking = " for update"
	}
	found, err := db.Select[proposalRow](ctx, `select `+proposalColumns+` where id::text = lower(?)`+locking, id)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// proposalData is AssistantController::proposalData.
func proposalData(p *proposalRow) *php.Object {
	return object("id", p.ID, "section", p.Section, "summary", p.Summary, "status", p.Status, "draft_revision", p.DraftRevision,
		"content_hash", p.ContentHash, "changes", decoded(p.Changes), "before", decoded(p.Before), "evidence", decoded(p.Evidence),
		"diagnostics", decoded(p.Diagnostics), "result", decoded(p.Result), "created_at", stampOrNull(p.CreatedAt))
}

// replying is whether the conversation has a reply queued or running.
func replying(ctx context.Context, conversation string) (bool, error) {
	return db.SelectOne[bool](ctx, `select exists (select 1 from public.assistant_runs where conversation_id = ?::uuid and status in ('queued', 'running'))`, conversation)
}

// mayWrite is AssistantAccess::write, after AssistantAccess::conversation: making the
// profile or changing it, never an archived one.
func mayWrite(ctx context.Context, in *access.Context, c *conversation) (*web.Response, error) {
	if c.Scope != "profile" && c.Scope != "onboarding" {
		return api.Message(http.StatusUnprocessableEntity, "This conversation is for automation drafts."), nil
	}
	if c.Scope == "profile" && c.removed() {
		return api.Message(http.StatusGone, "The profile for this conversation was removed. Start a new conversation for another profile."), nil
	}
	permission := "DeviceProfile.update"
	if c.DeviceProfileID == nil {
		permission = "DeviceProfile.create"
	}
	if !in.Can(permission) {
		return api.Message(http.StatusForbidden, ""), nil
	}
	if c.DeviceProfileID != nil {
		archived, err := db.SelectOne[bool](ctx, `select status = 'archived' from public.device_profiles where id = ?`, *c.DeviceProfileID)
		if err != nil {
			return nil, err
		}
		if archived {
			return api.Message(http.StatusUnprocessableEntity, "Archived profiles cannot be edited."), nil
		}
	}

	return nil, nil
}

// allFields is `$request->all()`: the query's fields with the JSON body's over them.
func allFields(r *web.Request) *php.Object {
	fields := php.NewObject()
	for name, sent := range api.Query(r) {
		fields.Set(name, rules.From(sent))
	}
	body := input.JSON(r)
	for _, key := range body.Keys {
		fields.Set(key, body.Values[key])
	}

	return fields
}

// refusedIn carries an answer out of a transaction, undoing what it did.
type refusedIn struct{ answer *web.Response }

func (refusedIn) Error() string { return "refused" }

func refuse(answer *web.Response) error { return refusedIn{answer} }

// answerIn is the answer an error carries, or nil.
func answerIn(err error) *web.Response {
	var carried refusedIn
	if errors.As(err, &carried) {
		return carried.answer
	}

	return input.AnswerOf(err)
}

// answered is the answer an error carries, or a failure.
func answered(r *web.Request, err error) *web.Response {
	if answer := answerIn(err); answer != nil {
		return answer
	}

	return failed(r, err)
}

// Preview is `assistant.preview`: a proposal for one section of the conversation's
// profile, checked against a trial write, 201.
func Preview(r *web.Request) *web.Response {
	in, c, refused := pathConversation(r)
	if refused != nil {
		return refused
	}
	if c.Scope != "profile" && c.Scope != "onboarding" {
		return api.Message(http.StatusUnprocessableEntity, "")
	}
	busy, err := replying(r, c.ID)
	if err != nil {
		return failed(r, err)
	}
	if busy {
		return api.Message(http.StatusConflict, "Wait for the current response before editing its proposal.")
	}
	proposal, err := makeProposal(r, in, c, allFields(r), nil)
	if err != nil {
		return answered(r, err)
	}

	return respondData(proposalData(proposal), http.StatusCreated)
}

// makeProposal is ProfileProposalService::preview; a refusal is an error that carries its
// answer.
func makeProposal(ctx context.Context, in *access.Context, c *conversation, fields *php.Object, runID *string) (*proposalRow, error) {
	if refused, err := mayWrite(ctx, in, c); err != nil || refused != nil {
		if err != nil {
			return nil, err
		}

		return nil, refuse(refused)
	}
	if invalid := rules.Validate(fields, [][2]string{
		{"section", "required|in:identity,parameters,groups,calculations"},
		{"summary", "required|string|max:255"},
		{"changes", "required|array|min:1|max:100"},
		{"evidence", "sometimes|array|max:100"},
		{"evidence.*.field", "required|string|max:255"},
		{"evidence.*.origin", "required|in:user_stated,user_confirmed,source,suggested,unresolved"},
		{"evidence.*.source_id", "nullable|uuid"},
		{"evidence.*.location", "nullable|string|max:255"},
		{"evidence.*.note", "nullable|string|max:1000"},
	}); invalid.Any() {
		return nil, refuse(invalid.Response())
	}
	section := rules.String(fields.Values["section"])
	evidence, _ := php.ObjectOf(fields.Values["evidence"])
	evidenceList := php.List{}
	if evidence != nil {
		for _, key := range evidence.Keys {
			item, _ := php.ObjectOf(evidence.Values[key])
			evidenceList = append(evidenceList, item)
			if source := item.Values["source_id"]; source != nil && rules.String(source) != "" {
				known, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.assistant_sources where conversation_id = ?::uuid and id::text = lower(?))`, c.ID, rules.String(source))
				if err != nil {
					return nil, err
				}
				if !known {
					return nil, refuse(api.Message(http.StatusUnprocessableEntity, "A cited source is unavailable in this conversation."))
				}
			}
		}
	}
	changes, _ := php.ObjectOf(fields.Values["changes"])
	if c.DeviceProfileID == nil && section != "identity" {
		return nil, refuse(api.Message(http.StatusUnprocessableEntity, "Approve the profile identity before adding its sections."))
	}
	if section == "identity" && len(changes.Keys) != 1 {
		return nil, refuse(api.Message(http.StatusUnprocessableEntity, "Identity proposals contain one change."))
	}
	var made *proposalRow
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := c.locked(ctx)
		if err != nil {
			return err
		}
		profile := locked.DeviceProfileID
		var profileUUID, revision php.Value
		var draftRevision *int64
		if profile != nil {
			row, err := db.Select[struct {
				UUID          string
				DraftRevision int64
			}](ctx, `select uuid::text as uuid, draft_revision from public.device_profiles where id = ? for update`, *profile)
			if err != nil {
				return err
			}
			profileUUID, revision, draftRevision = row[0].UUID, php.Int(row[0].DraftRevision), &row[0].DraftRevision
		}
		before, err := profiles.ProposalSnapshot(ctx, profile)
		if err != nil {
			return err
		}
		checked, refused := profiles.ProposalChanges(section, changes)
		if refused != nil {
			return refuse(refused)
		}
		target := profiles.ProposalTarget{Organization: locked.OrganizationID, Actor: locked.UserID, Profile: profile}
		found, err := profiles.ProposalDiagnostics(ctx, target, section, checked)
		if err != nil {
			return err
		}
		diagnostics := php.List{}
		for _, d := range found {
			code := d.Values["code"]
			d.Set("blocking", code != "profile.no_parameters" && code != "calculation.missing_expression")
			diagnostics = append(diagnostics, d)
		}
		for _, item := range evidenceList {
			evidenceItem, _ := php.ObjectOf(item)
			if evidenceItem.Values["origin"] != "unresolved" {
				continue
			}
			note := evidenceItem.Values["note"]
			if note == nil {
				note = "Resolve this proposed value before applying."
			}
			diagnostics = append(diagnostics, object("code", "assistant.unresolved", "message", note, "pointer", evidenceItem.Values["field"], "blocking", true))
		}
		if why, err := mustSayWhich(ctx, locked); err != nil || why != "" {
			if err != nil {
				return err
			}

			return refuse(api.Message(http.StatusConflict, why))
		}
		at := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.assistant_proposals set status = 'superseded', updated_at = ? where conversation_id = ?::uuid and `+ofSubject+` and status = 'pending' and section = ?`,
			at, c.ID, c.SubjectID, section); err != nil {
			return err
		}
		sum := sha256.Sum256([]byte(php.EncodeCanonical(php.List{locked.ID, profileUUID, revision, section, checked})))
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `insert into public.assistant_proposals (id, conversation_id, run_id, section, summary, draft_revision, changes, before, evidence,
				diagnostics, content_hash, subject_id, created_at, updated_at) values (?::uuid, ?::uuid, ?::uuid, ?, ?, ?, ?::json, ?::json, ?::json, ?::json, ?, ?::uuid, ?, ?)`,
			id.String(), c.ID, runID, section, rules.String(fields.Values["summary"]), draftRevision, php.EncodeStored(checked, false),
			php.EncodeStored(before, false), php.EncodeStored(evidenceList, false), php.EncodeStored(diagnostics, false), hex.EncodeToString(sum[:]), c.SubjectID, at, at); err != nil {
			return err
		}
		if err := emit(ctx, c.ID, runID, "proposal", object("proposal_id", id.String())); err != nil {
			return err
		}
		made, err = proposalByID(ctx, id.String(), false)

		return err
	})
	if err != nil {
		return nil, err
	}

	return made, nil
}

// Decide is `assistant.decide`: a proposal approved and saved to the draft, or
// dismissed, then the assistant asked to continue.
func Decide(r *web.Request) *web.Response {
	in := access.In(r.Context())
	c, err := conversationByID(r, r.PathValue("conversation"))
	if err != nil {
		return failed(r, err)
	}
	if c == nil {
		return api.Message(http.StatusNotFound, "No query results for model ["+conversationClass+"] "+r.PathValue("conversation"))
	}
	proposal, err := proposalByID(r, r.PathValue("proposal"), false)
	if err != nil {
		return failed(r, err)
	}
	if proposal == nil {
		return api.Early(api.Message(http.StatusNotFound, "No query results for model ["+proposalClass+"] "+r.PathValue("proposal")))
	}
	// The proposal's own subject decides who may apply it, not the one last worked on.
	if proposal.ConversationID == c.ID && proposal.SubjectID != nil {
		if c, err = conversationAbout(r, c.ID, proposal.SubjectID); err != nil || c == nil {
			return failed(r, cmpErr(err))
		}
	}
	if refused, err := allowed(r, in, c); err != nil || refused != nil {
		if err != nil {
			return failed(r, err)
		}

		return refused
	}
	// Thresholds go with whatever is worked on: the person's permission to manage them decides.
	if proposal.Section == thresholdsSection && proposal.ConversationID == c.ID {
		return decideThresholds(r, in, c, proposal)
	}
	if c.Scope != "profile" && c.Scope != "onboarding" && c.Scope != "dashboard" && c.Scope != "report" {
		return api.Message(http.StatusUnprocessableEntity, "Use the proposal in the automation editor, then save and review activation separately.")
	}
	if proposal.ConversationID != c.ID {
		return api.Message(http.StatusNotFound, "")
	}
	fields := allFields(r)
	if invalid := rules.Validate(fields, [][2]string{{"decision", "required|in:approve,reject"}, {"content_hash", "required|string|size:64"}, {"request_id", "required|uuid"}}); invalid.Any() {
		return invalid.Response()
	}
	decision, hash := rules.String(fields.Values["decision"]), rules.String(fields.Values["content_hash"])
	if proposal.ContentHash != hash {
		return api.Message(http.StatusConflict, "Review the latest proposal.")
	}
	var result php.Value
	moved := false
	err = db.Transaction(r, func(ctx context.Context) error {
		if err := lockConversation(ctx, c.ID); err != nil {
			return err
		}
		fresh, err := proposalByID(ctx, proposal.ID, false)
		if err != nil {
			return err
		}
		if fresh.Status == "applied" && decision == "approve" {
			result = decoded(fresh.Result)

			return nil
		}
		if fresh.Status == "dismissed" && decision == "reject" {
			return nil
		}
		busy, err := replying(ctx, c.ID)
		if err != nil {
			return err
		}
		if busy {
			return refuse(api.Message(http.StatusConflict, "Wait for the current response before deciding."))
		}
		if fresh.Status != "pending" {
			return refuse(api.Message(http.StatusConflict, "This proposal is no longer available."))
		}
		at := date.Now(ctx).UTC().Truncate(time.Second)
		if decision == "reject" {
			_, err := db.Exec(ctx, `update public.assistant_proposals set status = 'dismissed', updated_at = ? where id = ?::uuid`, at, fresh.ID)

			return err
		}
		if apply := draftSavers[c.Scope]; apply != nil {
			done, err := apply(ctx, in, c, fresh, nil)
			if moved = errors.Is(err, errMoved); moved {
				_, err := db.Exec(ctx, `update public.assistant_proposals set status = 'superseded', updated_at = ? where id = ?::uuid`, at, fresh.ID)

				return err
			}
			if err != nil {
				return err
			}
			result = done
			_, err = db.Exec(ctx, `update public.assistant_proposals set status = 'applied', result = ?::json, updated_at = ? where id = ?::uuid`, php.EncodeStored(done, false), at, fresh.ID)

			return err
		}
		if _, err := db.Exec(ctx, `update public.assistant_proposals set status = 'approved', updated_at = ? where id = ?::uuid`, at, fresh.ID); err != nil {
			return err
		}
		result, err = applyProposal(ctx, in, fresh.ID, hash)

		return err
	})
	if err != nil {
		return answered(r, err)
	}
	if moved {
		return api.Message(http.StatusConflict, map[string]string{"dashboard": movedOn, "report": reportMovedOn}[c.Scope])
	}
	if draftSavers[c.Scope] != nil {
		// Nothing goes on by itself: what the person decided is told with their next message.
		return respondData(object("result", result, "run", nil, "notice", nil), http.StatusOK)
	}
	outside, err := preparedOutside(r, c.ID, proposal.RunID)
	if err != nil {
		return failed(r, err)
	}
	if outside {
		return respondData(object("result", result, "run", nil, "notice", nil), http.StatusOK)
	}
	fresh, err := c.again(r)
	if err != nil || fresh == nil {
		return failed(r, cmpErr(err))
	}
	approvals, err := pending(r, fresh)
	if err != nil {
		return failed(r, err)
	}
	var decisions *php.Object
	if len(approvals) > 0 {
		decisions = php.NewObject()
		for _, approval := range approvals {
			if decision == "approve" {
				decisions.Set(rules.String(approval.Values["id"]), object("action", "approve", "arguments", object("proposal_id", proposal.ID, "content_hash", proposal.ContentHash)))
			} else {
				decisions.Set(rules.String(approval.Values["id"]), object("action", "reject", "reason", "The user dismissed the proposal. Ask what they would like changed."))
			}
		}
	}
	prompt := "I dismissed this proposal. Help me adjust it."
	if saved, isArray := php.ObjectOf(result); isArray && result != nil {
		prompt = "I approved this section. The server saved draft " + rules.String(saved.Values["draft_revision"]) + ". Continue onboarding."
	}
	var run, notice php.Value
	data, refused := queueRun(r, fresh, queuing{request: rules.String(fields.Values["request_id"]), prompt: prompt, decisions: decisions, continues: true})
	if refused != nil {
		if refused.Status >= http.StatusInternalServerError && refused.Status != http.StatusServiceUnavailable {
			return refused
		}
		notice = "Your decision was recorded. Continue the conversation when the assistant is available."
	} else {
		run = data
	}

	return respondData(object("result", result, "run", run, "notice", notice), http.StatusOK)
}

// applyProposal is ProfileProposalService::apply: the approved proposal written to the
// draft, or the profile made, recorded and announced.
func applyProposal(ctx context.Context, in *access.Context, id, hash string) (php.Value, error) {
	named, err := proposalByID(ctx, id, false)
	if err != nil || named == nil {
		return nil, cmpErr(err)
	}
	// The conversation is locked before its proposal, as wherever both are.
	if err := lockConversation(ctx, named.ConversationID); err != nil {
		return nil, err
	}
	proposal, err := proposalByID(ctx, id, true)
	if err != nil || proposal == nil {
		return nil, cmpErr(err)
	}
	c, err := conversationAbout(ctx, proposal.ConversationID, proposal.SubjectID)
	if err != nil || c == nil {
		return nil, cmpErr(err)
	}
	if refused, err := mayWrite(ctx, in, c); err != nil || refused != nil {
		if err != nil {
			return nil, err
		}

		return nil, refuse(refused)
	}
	if proposal.ContentHash != hash {
		return nil, refuse(api.Message(http.StatusConflict, "The reviewed proposal has changed."))
	}
	if proposal.Status == "applied" {
		return decoded(proposal.Result), nil
	}
	if proposal.Status != "approved" {
		return nil, refuse(api.Message(http.StatusConflict, "This proposal has not been approved."))
	}
	if diagnostics, isArray := php.ObjectOf(decoded(proposal.Diagnostics)); isArray {
		for _, key := range diagnostics.Keys {
			if d, _ := php.ObjectOf(diagnostics.Values[key]); d != nil && rules.Truthy(d.Values["blocking"]) {
				return nil, refuse(api.Message(http.StatusUnprocessableEntity, "Resolve the proposal issues first."))
			}
		}
	}
	changes := php.List{}
	if stored, isArray := php.ObjectOf(decoded(proposal.Changes)); isArray {
		for _, key := range stored.Keys {
			changes = append(changes, stored.Values[key])
		}
	}
	target := profiles.ProposalTarget{Organization: c.OrganizationID, Actor: c.UserID, Profile: c.DeviceProfileID}
	saved, err := profiles.ApplyProposal(ctx, target, proposal.DraftRevision, proposal.Section, changes)
	if err != nil {
		return nil, err
	}
	at := date.Now(ctx).UTC().Truncate(time.Second)
	if saved.Made {
		if _, err := db.Exec(ctx, `update public.assistant_subjects set device_profile_id = ?, had_target = true, updated_at = ? where id = ?::uuid`, saved.ID, at, c.SubjectID); err != nil {
			return nil, err
		}
		if err := c.mirror(ctx, true); err != nil {
			return nil, err
		}
		// A name the person gave the conversation stays.
		if _, err := db.Exec(ctx, `update public.assistant_conversations set title = ? where id = ?::uuid and not titled_by_person`, saved.Name, c.ID); err != nil {
			return nil, err
		}
	}
	result := object("profile_uuid", saved.UUID, "draft_revision", php.Int(saved.DraftRevision), "profile_name", saved.Name)
	if _, err := db.Exec(ctx, `update public.assistant_proposals set status = 'applied', result = ?::json, updated_at = ? where id = ?::uuid`,
		php.EncodeStored(result, false), at, proposal.ID); err != nil {
		return nil, err
	}
	if _, err := db.Exec(ctx, `insert into public.assistant_profile_audits (organization_id, user_id, device_profile_id, proposal_id, content_hash, draft_revision, changes, created_at)
		values (?, ?, ?, ?::uuid, ?, ?, ?, ?)`, c.OrganizationID, c.UserID, saved.ID, proposal.ID, hash, saved.DraftRevision, php.EncodeStored(changes, false), at); err != nil {
		return nil, err
	}
	payload := object("profile_uuid", saved.UUID, "draft_revision", php.Int(saved.DraftRevision), "profile_name", saved.Name, "proposal_id", proposal.ID, "summary", proposal.Summary)
	if err := emit(ctx, c.ID, nil, "saved", payload); err != nil {
		return nil, err
	}

	return result, nil
}

var _ = strconv.Itoa

// draftSavers save the drafts that the person decides on, by what they draft.
var draftSavers = map[string]func(ctx context.Context, in *access.Context, c *conversation, proposal *proposalRow, run *string) (*php.Object, error){
	"dashboard": applyDashboard, "report": applyReport,
}
