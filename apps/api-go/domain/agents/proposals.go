package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/domain/access"
	"app/domain/authorization"
	"app/domain/dashboards"
	"app/support/php"
)

// Proposals (spec 004 FR-028 to FR-030, data-model §6–7): what an agent prepares is
// kept as a proposal in a group, and changes nothing until the group's person applies
// it in the portal. The store is the Go build's alone (ADR-060); `dashboard` is the only
// kind it prepares so far.

const (
	// proposalsPerGroup is the most open proposals one group holds.
	proposalsPerGroup = 100
	// proposalDays is how long a proposal stays open.
	proposalDays = 7
	// kindDashboard is a new dashboard, or a change to one.
	kindDashboard = "dashboard"
)

// proposalGroup is one row of agent_proposal_groups, with the agent that prepared it.
type proposalGroup struct {
	ID             int64
	UUID           string
	ConnectionID   *int64
	OrganizationID int64
	UserID         int64
	Title          string
	Status         string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Agent          *string
}

const groupColumns = `select g.id, g.uuid::text as uuid, g.agent_connection_id as connection_id, g.organization_id, g.user_id, g.title, g.status,
	g.created_at, g.updated_at, c.name as agent
	from public.agent_proposal_groups g
	left join public.agent_connections a on a.id = g.agent_connection_id
	left join public.oauth_clients c on c.id = a.oauth_client_id `

// proposal is one row of agent_proposals.
type proposal struct {
	ID           int64
	UUID         string
	GroupID      int64
	Kind         string
	TargetUUID   *string
	BaseRevision *int64
	Summary      string
	Payload      string
	Before       *string
	Diagnostics  string
	ContentHash  string
	Status       string
	AppliedBy    *int64
	AppliedAt    *time.Time
	Result       *string
	ExpiresAt    time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

const proposalColumns = `select p.id, p.uuid::text as uuid, p.agent_proposal_group_id as group_id, p.kind, p.target_uuid::text as target_uuid, p.base_revision,
	p.summary, p.payload::text as payload, p.before::text as before, p.diagnostics::text as diagnostics, p.content_hash, p.status,
	p.applied_by_user_id as applied_by, p.applied_at, p.result::text as result, p.expires_at, p.created_at, p.updated_at
	from public.agent_proposals p `

// diagnostic is one finding of a proposal's check.
type diagnostic struct {
	Severity string `json:"severity"`
	Path     string `json:"path"`
	Message  string `json:"message"`
}

func blocking(diagnostics []diagnostic) bool {
	for _, each := range diagnostics {
		if each.Severity == "error" {
			return true
		}
	}

	return false
}

// draft is a proposal about to be stored.
type draft struct {
	kind         string
	target       *string
	baseRevision *int64
	summary      string
	payload      *php.Object
	diagnostics  []diagnostic
	// subject is what a newer proposal in the group replaces it by: the target, the
	// copied device or the new dashboard's name.
	subject string
}

// subjectOf is the key a proposal is superseded by (data-model §7).
func subjectOf(kind string, target *string, payload php.Value) string {
	if target != nil {
		return kind + ":target:" + *target
	}
	object, _ := php.ObjectOf(payload)
	if copied, _ := php.ObjectOf(object.Values["copy_of"]); copied != nil {
		if device, isText := copied.Values["device_uuid"].(string); isText {
			return kind + ":copy:" + device
		}
	}
	name, _ := object.Values["name"].(string)

	return kind + ":name:" + strings.ToLower(strings.TrimSpace(name))
}

// contentHash is the SHA-256 of the canonical JSON (keys sorted) of the kind, the
// target, the base revision and the payload.
func contentHash(kind string, target *string, base *int64, payload []byte) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(map[string]any{"kind": kind, "target_uuid": target, "base_revision": base, "payload": decoded})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)

	return hex.EncodeToString(sum[:]), nil
}

// errGroupFull is a group that holds proposalsPerGroup open proposals already.
var errGroupFull = errors.New("group full")

