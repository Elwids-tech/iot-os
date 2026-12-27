package assistant

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	"app/domain/access"
	"app/domain/branding"
	"app/domain/help"
	"app/support/php"
	"app/support/platformsettings"
	"go.laravel.com/date"
	"go.laravel.com/db"
)

// The reply's own stops: it was cancelled, it cost more than it held, or its time was up.
var (
	errCancelled = errors.New("assistant.cancelled")
	errRunBudget = errors.New("assistant.run_budget")
	errOutOfTime = errors.New("assistant.out_of_time")
)

// helpUnsupported is HelpAnswers::UNSUPPORTED.
const helpUnsupported = "The approved guides do not contain enough information to answer that question. You can read the related guides below or ask a more specific usage question."

// write is RunAssistant::handle: the worker takes the queued reply, writes it and
// settles what it cost.
func (j RunAssistant) write(ctx context.Context) error {
	found, err := db.Select[run](ctx, `select `+runColumns+` where id = ?::uuid`, j.Run)
	if err != nil || len(found) == 0 {
		return err
	}
	c, err := conversationAbout(ctx, found[0].ConversationID, found[0].SubjectID)
	if err != nil {
		return err
	}
	if c == nil {
		return nil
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

	return (&workspaceReply{automationReply{run: x, conversation: c}}).write(ctx)
}

// costOf is what the requests of a reply cost: each at the listed prices of the model, or
// of the dearest listed model of the active provider for one that is not listed.
func costOf(used usage, model string, resolved *Resolved) float64 {
	price, total := priceOf(model, resolved), 0.0
	for _, request := range used.requests() {
		total += price.cost(request)
	}

	return math.Round(total*1e6) / 1e6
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

// visibleAnswer is whether HelpAnswers::visible shows an earlier reply's answer.
func visibleAnswer(ctx context.Context, x *run) (bool, error) {
	if x.Used != nil {
		// What it looked up is not sent again once that is turned off (ADR-068).
		if on, err := readingsOn(ctx, access.In(ctx).OrganizationID); err != nil || !on {
			return false, err
		}
	}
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

// withoutLinks is an answer without its links and addresses, 10,000 characters at most.
func withoutLinks(answer string) string {
	return runes(helpLinks.ReplaceAllString(answer, "${1}"), 10000)
}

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
		answer = withoutLinks(answerText)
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

	return platformsettings.Effective(ctx).PlatformName, nil
}
