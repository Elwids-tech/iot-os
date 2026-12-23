package assistant

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/authentication"
	"app/support/api"
	"app/support/php"
)

// An automation editor reply (RunAssistant with WorkflowAssistant): streamed, with the
// automation tool, eight steps at most. Its text reaches the editor as it streams, a
// quarter of a second at a time; a draft it proposes is a review proposal.

const (
	workflowMaxSteps  = 8
	workflowMaxTokens = 8000
	workflowTimeout   = 90 * time.Second
	// flushEvery is how often streamed text is written for the editor.
	flushEvery = 250 * time.Millisecond
	// The messages a stopped automation reply ends with.
	generationFailed = "The assistant could not finish this response. Your saved work and review proposals are safe. Retry with a smaller request, or check the provider credit and server configuration."
	generationStop   = "Generation stopped. Your saved work is kept."
)

// automationReply is one automation reply the worker writes.
type automationReply struct {
	run          *run
	conversation *conversation
	resolved     *Resolved
	model        string
	usage        usage
	answer       string
}

// write is RunAssistant::handle for an automation reply the worker has claimed.
func (a *automationReply) write(ctx context.Context) error {
	if failure := a.reply(ctx); failure != nil {
		if err := a.fail(ctx, failure); err != nil {
			return err
		}
	}

	return finish(ctx, a.run.ID, costOf(a.usage, a.model, a.resolved))
}

// workerAccess is AssistantAccess::conversation in the worker: the conversation's
// person in its organization, with what they may do there now.
func workerAccess(ctx context.Context, c *conversation) (*access.Context, *web.Response, error) {
	user, err := authentication.Users{}.Find(ctx, strconv.FormatInt(c.UserID, 10))
	if err != nil {
		return nil, nil, err
	}
	if user == nil {
		return nil, nil, errors.New("the conversation's person is gone")
	}
	organization, err := db.Select[struct {
		UUID, Name string
		Member     bool
	}](ctx, `select uuid::text as uuid, name, exists (select 1 from public.organization_user where user_id = ? and organization_id = o.id) as member
		from public.organizations o where id = ?`, user.ID, c.OrganizationID)
	if err != nil {
		return nil, nil, err
	}
	if len(organization) == 0 {
		return nil, nil, errors.New("the conversation's organization is gone")
	}
	if !user.IsSuperAdmin && !organization[0].Member {
		return nil, api.Message(http.StatusForbidden, ""), nil
	}
	in, err := access.For(ctx, user, c.OrganizationID, organization[0].UUID, organization[0].Name)
	if err != nil {
		return nil, nil, err
	}
	refused, err := allowed(ctx, in, c)

	return in, refused, err
}

// running is whether the reply is still wanted.
func (a *automationReply) running(ctx context.Context) error {
	status, err := db.Select[string](ctx, `select status from public.assistant_runs where id = ?::uuid`, a.run.ID)
	if err != nil {
		return err
	}
	if len(status) == 0 || status[0] != "running" {
		return errCancelled
	}

	return nil
}

