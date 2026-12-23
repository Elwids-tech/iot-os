package assistant

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/domain/access"
	"app/domain/authentication"
	"app/domain/branding"
	"app/domain/help"
	"app/support/php"
	"app/support/settings"
	"go.laravel.com/date"
	"go.laravel.com/db"
)

// errCancelled and errRunBudget are the job's own stops: the reply was cancelled, or
// it cost more than it held.
var (
	errCancelled = errors.New("assistant.cancelled")
	errRunBudget = errors.New("assistant.run_budget")
)

// helpUnsupported is HelpAnswers::UNSUPPORTED.
const helpUnsupported = "The approved guides do not contain enough information to answer that question. You can read the related guides below or ask a more specific usage question."

// write is RunAssistant::handle: the worker takes the queued reply, writes it and
// settles what it cost. Ask Help and automation editor replies are written here; the
// other scopes' are not ported yet (Part 12l), and fail as a stopped worker's do.
func (j RunAssistant) write(ctx context.Context) error {
	found, err := db.Select[run](ctx, `select `+runColumns+` where id = ?::uuid`, j.Run)
	if err != nil || len(found) == 0 {
		return err
	}
	c, err := conversationByID(ctx, found[0].ConversationID)
	if err != nil {
		return err
	}
	if c == nil {
		return nil
	}
	if c.Scope != "help" && c.Scope != "automation" {
		return errors.New("the assistant's " + c.Scope + " replies are not written by this build yet (spec 041, Part 12l)")
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	claimed, err := db.Exec(ctx, `update public.assistant_runs set status = 'running', started_at = ?, updated_at = ? where id = ?::uuid and status = 'queued'`, now, now, j.Run)
	if err != nil {
		return err
	}
	if taken, err := claimed.RowsAffected(); err != nil || taken == 0 {
		return err
	}
	found, err = db.Select[run](ctx, `select `+runColumns+` where id = ?::uuid`, j.Run)
	if err != nil || len(found) == 0 {
		return err
	}
	x := &found[0]
	if c.Scope == "automation" {
		return (&automationReply{run: x, conversation: c}).write(ctx)
	}

	h := &helpReply{run: x, conversation: c}
	failure := h.answer(ctx)
	if failure != nil {
		if err := h.fail(ctx, failure); err != nil {
			return err
		}
	}
	// finally: what the reply cost is spent; a Help reply the provider took without
	// saying what it used spends all it held.
	cost := h.cost(ctx)
	if h.providerStarted && !h.usageReported {
		cost = x.ReservedUSD
	}

	return finish(ctx, x.ID, cost)
}

// helpReply is one Ask Help reply the worker writes.
type helpReply struct {
	run             *run
	conversation    *conversation
	resolved        *Resolved
	model           string
	usage           usage
	providerStarted bool
	usageReported   bool
}

// cost is AssistantBudget::cost of what the reply used, at the model it used.
func (h *helpReply) cost(ctx context.Context) float64 {
	model := h.model
	if model == "" {
		resolved, err := Resolve(ctx)
		if err != nil {
			return 0
		}
		model = resolved.Model()
		h.resolved = resolved
	}

	return costOf(h.usage, model, h.resolved)
}

// costOf is AssistantProvider::cost: the listed prices of the model, or the dearest
// listed model of the active provider for one that is not listed; the long-context
// price for the whole reply once its input passes the threshold.
func costOf(used usage, model string, resolved *Resolved) float64 {
	price := priceOf(model, resolved)
	in, out := price.InputUSD, price.OutputUSD
	if price.LongContextAboveInput > 0 && used.Input > int64(price.LongContextAboveInput) {
		in, out = price.LongInputUSD, price.LongOutputUSD
	}

	return math.Round((float64(used.Input)*in+float64(used.Output)*out)/1000000*1e6) / 1e6
}

func priceOf(model string, resolved *Resolved) Model {
	for _, provider := range Providers {
		for _, listed := range provider.Models {
			if listed.ID == model {
				return listed
			}
		}
	}
	var models []Model
	if resolved != nil {
		if provider := providerOf(resolved.Provider()); provider != nil {
			models = provider.Models
		}
	}
	if len(models) == 0 {
		for _, provider := range Providers {
			models = append(models, provider.Models...)
		}
	}
	// sortByDesc(input + output)->first(): the first of the dearest.
	dearest := models[0]
	for _, m := range models[1:] {
		if m.InputUSD+m.OutputUSD > dearest.InputUSD+dearest.OutputUSD {
			dearest = m
		}
	}

	return dearest
}

// answer writes the reply, or says why it stopped.
func (h *helpReply) answer(ctx context.Context) error {
	x, c := h.run, h.conversation
	in, err := h.access(ctx)
	if err != nil {
		return err
	}
	ctx = access.With(ctx, in)
	resolved, err := Resolve(ctx)
	if err != nil {
		return err
	}
	h.resolved = resolved
	if !resolved.Configured() {
		return errors.New("Assistant unavailable.")
	}
	provider, model := resolved.Provider(), resolved.Model()
	h.model = model
	if err := emit(ctx, c.ID, &x.ID, "status", object("status", "running")); err != nil {
		return err
	}
	if !settings.From(ctx).Assistant.HelpEnabled {
		return errors.New("Ask Help unavailable.")
	}

	// HelpAnswers::prepare: the excerpts the answer may cite, kept on the reply.
	helpContext, _ := php.ObjectOf(decoded(x.HelpContext))
	key, _ := helpContext.Values["key"].(string)
	prompt := ""
	if x.Prompt != nil {
		prompt = *x.Prompt
	}
	excerpts, err := help.Retrieve(ctx, prompt, key)
	if err != nil {
		return err
	}
	sources, prompted := php.List{}, php.List{}
	for _, excerpt := range excerpts {
		sources = append(sources, excerpt.Reference())
		prompted = append(prompted, excerpt.Prompted())
	}
	if _, err := db.Exec(ctx, `update public.assistant_runs set help_sources = ?::json, updated_at = ? where id = ?::uuid`,
		php.EncodeStored(sources, false), date.Now(ctx).UTC().Truncate(time.Second), x.ID); err != nil {
		return err
	}
	h.providerStarted = true

	history, err := h.history(ctx)
	if err != nil {
		return err
	}
	name, err := brandName(ctx, c.OrganizationID)
	if err != nil {
		return err
	}
	instructions := strings.ReplaceAll(helpInstructions, "IoT OS", name) +
		"\nCurrent page: " + php.EncodeStored(decoded(x.HelpContext), false) +
		"\nApproved excerpts: " + php.EncodeStored(prompted, true)
	answer, err := generate(ctx, generation{Provider: provider, Model: model, Key: resolved.Key(provider), Instructions: instructions,
		History: history, Prompt: prompt, Schema: helpSchema, MaxTokens: 1800, Options: helpOptions, Timeout: 90 * time.Second})
	if err != nil {
		return err
	}
	h.usage = answer.Usage
	h.usageReported = true
	if costOf(h.usage, model, resolved) > x.ReservedUSD {
		return errRunBudget
	}
	// Access is checked again: it may have changed while the provider answered.
	if _, err := h.access(ctx); err != nil {
		return err
	}
	if _, err := help.Retrieve(ctx, "", key); err != nil {
		return err
	}
	normalized, err := normalize(ctx, sources, answer.Structured)
	if err != nil {
		return err
	}

	err = db.Transaction(ctx, func(ctx context.Context) error {
		locked, err := db.Select[run](ctx, `select `+runColumns+` where id = ?::uuid for update`, x.ID)
		if err != nil {
			return err
		}
		if len(locked) == 0 || locked[0].Status != "running" {
			return errCancelled
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		_, err = db.Exec(ctx, `update public.assistant_runs set status = 'completed', answer = ?, help_answer = ?::json, usage = ?::json,
			finished_at = ?, updated_at = ? where id = ?::uuid`,
			normalized.Values["answer"], php.EncodeStored(normalized, false), php.EncodeStored(h.usage.array(), false), now, now, x.ID)

		return err
	})
	if err != nil {
		return err
	}
	if err := touch(ctx, c.ID); err != nil {
		return err
	}
	if err := emit(ctx, c.ID, &x.ID, "status", object("status", "completed")); err != nil {
		return err
	}
	slog.InfoContext(ctx, "Help response completed.", "run_id", x.ID, "context", key, "supported", normalized.Values["supported"],
		"model", model, "estimated_cost_usd", costOf(h.usage, model, resolved))

	return nil
}

// access is AssistantAccess::conversation for a Help conversation, as the job runs it:
// the person must still belong to the organization, and the conversation is theirs.
func (h *helpReply) access(ctx context.Context) (*access.Context, error) {
	c := h.conversation
	user, err := authentication.Users{}.Find(ctx, strconv.FormatInt(c.UserID, 10))
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, errors.New("the conversation's person is gone")
	}
	organization, err := db.Select[struct {
		UUID, Name string
		Member     bool
	}](ctx, `select uuid::text as uuid, name, exists (select 1 from public.organization_user where user_id = ? and organization_id = o.id) as member
		from public.organizations o where id = ?`, user.ID, c.OrganizationID)
	if err != nil {
		return nil, err
	}
	if len(organization) == 0 {
		return nil, errors.New("the conversation's organization is gone")
	}
	if !user.IsSuperAdmin && !organization[0].Member {
		return nil, errors.New("HelpAccess: not a member")
	}
	if c.DeviceProfileID != nil || c.AutomationWorkflowID != nil {
		return nil, errors.New("a Help conversation holds a profile or an automation")
	}

	return access.For(ctx, user, c.OrganizationID, organization[0].UUID, organization[0].Name)
}

// history is HelpAgent::messages: the conversation's last six answered questions
// before this one, oldest first, that the person may still read, within 12,000 bytes.
func (h *helpReply) history(ctx context.Context) ([]turn, error) {
	prior, err := db.Select[run](ctx, `select `+runColumns+` where conversation_id = ?::uuid and id <> ?::uuid
		and created_at <= (select created_at from public.assistant_runs where id = ?::uuid) and status = 'completed'
		order by created_at desc limit 6`, h.conversation.ID, h.run.ID, h.run.ID)
	if err != nil {
		return nil, err
	}
	var turns []turn
	size := 0
	for i := len(prior) - 1; i >= 0; i-- {
		x := &prior[i]
		readable, err := visibleAnswer(ctx, x)
		if err != nil {
			return nil, err
		}
		prompt, answer := "", ""
		if x.Prompt != nil {
			prompt = *x.Prompt
		}
		if x.Answer != nil {
			answer = *x.Answer
		}
		if !readable || size+len(prompt)+len(answer) > 12000 {
			continue
		}
		turns = append(turns, turn{"user", prompt}, turn{"assistant", answer})
		size += len(prompt) + len(answer)
	}

	return turns, nil
}

// visibleAnswer is whether HelpAnswers::visible shows an earlier reply's answer.
func visibleAnswer(ctx context.Context, x *run) (bool, error) {
	helpContext, _ := php.ObjectOf(decoded(x.HelpContext))
	key, _ := helpContext.Values["key"].(string)
	answer, isArray := php.ObjectOf(decoded(x.HelpAnswer))
	if !isArray || len(answer.Keys) == 0 {
		return false, nil
	}
	var citations []help.Citation
	cited, _ := answer.Values["citations"].(php.List)
	for _, entry := range cited {
		if citation, isArray := php.ObjectOf(entry); isArray {
			slug, _ := citation.Values["slug"].(string)
			citations = append(citations, help.Citation{Slug: slug, Revision: citation.Values["revision"]})
		}
	}

	return help.Readable(ctx, key, citations)
}

var helpLinks = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)|https?://\S+|/help/\S+`)

