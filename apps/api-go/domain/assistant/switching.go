package assistant

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/php"
	"app/support/platformsettings"
	"app/support/rules"
	"app/support/settings"
)

// What a reply works on (ADR-067). The server chooses it from what the person did; the
// model may correct that once in a reply with `switch_work`.

const (
	switchToolName = "switch_work"
	switchToolText = `Go on with other work in this same reply, once. kind: general (questions about using the portal, captured samples, anything else), onboarding (connect devices or a data source), profile (a device profile) or automation (an automation, or why one ran). Use it only when the message is about another kind of work, or another item, than the current one. The person's message is then handled there from the start, with that work's own tools, so say nothing about switching. Give the uuid of a profile, adapter or automation to work on that one, or leave it out for something new.`
	helpIsOff      = "Ask Help is unavailable. You can continue reading the guides."
	draftTooLarge  = "This draft is too large for the assistant. Edit it manually."
)

// opening is what a subject of a scope starts with: the thing a UUID names, by the rules of
// that scope, or nothing named and leave to start something new.
func opening(ctx context.Context, in *access.Context, scope string, uuid *string) (target *int64, name string, refused *web.Response, err error) {
	type record struct {
		ID   int64
		Name string
	}
	find := func(table, more, class string) (*int64, string, *web.Response, error) {
		found, err := db.Select[record](ctx, `select id, name from public.`+table+` where organization_id = ? and uuid = ?::uuid`+more+` limit 1`, in.OrganizationID, *uuid)
		if err != nil {
			return nil, "", nil, err
		}
		if len(found) == 0 {
			return nil, "", api.Message(http.StatusNotFound, "No query results for model ["+class+"]."), nil
		}

		return &found[0].ID, found[0].Name, nil, nil
	}
	switch scope {
	case "help":
		return nil, "", nil, nil
	case "onboarding":
		if !settings.From(ctx).Adapters {
			return nil, "", api.Message(http.StatusNotFound, ""), nil
		}
		if uuid != nil {
			if target, name, refused, err = find("device_adapters", "", php.DeviceAdapter); refused != nil || err != nil {
				return nil, "", refused, err
			}
		}

		return target, name, mayOnboard(in, nil), nil
	case "automation":
		if refused, err := mayAutomate(ctx, in); refused != nil || err != nil {
			return nil, "", refused, err
		}
		if uuid == nil {
			return nil, "", nil, nil
		}

		return find("automation_workflows", "", php.Workflow)
	}
	if refused := mayUseProfiles(in); refused != nil {
		return nil, "", refused, nil
	}
	permission := "DeviceProfile.create"
	if uuid != nil {
		permission = "DeviceProfile.view"
	}
	if !in.Can(permission) {
		return nil, "", api.Message(http.StatusForbidden, ""), nil
	}
	if uuid == nil {
		return nil, "", nil, nil
	}

	return find("device_profiles", " and deleted_at is null", profileClass)
}

// aim points the subject at a record.
func (c *conversation) aim(target *int64) {
	switch c.Scope {
	case "onboarding":
		c.DeviceAdapterID = target
	case "automation":
		c.AutomationWorkflowID = target
	case "profile":
		c.DeviceProfileID = target
	}
}

func (c *conversation) aimedAt() *int64 {
	switch c.Scope {
	case "onboarding":
		return c.DeviceAdapterID
	case "automation":
		return c.AutomationWorkflowID
	case "profile":
		return c.DeviceProfileID
	}

	return nil
}

// workOn is the conversation through the subject for some work: the one it has for that
// thing, or for something of that kind not saved yet, or else a new one. The caller holds
// the conversation's lock.
func workOn(ctx context.Context, in *access.Context, c *conversation, scope string, uuid *string) (*conversation, *web.Response, error) {
	target, _, refused, err := opening(ctx, in, scope, uuid)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	views, err := throughEach(ctx, c.ID)
	if err != nil {
		return nil, nil, err
	}
	var known *conversation
	for i := range views {
		view := &views[i]
		aimed := view.aimedAt()
		same := target != nil && aimed != nil && *aimed == *target || target == nil && aimed == nil && !view.removed()
		if view.Scope == scope && same && (known == nil || known.LastUsedAt != nil && view.LastUsedAt != nil && view.LastUsedAt.After(*known.LastUsedAt)) {
			known = view
		}
	}
	if known != nil {
		refused, err := allowed(ctx, in, known)

		return known, refused, err
	}
	made := &conversation{ID: c.ID, OrganizationID: c.OrganizationID, UserID: c.UserID, Scope: scope}
	made.aim(target)
	if err := begin(ctx, made, false); err != nil {
		return nil, nil, err
	}
	fresh, err := made.again(ctx)
	if err != nil || fresh == nil {
		return nil, nil, cmpErr(err)
	}

	return fresh, nil, nil
}

