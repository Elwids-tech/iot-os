package agents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/domain/dashboards"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// The review page's operations (contracts/portal-api.md, Go build only by ADR-060):
// the group's person reads a group, previews a dashboard proposal, and applies or
// discards proposals one at a time or all together. Anyone else, and any group of
// another organization, gets not found.

// reviewGroup is the path's group when it is the person's in this organization.
func reviewGroup(r *web.Request) (*access.Context, *proposalGroup, *web.Response) {
	ctx := r.Context()
	in := access.In(ctx)
	found, err := db.Select[proposalGroup](ctx, groupColumns+`where g.uuid::text = ? and g.organization_id = ? and g.user_id = ? limit 1`,
		strings.ToLower(r.PathValue("group")), in.OrganizationID, in.User.ID)
	if err != nil {
		r.Report(err)

		return in, nil, api.ServerError()
	}
	if len(found) == 0 {
		return in, nil, api.Message(http.StatusNotFound, "")
	}

	return in, &found[0], nil
}

// ReviewShow answers `GET .../agent-reviews/{group}` (`agentReview.show`): the group
// and its proposals, each dashboard one by its name, panels and devices rather than its
// document, so a group of a hundred copies stays small.
func ReviewShow(r *web.Request) *web.Response {
	in, group, refused := reviewGroup(r)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	if err := expire(ctx, group.ID); err != nil {
		return web.Fail(err)
	}
	shown, err := groupView(ctx, in, group)
	if err != nil {
		return web.Fail(err)
	}

	return phpJSON(http.StatusOK, ordered("data", shown))
}

func groupView(ctx context.Context, in *access.Context, group *proposalGroup) (*php.Object, error) {
	status, err := db.SelectOne[string](ctx, `select status from public.agent_proposal_groups where id = ?`, group.ID)
	if err != nil {
		return nil, err
	}
	rows, err := db.Select[proposal](ctx, proposalColumns+`where p.agent_proposal_group_id = ? order by p.id`, group.ID)
	if err != nil {
		return nil, err
	}
	// The devices the dashboards show, by name, read once.
	payloads := make([]*php.Object, len(rows))
	var named []string
	for i, row := range rows {
		decoded, _ := php.Decode([]byte(row.Payload))
		payloads[i], _ = php.ObjectOf(decoded)
		if payloads[i] == nil {
			payloads[i] = php.NewObject()
		}
		shown, err := dashboards.DevicesOf(payloads[i].Values["widgets"])
		if err != nil {
			return nil, err
		}
		named = append(named, shown...)
	}
	devices, err := dashboards.ParametersOf(ctx, in.OrganizationID, named)
	if err != nil {
		return nil, err
	}
	proposals := php.List{}
	for i, row := range rows {
		var found []diagnostic
		_ = json.Unmarshal([]byte(row.Diagnostics), &found)
		payload := payloads[i]
		shown, _ := dashboards.DevicesOf(payload.Values["widgets"])
		deviceList := php.List{}
		for _, uuid := range shown {
			var name php.Value
			if device, known := devices[uuid]; known {
				name = device.Name
			}
			deviceList = append(deviceList, ordered("uuid", uuid, "name", name))
		}
		panels := 0
		if widgets, ok := php.ObjectOf(payload.Values["widgets"]); ok {
			panels = len(widgets.Keys)
		}
		omitted := payload.Values["omitted_panels"]
		if omitted == nil {
			omitted = php.List{}
		}
		result, _ := php.Decode([]byte(stringOr(row.Result, "null")))
		var base php.Value
		if row.BaseRevision != nil {
			base = php.Int(*row.BaseRevision)
		}
		var target php.Value
		if row.TargetUUID != nil {
			target = *row.TargetUUID
		}
		proposals = append(proposals, ordered("uuid", row.UUID, "kind", row.Kind, "status", row.Status, "summary", row.Summary,
			"diagnostics", diagnosticList(found), "blocking", blocking(found), "waiting_for", nil, "content_hash", row.ContentHash,
			"created_at", api.Time(row.CreatedAt), "expires_at", api.Time(row.ExpiresAt), "applied_at", timeOrNull(row.AppliedAt), "result", result,
			"dashboard", ordered("uuid", target, "base_revision", base, "name", payload.Values["name"], "panels", php.Int(panels), "devices", deviceList,
				"copy_of", payload.Values["copy_of"], "omitted_panels", omitted)))
	}
	var agent php.Value
	if group.Agent != nil {
		agent = ordered("name", *group.Agent)
	}

	return ordered("uuid", group.UUID, "title", group.Title, "status", status, "agent", agent, "created_at", api.Time(group.CreatedAt),
		"untrusted", untrusted, "proposals", proposals), nil
}

// timeOrNull is api.Time for a column that may be empty.
func timeOrNull(at *time.Time) php.Value {
	if at == nil {
		return nil
	}

	return api.Time(*at)
}

