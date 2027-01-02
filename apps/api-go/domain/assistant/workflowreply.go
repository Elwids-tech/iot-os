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

// What every reply of the assistant shares: who it is for, whether it is still wanted, how
// it fails, and its text as people read it.

const (
	// flushEvery is how often streamed text is written for the person.
	flushEvery = 250 * time.Millisecond
	// The messages a stopped reply ends with.
	generationFailed = "The assistant could not finish this response. Your saved work and review proposals are safe. Retry with a smaller request, or check the provider credit and server configuration."
	generationStop   = "Generation stopped. Your saved work is kept."
	generationLate   = "This reply ran out of time. What it wrote so far, your saved work and review proposals are kept. Ask it to go on, or ask for less at once."
)

// automationReply is one reply the worker writes, as the automation tools see it.
type automationReply struct {
	run          *run
	conversation *conversation
	resolved     *Resolved
	model        string
	usage        usage
	answer       string
	started      time.Time
	until        time.Time
	// next is the work the reply goes on with, and switched whether it changed once.
	next     *conversation
	switched bool
	// cited are the excerpts an answer about using the portal names.
	cited citing
	// unconfirmed are the figures of the answer that match nothing the platform returned.
	// While correcting, the answer is written again and what it streams is not shown.
	unconfirmed []string
	correcting  bool
	// called is whether the step ended in a tool, and lookedUp whether that was a lookup.
	called   bool
	lookedUp bool
	// reads is whether stored readings may go to the provider, as the latest report tool found
	// it, and toldNumbers whether the reply was told of numbers nobody gave.
	reads       bool
	toldNumbers bool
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

// fail is RunAssistant's catch: the reply stops, cancelled or failed,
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
	case errors.Is(cause, errOutOfTime):
		code, message = "assistant.out_of_time", generationLate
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