// normalize is HelpAnswers::normalize: a supported answer cites only excerpts it was
// given, whose guides the person may still read at that revision; links are taken out.
// Anything else is the unsupported answer with the first three excerpts.
func normalize(ctx context.Context, sources php.List, response php.Value) (*php.Object, error) {
	revisions, err := help.Revisions(ctx)
	if err != nil {
		return nil, err
	}
	allowed := php.NewObject()
	for _, entry := range sources {
		source, _ := php.ObjectOf(entry)
		slug, _ := source.Values["slug"].(string)
		if revision, readable := revisions[slug]; readable && help.Identical(revision, source.Values["revision"]) {
			id, _ := source.Values["citation_id"].(string)
			allowed.Set(id, source)
		}
	}
	structured, _ := php.ObjectOf(response)
	if structured == nil {
		structured = php.NewObject()
	}
	var ids []php.Value
	idsValue, hasIDs := structured.Get("citation_ids")
	isArray := !hasIDs || idsValue == nil
	switch value := idsValue.(type) {
	case php.List:
		ids, isArray = value, true
	case *php.Object:
		isArray = true
		for _, k := range value.Keys {
			ids = append(ids, value.Values[k])
		}
	}
	valid := isArray && len(ids) > 0 && len(ids) <= 8
	for _, id := range ids {
		text, isText := id.(string)
		if _, has := allowed.Get(text); !isText || !has {
			valid = false
		}
	}
	answerText, isText := structured.Values["answer"].(string)
	supported := structured.Values["supported"] == true && valid && isText && strings.Trim(answerText, " \t\n\r\x00\x0b") != ""
	citations := php.List{}
	answer := helpUnsupported
	if supported {
		for _, key := range allowed.Keys {
			for _, id := range ids {
				if id == key {
					citations = append(citations, allowed.Values[key])

					break
				}
			}
		}
		// preg_replace's `$1`: a link's text; an address matches no group and goes.
		answer = helpLinks.ReplaceAllString(answerText, "${1}")
		if utf8.RuneCountInString(answer) > 10000 {
			answer = string([]rune(answer)[:10000])
		}
	} else {
		for _, key := range allowed.Keys {
			if len(citations) == 3 {
				break
			}
			citations = append(citations, allowed.Values[key])
		}
	}

	return object("answer", answer, "supported", supported, "citations", citations), nil
}