// ProposalPreview answers `GET .../agent-reviews/{group}/proposals/{proposal}/preview`
// (`agentProposal.preview`): a dashboard proposal's document, for the portal to render
// read-only with live data.
func ProposalPreview(r *web.Request) *web.Response {
	_, group, refused := reviewGroup(r)
	if refused != nil {
		return refused
	}
	ctx := r.Context()
	found, err := db.Select[proposal](ctx, proposalColumns+`where p.agent_proposal_group_id = ? and p.uuid::text = ? and p.kind = 'dashboard'`,
		group.ID, strings.ToLower(r.PathValue("proposal")))
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 {
		return api.Message(http.StatusNotFound, "")
	}
	decoded, _ := php.Decode([]byte(found[0].Payload))
	payload, _ := php.ObjectOf(decoded)
	widgets, err := dashboards.Panels(payload.Values["widgets"])
	if err != nil {
		return web.Fail(err)
	}
	layouts := payload.Values["layouts"]
	if layouts == nil {
		layouts = php.NewObject()
	}
	tags := payload.Values["tags"]
	if tags == nil {
		tags = php.List{}
	}

	return phpJSON(http.StatusOK, ordered("data", ordered("name", payload.Values["name"], "widgets", widgets, "layouts", layouts,
		"defaults", payload.Values["defaults"], "tags", tags, "folder", payload.Values["folder"])))
}

// ProposalApply answers `POST .../agent-reviews/{group}/proposals/{proposal}/apply`
// (`agentProposal.apply`): one proposal applied, given the hash the person reviewed.
func ProposalApply(r *web.Request) *web.Response {
	in, group, refused := reviewGroup(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{{"content_hash", "required|string|size:64"}}); invalid.Any() {
		return invalid.Response()
	}
	done, err := applyOne(r.Context(), in, group, r.PathValue("proposal"), rules.String(fields.Values["content_hash"]), settings.From(r.Context()).Portal)
	if answer := refusalAnswer(err); answer != nil {
		return answer
	}
	if err != nil {
		return web.Fail(err)
	}

	return phpJSON(http.StatusOK, ordered("data", ordered("uuid", done.UUID, "status", "applied", "result", done.Result)))
}

// refusalAnswer is a refusal as the answer to give, or nil for any other error.
func refusalAnswer(err error) *web.Response {
	var refused *refusal
	if errors.As(err, &refused) {
		return api.Message(refused.status, refused.message)
	}

	return nil
}

// ReviewApply answers `POST .../agent-reviews/{group}/apply` (`agentReview.apply`): the
// proposals named, in the order given, each applied on its own, stopping at the first
// that fails. What was applied stays applied.
func ReviewApply(r *web.Request) *web.Response {
	in, group, refused := reviewGroup(r)
	if refused != nil {
		return refused
	}
	fields := input.JSON(r)
	if invalid := rules.Validate(fields, [][2]string{
		{"proposals", "required|array|min:1|max:" + strconv.Itoa(proposalsPerGroup)},
		{"proposals.*", "array:uuid,content_hash"},
		{"proposals.*.uuid", "required|uuid|distinct"},
		{"proposals.*.content_hash", "required|string|size:64"},
	}); invalid.Any() {
		return invalid.Response()
	}
	listed, _ := php.ObjectOf(fields.Values["proposals"])
	ctx := r.Context()
	done := php.List{}
	var failed php.Value
	for _, at := range listed.Keys {
		entry, _ := php.ObjectOf(listed.Values[at])
		uuid := rules.String(entry.Values["uuid"])
		result, err := applyOne(ctx, in, group, uuid, rules.String(entry.Values["content_hash"]), settings.From(ctx).Portal)
		if err != nil {
			var stopped *refusal
			if !errors.As(err, &stopped) {
				return web.Fail(err)
			}
			message := stopped.message
			if message == "" && stopped.status == http.StatusForbidden {
				message = "You do not have permission to apply this proposal."
			} else if message == "" {
				message = "Not found."
			}
			failed = ordered("uuid", strings.ToLower(uuid), "status", php.Int(stopped.status), "message", message)

			break
		}
		done = append(done, ordered("uuid", result.UUID, "result", result.Result))
	}

	return phpJSON(http.StatusOK, ordered("data", ordered("applied", done, "failed", failed)))
}

// ProposalDiscard answers `POST .../agent-reviews/{group}/proposals/{proposal}/discard`
// (`agentProposal.discard`).
func ProposalDiscard(r *web.Request) *web.Response {
	_, group, refused := reviewGroup(r)
	if refused != nil {
		return refused
	}
	found, err := discard(r.Context(), group, r.PathValue("proposal"))
	if err != nil {
		return web.Fail(err)
	}
	if !found {
		return api.Message(http.StatusNotFound, "")
	}

	return web.NoContent()
}

// ReviewDiscard answers `POST .../agent-reviews/{group}/discard` (`agentReview.discard`):
// every open proposal of the group discarded.
func ReviewDiscard(r *web.Request) *web.Response {
	_, group, refused := reviewGroup(r)
	if refused != nil {
		return refused
	}
	if _, err := discard(r.Context(), group, ""); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}
