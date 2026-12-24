package assistant

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"go.laravel.com/web"

	"app/support/php"
	"app/support/rules"
)

// The loop of an agent with memory (Laravel AI's TextGenerationLoop with
// HandlesToolApprovals): the steps `stream` runs, over a remembered conversation, with a
// tool that waits for a person. Such a call ends the reply; the person's decision starts
// the next one, which answers the call first and then lets the model go on.

// decision is what a person decided of a call that waited: run with these arguments, or
// refused, with the reason when there is one.
type decision struct {
	ID        string
	Reject    bool
	Reason    string
	Arguments php.Value
}

type decisions struct{ list []decision }

// of is the decision on a call, or nil.
func (d *decisions) of(id string) *decision {
	if d == nil {
		return nil
	}
	for i := range d.list {
		if d.list[i].ID == id {
			return &d.list[i]
		}
	}

	return nil
}

// decisionsOf reads a run's decisions, or nil when it has none.
func decisionsOf(stored php.Value) *decisions {
	inside, isArray := php.ObjectOf(stored)
	if !isArray || len(inside.Keys) == 0 {
		return nil
	}
	read := &decisions{}
	for _, id := range inside.Keys {
		given := inside.Values[id]
		if lookup(given, "action") == "reject" {
			reason := "The user dismissed this proposal. Ask what they want changed."
			if said := lookup(given, "reason"); said != nil {
				reason = rules.String(said)
			}
			if !filled(reason) {
				reason = ""
			}
			read.list = append(read.list, decision{ID: id, Reject: true, Reason: reason})

			continue
		}
		read.list = append(read.list, decision{ID: id, Arguments: lookup(given, "arguments")})
	}

	return read
}

// takenStep is a step the reply took, with what its tools answered so far.
type takenStep struct {
	stepResult
	Results []toolOutcome
}

// turnTaken is what a reply did: its steps, the calls that wait for a person, and why it
// failed, if it did.
type turnTaken struct {
	provider, model string
	decisions       *decisions
	steps           []*takenStep
	pending         []toolCall
	usage           usage
	failure         error
}

// text is the reply's whole text, or its last step's when it failed.
func (t *turnTaken) text() string {
	if t.failure != nil {
		if len(t.steps) == 0 {
			return ""
		}

		return t.steps[len(t.steps)-1].Text
	}
	var said []string
	for _, step := range t.steps {
		if strings.Trim(step.Text, " \t\n\r\x00\x0b") != "" {
			said = append(said, step.Text)
		}
	}

	return strings.Join(said, "\n\n")
}

// stored are the steps as the conversation's row keeps them. The provider's own output
// is kept only while a call waits, to send back when the reply goes on.
func (t *turnTaken) stored() []storedStep {
	var steps []storedStep
	for _, step := range t.steps {
		kept := storedStep{Content: step.Text, Reasoning: step.Reasoning}
		if len(t.pending) > 0 {
			kept.Replay = step.Replay
		}
		for _, call := range step.Calls {
			written := object("id", call.ID, "name", call.Name, "arguments", call.Arguments, "result_id", resultID(call))
			if slices.ContainsFunc(t.pending, func(waiting toolCall) bool { return waiting.ID == call.ID }) {
				written.Set("approval_reason", nil)
			}
			for _, result := range step.Results {
				if result.Call.ID != call.ID {
					continue
				}
				answer := result.array()
				for _, key := range []string{"result", "denied", "failed"} {
					if value, present := answer.Get(key); present {
						written.Set(key, value)
					}
				}
			}
			kept.Calls = append(kept.Calls, written)
		}
		steps = append(steps, kept)
	}

	return steps
}

// stoppedBy carries an error of the reply's own, a cancellation or its budget: the
// provider did nothing wrong, and the turn is not remembered as a failure.
type stoppedBy struct{ cause error }

func (s stoppedBy) Error() string { return s.cause.Error() }
func (s stoppedBy) Unwrap() error { return s.cause }

func stopping(err error) error {
	if err == nil {
		return nil
	}

	return stoppedBy{err}
}

// chat is a streamed prompt over a remembered conversation.
type chat struct {
	streaming
	Messages  []chatMessage
	Decisions *decisions
	// Waiting are the calls the decisions answer (validDecisions).
	Waiting []toolCall
	// Answered writes what the decided calls answered before the reply goes on.
	Answered func(ctx context.Context, results []toolOutcome) error
	// Until is when the reply's time is up. What is under way then is stopped.
	Until time.Time
	// Spent is told what the reply used after each step. It answers what to tell the model
	// with its tools' results, if anything, or why the reply stops.
	Spent func(used usage) (string, error)
	// Ended is whether a tool ended this conversation, for the reply to go on in another.
	Ended func() bool
	// Recheck, when there is one, reads the finished answer. It answers what to tell the
	// model for it to write the answer again, or nothing; again is whether it may ask for
	// that. Restore goes back to the answer it had the model write again.
	Recheck func(messages []chatMessage, again bool) (string, error)
	Restore func()
}