// fail is RunAssistant's catch: the reply stops, cancelled or failed, with what it
// used and why.
func (h *helpReply) fail(ctx context.Context, cause error) error {
	found, err := db.Select[run](ctx, `select `+runColumns+` where id = ?::uuid`, h.run.ID)
	if err != nil || len(found) == 0 {
		return err
	}
	cancelled := found[0].Status == "cancelled"
	code, status, message := "assistant.generation_failed", "failed", "Ask Help could not finish. You can continue reading or searching the guides, then retry."
	switch {
	case cancelled:
		code, status, message = "assistant.cancelled", "cancelled", "Help response stopped."
	case errors.Is(cause, errRunBudget):
		code = "assistant.run_budget"
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.assistant_runs set status = ?, answer = '', usage = ?::json, error_code = ?, error_message = ?,
		finished_at = ?, updated_at = ? where id = ?::uuid`, status, php.EncodeStored(h.usage.array(), false), code, message, now, now, h.run.ID); err != nil {
		return err
	}
	if err := emit(ctx, h.conversation.ID, &h.run.ID, "status", object("status", status, "message", message)); err != nil {
		return err
	}
	attributes := []any{"run_id", h.run.ID, "code", code, "error", cause.Error(), "model", h.model}
	var refused *ProviderError
	if errors.As(cause, &refused) {
		attributes = append(attributes, "provider_status", refused.Status, "provider_code", providerCode(refused.Body))
	}
	slog.WarnContext(ctx, "Assistant run did not complete.", attributes...)

	return nil
}

// providerCode is the provider's error code or type, for the log.
func providerCode(body php.Value) php.Value {
	if code := lookup(body, "error", "code"); code != nil {
		return code
	}

	return lookup(body, "error", "type")
}

// touch is `$conversation->touch()`.
func touch(ctx context.Context, conversation string) error {
	_, err := db.Exec(ctx, `update public.assistant_conversations set updated_at = ? where id = ?::uuid`, date.Now(ctx).UTC().Truncate(time.Second), conversation)

	return err
}

// brandName is Brands::nameFor: the organization's billing account's brand while it
// is in effect, else the platform's name.
func brandName(ctx context.Context, organization int64) (string, error) {
	accounts, err := db.Select[struct{ BillingAccountID *int64 }](ctx, `select billing_account_id from public.organizations where id = ?`, organization)
	if err != nil {
		return "", err
	}
	if len(accounts) > 0 && accounts[0].BillingAccountID != nil {
		brands, err := branding.InEffect(ctx, []int64{*accounts[0].BillingAccountID})
		if err != nil {
			return "", err
		}
		if brand, has := brands[*accounts[0].BillingAccountID]; has {
			return brand.ProductName, nil
		}
	}

	return settings.From(ctx).PlatformName, nil
}