// openGroup is the group a prepare call adds to: the one named, when it is the person's
// in this organization, or a new one titled as the agent asked. nil without an error
// when the one named is none of theirs.
func openGroup(ctx context.Context, call *agentCall, groupUUID, title string) (*proposalGroup, error) {
	if groupUUID != "" {
		found, err := db.Select[proposalGroup](ctx, groupColumns+`where g.uuid::text = ? and g.organization_id = ? and g.user_id = ? limit 1`,
			strings.ToLower(groupUUID), call.organizationID, call.user.ID)
		if err != nil || len(found) == 0 {
			return nil, err
		}

		return &found[0], nil
	}
	now := date.Now(ctx).UTC().Truncate(time.Second)
	made, err := db.SelectOne[struct{ UUID string }](ctx, `
		insert into public.agent_proposal_groups (uuid, agent_connection_id, organization_id, user_id, title, status, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, ?, 'open', ?, ?) returning uuid::text as uuid`,
		call.connection, call.organizationID, call.user.ID, title, now, now)
	if err != nil {
		return nil, err
	}
	found, err := db.Select[proposalGroup](ctx, groupColumns+`where g.uuid::text = ?`, made.UUID)
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// prepare stores drafts in the group, each superseding the open proposal of the group
// with the same subject, in one transaction: all of them, or none when the group would
// hold more than proposalsPerGroup open proposals. It answers their UUIDs in order.
func prepare(ctx context.Context, group *proposalGroup, drafts []draft) ([]string, error) {
	var made []string
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from public.agent_proposal_groups where id = ? for update`, group.ID); err != nil {
			return err
		}
		if err := expire(ctx, group.ID); err != nil {
			return err
		}
		open, err := db.Select[struct {
			ID         int64
			Kind       string
			TargetUUID *string
			Payload    string
		}](ctx, `select id, kind, target_uuid::text as target_uuid, payload::text as payload from public.agent_proposals
			where agent_proposal_group_id = ? and status = 'open'`, group.ID)
		if err != nil {
			return err
		}
		subjects := map[string]bool{}
		for _, each := range drafts {
			subjects[each.subject] = true
		}
		var superseded []int64
		for _, each := range open {
			payload, _ := php.Decode([]byte(each.Payload))
			if subjects[subjectOf(each.Kind, each.TargetUUID, payload)] {
				superseded = append(superseded, each.ID)
			}
		}
		if len(open)-len(superseded)+len(drafts) > proposalsPerGroup {
			return errGroupFull
		}
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if len(superseded) > 0 {
			if _, err := db.Exec(ctx, `update public.agent_proposals set status = 'superseded', updated_at = ? where id = any(?::bigint[])`, now, superseded); err != nil {
				return err
			}
		}
		for _, each := range drafts {
			payload := php.Encode(each.payload)
			hash, err := contentHash(each.kind, each.target, each.baseRevision, payload)
			if err != nil {
				return err
			}
			diagnostics := each.diagnostics
			if diagnostics == nil {
				diagnostics = []diagnostic{}
			}
			found, err := json.Marshal(diagnostics)
			if err != nil {
				return err
			}
			row, err := db.SelectOne[struct{ UUID string }](ctx, `
				insert into public.agent_proposals (uuid, agent_proposal_group_id, kind, target_uuid, base_revision, summary, payload, diagnostics, content_hash, status, expires_at, created_at, updated_at)
				values (gen_random_uuid(), ?, ?, ?::uuid, ?, ?, ?::jsonb, ?::jsonb, ?, 'open', ?, ?, ?) returning uuid::text as uuid`,
				group.ID, each.kind, each.target, each.baseRevision, each.summary, string(payload), string(found), hash, now.AddDate(0, 0, proposalDays), now, now)
			if err != nil {
				return err
			}
			made = append(made, row.UUID)
		}
		_, err = db.Exec(ctx, `update public.agent_proposal_groups set status = 'open', updated_at = ? where id = ?`, now, group.ID)

		return err
	})

	return made, err
}

// expire turns the group's open proposals that are past their seven days, or whose
// dashboard moved past their base revision or was archived, into expired ones, and
// marks the group done when nothing in it is open.
func expire(ctx context.Context, group int64) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if _, err := db.Exec(ctx, `
		update public.agent_proposals p set status = 'expired', updated_at = ?
		 where p.agent_proposal_group_id = ? and p.status = 'open'
		   and (p.expires_at <= ? or (p.kind = 'dashboard' and p.target_uuid is not null and not exists (
		        select 1 from public.dashboards d where d.uuid = p.target_uuid and d.revision = p.base_revision and d.archived_at is null)))`,
		now, group, now); err != nil {
		return err
	}

	return settle(ctx, group)
}

// settle marks the group done when nothing in it is open.
func settle(ctx context.Context, group int64) error {
	_, err := db.Exec(ctx, `
		update public.agent_proposal_groups g set status = case when exists (
		       select 1 from public.agent_proposals p where p.agent_proposal_group_id = g.id and p.status = 'open') then 'open' else 'done' end
		 where g.id = ?`, group)

	return err
}

// refusal is why applying a proposal stopped: the HTTP status and the message.
type refusal struct {
	status  int
	message string
}

func (r *refusal) Error() string { return r.message }

// applied is a proposal applied: what it made or changed.
type applied struct {
	UUID   string
	Result php.Value
}

// applyOne applies one open proposal of the group for the person, checking again
// everything a hand-made change would need. An applied proposal answers its result
// again. A refusal comes back as *refusal.
func applyOne(ctx context.Context, in *access.Context, group *proposalGroup, uuid, hash, portalURL string) (*applied, error) {
	var done *applied
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := expire(ctx, group.ID); err != nil {
			return err
		}
		found, err := db.Select[proposal](ctx, proposalColumns+`where p.agent_proposal_group_id = ? and p.uuid::text = ? for update`, group.ID, strings.ToLower(uuid))
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return &refusal{http.StatusNotFound, ""}
		}
		row := found[0]
		if row.Status == "applied" {
			result, _ := php.Decode([]byte(stringOr(row.Result, "null")))
			done = &applied{UUID: row.UUID, Result: result}

			return nil
		}
		switch row.Status {
		case "expired":
			return &refusal{http.StatusConflict, "This proposal has expired, or what it changes has changed since. Ask the agent for a new one."}
		case "superseded":
			return &refusal{http.StatusConflict, "A newer proposal in this review replaces this one."}
		case "discarded":
			return &refusal{http.StatusConflict, "This proposal was discarded."}
		}
		if hash != row.ContentHash {
			return &refusal{http.StatusConflict, "This proposal is not the one you reviewed. Reload the review."}
		}
		var diagnostics []diagnostic
		_ = json.Unmarshal([]byte(row.Diagnostics), &diagnostics)
		if blocking(diagnostics) {
			return &refusal{http.StatusUnprocessableEntity, "This proposal has errors and cannot be applied. Ask the agent to fix them."}
		}
		result, err := applyDashboard(ctx, in, row, portalURL)
		if err != nil {
			return err
		}
		stored := php.Encode(result)
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if _, err := db.Exec(ctx, `update public.agent_proposals set status = 'applied', applied_by_user_id = ?, applied_at = ?, result = ?::jsonb, updated_at = ? where id = ?`,
			in.User.ID, now, string(stored), now, row.ID); err != nil {
			return err
		}
		done = &applied{UUID: row.UUID, Result: result}

		return settle(ctx, group.ID)
	})
	if err != nil {
		return nil, err
	}

	return done, nil
}

// applyDashboard saves a dashboard proposal as the person: a new dashboard needs
// Dashboard.create, a change the edit ability at the base revision, and both
// Device.view and the check a portal save makes, run again now.
func applyDashboard(ctx context.Context, in *access.Context, row proposal, portalURL string) (php.Value, error) {
	if !in.Can(authorization.DeviceView) {
		return nil, &refusal{http.StatusForbidden, ""}
	}
	decoded, _ := php.Decode([]byte(row.Payload))
	payload, _ := php.ObjectOf(decoded)
	document := documentOf(payload)
	var board *dashboards.Board
	if row.TargetUUID != nil {
		var err error
		if board, err = dashboards.Find(ctx, in, *row.TargetUUID); err != nil {
			return nil, err
		}
		if board == nil {
			return nil, &refusal{http.StatusConflict, "The dashboard this proposal changes is gone."}
		}
		if !board.CanEdit {
			return nil, &refusal{http.StatusForbidden, ""}
		}
		document.Set("revision", php.Int(*row.BaseRevision))
	} else if !in.Can(authorization.DashboardCreate) {
		return nil, &refusal{http.StatusForbidden, ""}
	}
	checked, problems, err := dashboards.Check(ctx, in.OrganizationID, document, board != nil)
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		return nil, &refusal{http.StatusUnprocessableEntity, "The dashboard no longer passes its check: " + problems[0].Message}
	}
	uuid := ""
	if board != nil {
		checked.Delete("revision")
		if err := dashboards.UpdateFor(ctx, in, board.ID, checked, *row.BaseRevision, dashboards.AgentOrigin); errors.Is(err, dashboards.ErrChanged) {
			return nil, &refusal{http.StatusConflict, "The dashboard changed after this proposal was prepared. Ask the agent for a new one."}
		} else if err != nil {
			return nil, err
		}
		uuid = board.UUID
	} else {
		checked.Delete("revision")
		if uuid, err = dashboards.CreateFor(ctx, in, checked, dashboards.AgentOrigin); err != nil {
			return nil, err
		}
	}

	return ordered("dashboard_uuid", uuid, "portal_url", strings.TrimRight(portalURL, "/")+"/organizations/"+in.OrganizationUUID+"/dashboards/"+uuid), nil
}

// documentOf is the dashboard document a payload carries.
func documentOf(payload *php.Object) *php.Object {
	document := php.NewObject()
	for _, key := range []string{"name", "widgets", "layouts", "defaults", "tags", "folder"} {
		if value, found := payload.Get(key); found {
			document.Set(key, value)
		}
	}

	return document
}

// discard turns open proposals of the group into discarded ones: the one named, or all
// when uuid is "".
func discard(ctx context.Context, group *proposalGroup, uuid string) (bool, error) {
	found := true
	err := db.Transaction(ctx, func(ctx context.Context) error {
		now := date.Now(ctx).UTC().Truncate(time.Second)
		if uuid != "" {
			rows, err := db.Select[int](ctx, `select 1 from public.agent_proposals where agent_proposal_group_id = ? and uuid::text = ?`, group.ID, strings.ToLower(uuid))
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				found = false

				return nil
			}
			if _, err := db.Exec(ctx, `update public.agent_proposals set status = 'discarded', updated_at = ? where agent_proposal_group_id = ? and uuid::text = ? and status = 'open'`,
				now, group.ID, strings.ToLower(uuid)); err != nil {
				return err
			}
		} else if _, err := db.Exec(ctx, `update public.agent_proposals set status = 'discarded', updated_at = ? where agent_proposal_group_id = ? and status = 'open'`, now, group.ID); err != nil {
			return err
		}

		return settle(ctx, group.ID)
	})

	return found, err
}

func stringOr(value *string, otherwise string) string {
	if value == nil {
		return otherwise
	}

	return *value
}