// validDecisions is validateApproval: the calls of the latest turn that have no result,
// which the decisions must name, all and only.
func validDecisions(messages []chatMessage, tools []tool, given *decisions) ([]toolCall, error) {
	answered := answeredCalls(messages)
	var open []toolCall
	if at := latestTurn(messages); at < len(messages) {
		for _, call := range messages[at].Calls {
			if !answered[call.ID] {
				open = append(open, call)
			}
		}
	}
	isOpen := func(id string) bool {
		return slices.ContainsFunc(open, func(call toolCall) bool { return call.ID == id })
	}
	mismatch, resolved := false, false
	for _, d := range given.list {
		if !isOpen(d.ID) {
			mismatch, resolved = true, resolved || answered[d.ID]
		}
	}
	for _, call := range open {
		if handler := toolNamed(tools, call.Name); handler != nil && handler.Approval && given.of(call.ID) == nil {
			mismatch = true
		}
	}
	switch {
	case resolved:
		return nil, errors.New("Approval decisions include already-resolved tool call ids.")
	case mismatch:
		return nil, errors.New("Approval decisions do not match the pending tool calls.")
	case len(open) == 0:
		return nil, errors.New("There are no tool calls pending approval.")
	}

	return open, nil
}

// decided is resolveApprovalResults: each waiting call run as approved, or refused; the
// reply does not go on after a refusal that gave no reason.
func (c *chat) decided(ctx context.Context) (results []toolOutcome, goesOn bool, err error) {
	goesOn = true
	for _, call := range c.Waiting {
		handler := toolNamed(c.Tools, call.Name)
		d := c.Decisions.of(call.ID)
		switch {
		case handler != nil && !handler.Approval:
			d = &decision{Reject: true, Reason: "This tool call was not executed because it was not pending approval."}
		case d == nil:
			d = &decision{Reject: true, Reason: rejectedCall}
		}
		if d.Reject {
			reason := d.Reason
			if reason == "" {
				goesOn, reason = false, rejectedCall
			}
			results = append(results, toolOutcome{Call: call, Result: reason, Denied: true})

			continue
		}
		if handler == nil {
			return nil, false, &Failure{message: "Tool [" + call.Name + "] not found."}
		}
		if d.Arguments != nil {
			call.Arguments = d.Arguments
		}
		outcome := toolOutcome{Call: call}
		answer, failure := handler.Handle(ctx, call.Arguments)
		outcome.Result = answer
		if failure != nil {
			outcome.Result, outcome.Failed = "The tool call failed: "+failure.Error(), true
		}
		results = append(results, outcome)
	}

	return results, goesOn, nil
}

func (c *chat) tick() error {
	if c.Tick == nil {
		return nil
	}

	return stopping(c.Tick())
}

