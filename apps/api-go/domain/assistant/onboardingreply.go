package assistant

import (
	"context"
	"strings"

	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/adapters"
	"app/domain/profiles"
	"app/support/php"
	"app/support/rules"
)

// What the device onboarding assistant is given of the workspace (OnboardingAssistant),
// never secrets, credentials or a webhook's secret value.

// onboardingInstructions is OnboardingAssistant::instructions.
func (a *workspaceReply) onboardingInstructions(ctx context.Context, c *conversation, brand string) (string, error) {
	data, err := a.onboardingContext(ctx, c)
	if err != nil {
		return "", err
	}

	return strings.ReplaceAll(onboardingPrompt, "IoT OS", brand) + "\n\nAuthorized onboarding context:\n" + php.EncodeFlags(data, true, false), nil
}

// boundAdapter is the conversation's data source, or nil.
func boundAdapter(ctx context.Context, c *conversation) (*adapters.Source, error) {
	if c.DeviceAdapterID == nil {
		return nil, nil
	}

	return adapters.SourceByID(ctx, *c.DeviceAdapterID)
}

// onboardingContext is OnboardingAssistant::context.
func (a *workspaceReply) onboardingContext(ctx context.Context, c *conversation) (*php.Object, error) {
	state := decoded(c.OnboardingState)
	chosen, err := a.selected(ctx)
	if err != nil {
		return nil, err
	}
	sources := php.List{}
	for i := range chosen {
		sources = append(sources, chosen[i].view())
	}
	var draft php.Value
	if id := profileOf(c); id != nil {
		if draft, err = profiles.ProposalSnapshot(ctx, id); err != nil {
			return nil, err
		}
	}
	saved, err := adapters.Servers(ctx, c.OrganizationID, 20)
	if err != nil {
		return nil, err
	}
	connections := php.List{}
	for _, one := range saved {
		connections = append(connections, object("uuid", one.UUID, "name", one.Name, "endpoint_url", one.EndpointURL, "state", one.State))
	}
	data := object("organization", access.In(ctx).OrganizationName, "webhooks_available", adapters.WebhooksOffered(ctx),
		"onboarding", object("path", lookup(state, "path"), "source_type", lookup(state, "source_type"),
			"questions", orList(lookup(state, "questions")), "answers", lastOf(lookup(state, "answers"), 40)),
		"sources", sources, "profile_draft", draft, "firmware_targets", firmwareTargets(ctx), "opcua_connections", connections, "adapter", nil)
	adapter, err := boundAdapter(ctx, c)
	if err != nil {
		return nil, err
	}
	var shown *php.Object
	if adapter != nil {
		if shown, err = adapterContext(ctx, c, adapter); err != nil {
			return nil, err
		}
		data.Set("adapter", shown)
	}
	if len(php.EncodeFlags(data, false, false)) > maxContextCharacters {
		summary, err := profileOnly(ctx, c, "uuid", "name", "draft_revision")
		if err != nil {
			return nil, err
		}
		data.Set("profile_draft", summary)
		if shown != nil {
			shown.Set("fixtures", php.List{})
			shown.Set("samples_saved", savedSamples(adapter.Fixtures, 60))
			shown.Set("code", runes(adapter.Code, 4000))
		}
	}

	return data, nil
}

func adapterContext(ctx context.Context, c *conversation, adapter *adapters.Source) (*php.Object, error) {
	summary, err := adapter.Summary(ctx)
	if err != nil {
		return nil, err
	}
	current, err := adapter.Revision(ctx)
	if err != nil {
		return nil, err
	}
	var revision php.Value
	if current != nil {
		revision = php.Int(current.Revision)
	}
	pending, err := pendingProposals(ctx, c, adapter)
	if err != nil {
		return nil, err
	}

	return object("uuid", adapter.UUID, "name", adapter.Name, "draft_revision", adapter.DraftRevision, "revision", revision, "status", adapter.Status,
		"source", adapter.Source, "code", adapter.Code, "fixtures", firstOf(adapter.Fixtures, 2), "fixture_count", len(adapter.Fixtures), "fixture_limit", maxFixtures,
		"samples_saved", savedSamples(adapter.Fixtures, 160), "pending_proposals", pending, "checklist", summary.Values["checklist"],
		"source_state", summary.Values["source_state"], "parameters", reportedParameters(adapter.Artifact.DefinitionValue(), 100, true)), nil
}

func firstOf(list php.List, n int) php.List {
	if len(list) > n {
		return list[:n]
	}
	if list == nil {
		return php.List{}
	}

	return list
}

// reportedParameters are the readings a device type's devices report themselves.
func reportedParameters(definition php.Value, limit int, labelled bool) php.List {
	out := php.List{}
	for _, parameter := range values(lookup(definition, "parameters")) {
		if !rules.Truthy(lookup(parameter, "reports_state")) || lookup(parameter, "kind") == "derived" {
			continue
		}
		if len(out) == limit {
			break
		}
		one := object("key", lookup(parameter, "key"))
		if labelled {
			one.Set("label", lookup(parameter, "label"))
		}
		one.Set("data_type", lookup(parameter, "data_type"))
		one.Set("unit", lookup(parameter, "unit"))
		out = append(out, one)
	}

	return out
}

// savedSamples is OnboardingProposals::savedSamples: the samples numbered from 1 as
// remove_fixtures names them, each with its topic and the start of its payload.
func savedSamples(fixtures php.List, characters int) php.List {
	out := php.List{}
	for i, fixture := range fixtures {
		payload := lookup(fixture, "payload")
		if payload == nil {
			payload = lookup(fixture, "payload_base64")
		}
		out = append(out, object("n", i+1, "topic", lookup(fixture, "topic"), "payload", runes(php.EncodeFlags(payload, true, false), characters)))
	}

	return out
}

// pendingProposals is OnboardingProposals::pending: the conversation's proposals that
// wait for the person. A change made against an older draft cannot apply.
func pendingProposals(ctx context.Context, c *conversation, adapter *adapters.Source) (php.List, error) {
	rows, err := db.Select[adapterProposalRow](ctx, `select `+adapterProposalColumns+` where conversation_id = ?::uuid and `+ofSubject+` and status = 'pending' order by created_at, id limit 20`, c.ID, c.SubjectID)
	if err != nil {
		return nil, err
	}
	out := php.List{}
	for _, p := range rows {
		current := p.DraftRevision == nil && adapter == nil || p.DraftRevision != nil && adapter != nil && *p.DraftRevision == adapter.DraftRevision
		out = append(out, object("uuid", p.UUID, "kind", p.Kind, "summary", runes(p.Summary, 200), "draft_revision", p.DraftRevision,
			"outdated", p.Kind == "change" && !current, "adds_fixtures", len(listOf(p.Fixtures)), "removes_fixtures", len(listOf(p.RemovedFixtures))))
	}

	return out, nil
}