// chosen is what a person's message says of the work it is about.
type chosen struct {
	// kind and uuid are the work the person chose, subject the one their answers belong to.
	kind, subject string
	uuid          *string
	// draft is the automation in the open editor.
	draft *php.Object
	// capture is whether they ask about a captured sample.
	capture bool
	// item is what is open on the page: a kind of work and a UUID.
	itemKind, item string
}

// choose is the subject a reply works on, by what the person did, most telling first
// (research R1). The caller holds the conversation's lock.
func choose(ctx context.Context, in *access.Context, c *conversation, by chosen) (*conversation, *web.Response, error) {
	if by.kind != "" && !(by.kind == "automation" && by.uuid == nil && by.draft != nil) {
		return workOn(ctx, in, c, scopeOfKind(by.kind), by.uuid)
	}
	if by.subject != "" {
		about, err := conversationAbout(ctx, c.ID, &by.subject)
		if err != nil {
			return nil, nil, err
		}
		if about == nil {
			return nil, api.Message(http.StatusNotFound, "This conversation has no such work."), nil
		}
		if about.Scope == "dashboard" || about.Scope == "report" {
			// The general assistant works on dashboards and reports.
			return workOn(ctx, in, c, "help", nil)
		}
		refused, err := allowed(ctx, in, about)

		return about, refused, err
	}
	if by.draft != nil {
		return drafted(ctx, in, c, by.draft)
	}
	if by.capture {
		return workOn(ctx, in, c, "help", nil)
	}
	// A general subject nobody asked anything of yet is how a conversation starts, not
	// what it works on.
	replied := c.Scope != "help"
	if !replied {
		asked, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.assistant_runs where conversation_id = ?::uuid and `+ofSubject+`)`, c.ID, c.SubjectID)
		if err != nil {
			return nil, nil, err
		}
		replied = asked
	}
	if replied {
		if refused, err := allowed(ctx, in, c); refused == nil || err != nil {
			return c, nil, err
		}
	}
	if by.item != "" {
		// The page is a hint: what the person may not open is no work.
		if about, refused, err := workOn(ctx, in, c, by.itemKind, &by.item); refused == nil || err != nil {
			return about, nil, err
		}
	}

	return workOn(ctx, in, c, "help", nil)
}

func scopeOfKind(kind string) string {
	if kind == "general" {
		return "help"
	}

	return kind
}

// drafted is the subject of the automation in the open editor: the saved one's, or the one
// that was not saved yet.
func drafted(ctx context.Context, in *access.Context, c *conversation, draft *php.Object) (*conversation, *web.Response, error) {
	named, _ := lookup(draft, "workflow", "uuid").(string)
	if named == "" {
		return workOn(ctx, in, c, "automation", nil)
	}
	if !api.IsUUID(named) {
		return nil, api.Message(http.StatusNotFound, "No query results for model ["+php.Workflow+"]."), nil
	}
	target, _, refused, err := opening(ctx, in, "automation", &named)
	if err != nil || refused != nil {
		return nil, refused, err
	}
	views, err := throughEach(ctx, c.ID)
	if err != nil {
		return nil, nil, err
	}
	for i := range views {
		if aimed := views[i].aimedAt(); views[i].Scope == "automation" && aimed != nil && *aimed == *target {
			return &views[i], nil, nil
		}
	}
	// The draft the conversation last worked on may have been saved since.
	if c.Scope == "automation" && c.AutomationWorkflowID == nil && !c.removed() {
		return c, nil, nil
	}

	return workOn(ctx, in, c, "automation", &named)
}

// savedDraft has an automation subject work on the automation as it is saved, when no
// editor sent its own draft.
func (c *conversation) savedDraft(ctx context.Context) (*web.Response, error) {
	if c.Scope != "automation" || c.AutomationWorkflowID == nil {
		return nil, nil
	}
	saved, err := db.Select[struct {
		Name          string
		DraftRevision int64
		Workflow      string
	}](ctx, `select name, draft_revision, workflow::text as workflow from public.automation_workflows where id = ?`, *c.AutomationWorkflowID)
	if err != nil || len(saved) == 0 {
		return nil, err
	}
	target := object("name", saved[0].Name, "workflow", decoded(&saved[0].Workflow), "draft_revision", saved[0].DraftRevision)
	if len(php.EncodeStored(draftPrompt(target), false)) > maxDraftCharacters {
		return api.Message(http.StatusUnprocessableEntity, draftTooLarge), nil
	}
	state, isArray := php.ObjectOf(decoded(c.OnboardingState))
	if !isArray {
		state = php.NewObject()
	}
	state.Set("target", target)
	encoded := php.EncodeStored(state, false)
	c.OnboardingState = &encoded
	_, err = db.Exec(ctx, `update public.assistant_subjects set state = ?::json, updated_at = ? where id = ?::uuid`, encoded, date.Now(ctx).UTC().Truncate(time.Second), c.SubjectID)

	return nil, err
}

func subjectEvent(ctx context.Context, c *conversation, run string) error {
	return emit(ctx, c.ID, &run, "subject", object("id", c.SubjectID, "kind", kindOf(c.Scope)))
}

/* ------------------------------------------------------------- switch_work */

func switchTool(a *workspaceReply) tool {
	return tool{
		Name: switchToolName, Description: switchToolText,
		Properties: object(
			"kind", object("enum", php.List{"general", "onboarding", "profile", "automation"}, "type", "string"),
			"uuid", object("description", "The profile, adapter or automation to work on. Leave out for something new and for general.", "type", "string"),
			"reason", object("description", "Why, in a few words.", "type", "string"),
		),
		Required: php.List{"kind", "reason"},
		Handle:   a.switchWork,
	}
}

// switchWork has the reply go on with other work. The one it was on keeps nothing of it.
func (a *workspaceReply) switchWork(ctx context.Context, arguments php.Value) (string, error) {
	if a.switched {
		return codedRefusal("conflict", "The work already changed once in this reply. Go on with the current work, and tell the person what they can ask for next."), nil
	}
	kind, _ := lookup(arguments, "kind").(string)
	switch kind {
	case "general", "onboarding", "profile", "automation":
	default:
		return codedRefusal("invalid_input", "kind must be general, onboarding, profile or automation."), nil
	}
	var named *string
	if given, _ := lookup(arguments, "uuid").(string); strings.TrimSpace(given) != "" && kind != "general" {
		if given = strings.TrimSpace(given); !api.IsUUID(given) {
			return codedRefusal("invalid_input", "uuid must be one the platform's data or a tool gave you."), nil
		}
		named = &given
	}
	if kind == "general" && !platformsettings.Effective(ctx).AssistantHelp {
		return codedRefusal("permission", "Questions about using the portal are switched off here. The person can still read and search the guides."), nil
	}
	var next *conversation
	var refused *web.Response
	err := db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := a.conversation.locked(ctx)
		if err != nil {
			return err
		}
		if err := a.running(ctx); err != nil {
			return err
		}
		if next, refused, err = workOn(ctx, access.In(ctx), locked, scopeOfKind(kind), named); err != nil {
			return err
		}
		if refused == nil && next.SubjectID == locked.SubjectID {
			refused = api.Message(http.StatusConflict, "This is already the current work.")
		}
		if refused == nil {
			if refused, err = next.savedDraft(ctx); err != nil {
				return err
			}
		}
		if refused != nil {
			return errRolledBack
		}
		if a.run.HelpContext == nil {
			page := php.EncodeStored(object("key", firstPage, "title", firstPageTitle), false)
			a.run.HelpContext = &page
		}
		if _, err := db.Exec(ctx, `update public.assistant_runs set subject_id = ?::uuid, help_context = ?::json, updated_at = ? where id = ?::uuid`,
			next.SubjectID, *a.run.HelpContext, date.Now(ctx).UTC().Truncate(time.Second), a.run.ID); err != nil {
			return err
		}
		if err := next.used(ctx); err != nil {
			return err
		}
		if err := next.mirror(ctx, false); err != nil {
			return err
		}

		return subjectEvent(ctx, next, a.run.ID)
	})
	switch {
	case errors.Is(err, errRolledBack):
		code := map[int]string{http.StatusForbidden: "permission", http.StatusNotFound: "not_found", http.StatusGone: "not_found",
			http.StatusUnprocessableEntity: "invalid_input"}[refused.Status]
		message := map[string]string{"permission": "The person may not do that work here.", "not_found": "There is no such item, or the person may not open it."}[code]
		if code == "" {
			code = "conflict"
		}
		// A refusal that says why, such as automations being off, is no lack of permission.
		said, _ := php.Decode(refused.Body)
		if why := rules.String(lookup(said, "message")); why != "" && code != "not_found" {
			message = why
			if code == "permission" {
				code = "switched_off"
			}
		}

		return codedRefusal(code, message), nil
	case errors.Is(err, errCancelled):
		return codedRefusal("conflict", noLongerActive), nil
	case err != nil:
		return "", err
	}
	a.switched, a.next, a.run.SubjectID = true, next, &next.SubjectID
	slog.InfoContext(ctx, "Assistant changed work.", "run_id", a.run.ID, "from", kindOf(a.conversation.Scope), "to", kind)

	return `{"switched":true}`, nil
}