// converse runs the reply. What it did is returned with a failure too, so it can be
// remembered.
func converse(outer context.Context, c chat) (*turnTaken, error) {
	ctx, cancel := context.WithDeadline(outer, c.Until)
	defer cancel()
	config, name, path, headers, err := streamedBy(ctx, c.streaming)
	if err != nil {
		return nil, stopping(err)
	}
	taken := &turnTaken{provider: name, model: c.Model, decisions: c.Decisions}
	// first are the steps up to an answer that is being written again.
	var first []*takenStep
	failed := func(err error) (*turnTaken, error) {
		if first != nil {
			// The answer there was is better than none.
			taken.steps = first
			c.Restore()
			if outer.Err() == nil && !errors.Is(err, errCancelled) {
				return taken, nil
			}
		}
		var stopped stoppedBy
		if ctx.Err() != nil && outer.Err() == nil && !errors.As(err, &stopped) {
			err = errOutOfTime
		}
		taken.failure = err
		if len(taken.steps) > 0 {
			taken.model = taken.steps[len(taken.steps)-1].Model
		} else {
			taken.model = c.Model
		}

		return taken, err
	}
	messages := c.Messages
	if c.Decisions == nil {
		messages = settled(messages, len(messages))
	} else {
		messages = settled(messages, latestTurn(messages))
		results, goesOn, err := c.decided(ctx)
		if err != nil {
			return failed(err)
		}
		if last := len(messages) - 1; last >= 0 && messages[last].Role == roleTool {
			joined := messages[last]
			joined.Results = append(slices.Clone(joined.Results), results...)
			messages = append(slices.Clone(messages[:last]), joined)
		} else {
			messages = append(slices.Clone(messages), chatMessage{Role: roleTool, Results: results})
		}
		if err := c.Answered(ctx, results); err != nil {
			return failed(err)
		}
		for range results {
			if err := c.tick(); err != nil {
				return failed(err)
			}
		}
		if !goesOn {
			return taken, nil
		}
	}
	// What the callbacks refuse is the reply's own stop, not the provider's failure.
	told := c.streaming
	if c.Step != nil {
		told.Step = func() error { return stopping(c.Step()) }
	}
	if c.Text != nil {
		told.Text = func(message, delta string) error { return stopping(c.Text(message, delta)) }
	}
	told.Tick = c.tick

	for step := 0; step < c.MaxSteps; step++ {
		input, err := providerMessages(ctx, c.Provider, c.Instructions, stateless(config), messages)
		if err != nil {
			return failed(err)
		}
		var body *php.Object
		if c.Provider == "anthropic" {
			body = anthropicStreamBody(told, input)
		} else {
			body = openAIStreamBody(config, told, input)
		}
		result, err := streamStep(ctx, told, name, config.URL+path, headers, body)
		if err != nil {
			return failed(err)
		}
		done := &takenStep{stepResult: *result}
		taken.steps = append(taken.steps, done)
		taken.usage = taken.usage.add(result.Usage)
		if result.StartModel != "" {
			taken.model = result.StartModel
		}
		note, err := c.Spent(taken.usage)
		if err != nil {
			return failed(stopping(err))
		}
		if err := c.run(ctx, taken, done, step+1 >= c.MaxSteps); err != nil {
			return failed(err)
		}
		messages = append(slices.Clone(messages), chatMessage{Role: roleAssistant, Text: result.Text, Calls: result.Calls, Replay: result.Replay})
		if len(done.Results) > 0 {
			messages = append(messages, chatMessage{Role: roleTool, Results: done.Results, Note: note})
		}
		if c.Ended() {
			break
		}
		if len(taken.pending) > 0 {
			if err := c.tick(); err != nil {
				return failed(err)
			}

			break
		}
		if len(done.Results) == 0 && result.Finish != finishContinue {
			if c.Recheck == nil {
				break
			}
			if first != nil && strings.TrimSpace(result.Text) == "" {
				return failed(nil)
			}
			note, err := c.Recheck(messages, first == nil && step+1 < c.MaxSteps)
			if err != nil {
				return failed(stopping(err))
			}
			if note == "" {
				return taken, nil
			}
			first = taken.steps
			taken.steps = slices.Clone(taken.steps[:len(taken.steps)-1])
			messages = append(messages, chatMessage{Role: roleUser, Text: note})
		}
	}
	if first != nil && len(taken.pending) == 0 && !c.Ended() {
		// The steps ran out before the answer was written again.
		return failed(nil)
	}

	return taken, nil
}

// renamedTools are tools an earlier release had, with the one that does it now: the model
// may call one it remembers from the conversation.
var renamedTools = map[string]string{"save_dashboard": draftDashboardTool}

// run runs the tools a step called: one that needs a person waits, and none runs after
// the last step.
func (c *chat) run(ctx context.Context, taken *turnTaken, step *takenStep, final bool) error {
	if step.Finish != finishToolCalls {
		return nil
	}
	var ready []toolCall
	for _, call := range step.Calls {
		handler := toolNamed(c.Tools, call.Name)
		switch {
		case handler != nil && handler.Approval:
			taken.pending = append(taken.pending, call)
		case handler == nil && !final && renamedTools[call.Name] == "":
			return &Failure{message: "Tool [" + call.Name + "] not found."}
		default:
			ready = append(ready, call)
		}
	}
	for _, call := range ready {
		outcome := toolOutcome{Call: call, Result: maxStepsReached, Failed: true}
		if now := renamedTools[call.Name]; !final && now != "" {
			outcome.Result = "There is no tool named " + call.Name + " any more. Use " + now + "."
		} else if !final {
			answer, err := toolNamed(c.Tools, call.Name).Handle(ctx, call.Arguments)
			if err != nil {
				return err
			}
			outcome = toolOutcome{Call: call, Result: answer}
		}
		step.Results = append(step.Results, outcome)
	}
	for range step.Results {
		if err := c.tick(); err != nil {
			return err
		}
	}

	return nil
}

// refusalError is a refusal as the exception PHP threw: its message.
func refusalError(answer *web.Response) error {
	decoded, _ := php.Decode(answer.Body)

	return errors.New(rules.String(lookup(decoded, "message")))
}