// reply streams the answer, or says why it stopped.
func (a *automationReply) reply(ctx context.Context) error {
	x, c := a.run, a.conversation
	in, refused, err := workerAccess(ctx, c)
	if err != nil {
		return err
	}
	if refused != nil {
		return errors.New("the conversation's person may no longer use it: " + string(refused.Body))
	}
	ctx = access.With(ctx, in)
	resolved, err := Resolve(ctx)
	if err != nil {
		return err
	}
	a.resolved = resolved
	if !resolved.Configured() {
		return errors.New("Assistant unavailable.")
	}
	provider, model := resolved.Provider(), resolved.Model()
	a.model = model
	if err := emit(ctx, c.ID, &x.ID, "status", object("status", "running")); err != nil {
		return err
	}
	prompt := ""
	if x.Prompt != nil {
		prompt = *x.Prompt
	}
	if err := a.running(ctx); err != nil {
		return err
	}
	history, err := workflowHistory(ctx, c.ID, x.ID)
	if err != nil {
		return err
	}
	brand, err := brandName(ctx, c.OrganizationID)
	if err != nil {
		return err
	}
	instructions, err := workflowPrompt(ctx, brand, x, c)
	if err != nil {
		return err
	}

	var reply assistantReply
	buffer, lastFlush := "", time.Now()
	flush := func() error {
		if buffer == "" || time.Since(lastFlush) < flushEvery {
			return nil
		}
		if _, err := db.Exec(ctx, `update public.assistant_runs set answer = ?, updated_at = ? where id = ?::uuid`, a.answer, date.Now(ctx).UTC().Truncate(time.Second), x.ID); err != nil {
			return err
		}
		if err := emit(ctx, c.ID, &x.ID, "text_delta", object("delta", buffer)); err != nil {
			return err
		}
		buffer, lastFlush = "", time.Now()

		return nil
	}
	used, err := stream(ctx, streaming{
		generation: generation{Provider: provider, Model: model, Key: resolved.Key(provider), Instructions: instructions, History: history,
			Prompt: prompt, MaxTokens: workflowMaxTokens, Options: workflowOptions, Timeout: workflowTimeout},
		Tools: []tool{workflowTool(a)}, MaxSteps: workflowMaxSteps,
		// Each provider step (text, tool call, more text) starts a new paragraph.
		Step: func() error {
			if err := a.running(ctx); err != nil {
				return err
			}
			reply.step()

			return flush()
		},
		Text: func(message, delta string) error {
			if err := a.running(ctx); err != nil {
				return err
			}
			buffer += reply.add(message, delta)
			a.answer = reply.text

			return flush()
		},
		Tick: func() error {
			if err := a.running(ctx); err != nil {
				return err
			}

			return flush()
		},
	})
	if err != nil {
		return err
	}
	// StreamEnd: what the reply used, held to what it reserved.
	if err := a.running(ctx); err != nil {
		return err
	}
	a.usage = used
	if costOf(a.usage, model, resolved) > x.ReservedUSD {
		return errRunBudget
	}
	if err := flush(); err != nil {
		return err
	}
	if buffer != "" {
		if err := emit(ctx, c.ID, &x.ID, "text_delta", object("delta", buffer)); err != nil {
			return err
		}
	}
	if err := a.running(ctx); err != nil {
		return err
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.assistant_runs set status = 'completed', answer = ?, usage = ?::json, finished_at = ?, updated_at = ? where id = ?::uuid`,
		a.answer, php.EncodeStored(a.usage.array(), false), now, now, x.ID); err != nil {
		return err
	}
	if err := touch(ctx, c.ID); err != nil {
		return err
	}

	return emit(ctx, c.ID, &x.ID, "status", object("status", "completed"))
}

// fail is RunAssistant's catch for an automation reply: it stops, cancelled or failed,
// keeping the text it streamed and what it used.
func (a *automationReply) fail(ctx context.Context, cause error) error {
	found, err := db.Select[run](ctx, `select `+runColumns+` where id = ?::uuid`, a.run.ID)
	if err != nil || len(found) == 0 {
		return err
	}
	x := &found[0]
	cancelled := x.Status == "cancelled"
	code, status, message := "assistant.generation_failed", "failed", generationFailed
	switch {
	case cancelled:
		code, status, message = "assistant.cancelled", "cancelled", generationStop
	case errors.Is(cause, errRunBudget):
		code = "assistant.run_budget"
		limit := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(x.ReservedUSD, 'f', 3, 64), "0"), ".")
		message = "This reply stopped at the per-reply cost limit of US$" + limit + ". Your saved work and review proposals are safe. A platform administrator can raise the limit in Admin, Assistant."
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `update public.assistant_runs set status = ?, answer = ?, usage = ?::json, error_code = ?, error_message = ?,
		finished_at = ?, updated_at = ? where id = ?::uuid`, status, a.answer, php.EncodeStored(a.usage.array(), false), code, message, now, now, x.ID); err != nil {
		return err
	}
	if err := emit(ctx, a.conversation.ID, &x.ID, "status", object("status", status, "message", message)); err != nil {
		return err
	}
	attributes := []any{"run_id", x.ID, "code", code, "error", cause.Error(), "model", a.model}
	var refused *ProviderError
	if errors.As(cause, &refused) {
		attributes = append(attributes, "provider_status", refused.Status, "provider_code", providerCode(refused.Body))
	}
	slog.WarnContext(ctx, "Assistant run did not complete.", attributes...)

	return nil
}

// assistantReply is AssistantReply: the reply as people read it. Each provider
// message is a paragraph, and a message that only repeats an earlier one is left out;
// the text only grows at its end, so streamed pieces stay valid.
type assistantReply struct {
	keys     []string
	messages map[string]string
	steps    int
	text     string
}

// step starts a provider step: its messages are new paragraphs even if a provider
// reuses their ids.
func (r *assistantReply) step() { r.steps++ }

// add adds a piece of a message and returns the text it appended to the reply.
func (r *assistantReply) add(message, delta string) string {
	if r.messages == nil {
		r.messages = map[string]string{}
	}
	key := strconv.Itoa(r.steps) + ":" + message
	if _, seen := r.messages[key]; !seen {
		r.keys = append(r.keys, key)
	}
	r.messages[key] += delta
	var shown []string
	for _, key := range r.keys {
		text := strings.Trim(r.messages[key], " \t\n\r\x00\x0b")
		// A repeat is hidden while it matches the start of an earlier message.
		repeat := false
		for _, earlier := range shown {
			if strings.HasPrefix(earlier, text) {
				repeat = true

				break
			}
		}
		if text != "" && !repeat {
			shown = append(shown, text)
		}
	}
	next := strings.Join(shown, "\n\n")
	appended := ""
	if strings.HasPrefix(next, r.text) {
		appended = next[len(r.text):]
	}
	r.text = next

	return appended
}
