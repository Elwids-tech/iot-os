package assistant

import (
	"context"
	"time"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/access"
	"app/support/api"
	"app/support/php"
)

// The subjects of a conversation (spec 045, ADR-067): each profile, onboarding,
// automation or general question a conversation works on is one, with its own target,
// state and remembered messages. The specialist assistants see a conversation through
// one subject, as if it were about nothing else: `conversation` is that view, and the
// subject a reply or a proposal belongs to is written on it.
//
// The first subject of a conversation takes the conversation's own id, so making it
// twice makes it once. Until the columns of assistant_conversations the subjects replace
// are dropped (after PR 5), each write to a subject is mirrored there, and a
// conversation an older release made gets its subject when it is next opened.

// scopeColumn is a subject's kind as today's portal and the specialists name it.
const scopeColumn = `case s.kind when 'general' then 'help' else s.kind end`

// kindOf is the kind of subject a scope is.
func kindOf(scope string) string {
	if scope == "help" {
		return "general"
	}

	return scope
}

// latestSubject is the subject a conversation last worked on.
const latestSubject = `(select l.id from public.assistant_subjects l where l.conversation_id = c.id order by l.last_used_at desc, l.created_at desc, l.id desc limit 1)`

// ofSubject is the rows of a subject, with those an older release wrote without one.
const ofSubject = `(subject_id = ?::uuid or subject_id is null)`

// conversation is a conversation seen through one of its subjects, with the records the
// subject names.
type conversation struct {
	ID                   string
	OrganizationID       int64
	UserID               int64
	Title                string
	TitledByPerson       bool
	SharePage            bool
	UpdatedAt            *time.Time
	SubjectID            string
	Scope                string
	HadTarget            bool
	LastUsedAt           *time.Time
	OnboardingState      *string
	SDKConversationID    *string
	DeviceProfileID      *int64
	ProfileUUID          *string
	ProfileName          *string
	ProfileOrganization  *int64
	AutomationWorkflowID *int64
	WorkflowUUID         *string
	WorkflowName         *string
	WorkflowOrganization *int64
	DeviceAdapterID      *int64
	AdapterUUID          *string
	AdapterName          *string
	AdapterOrganization  *int64
	DashboardID          *int64
	DashboardUUID        *string
	DashboardName        *string
	ReportID             *int64
	ReportUUID           *string
	ReportName           *string
}

const conversationColumns = `c.id::text as id, c.organization_id, c.user_id, c.title, c.titled_by_person, c.share_page, c.updated_at,
	s.id::text as subject_id, ` + scopeColumn + ` as scope, s.had_target, s.last_used_at, s.state::text as onboarding_state,
	s.sdk_conversation_id::text as sdk_conversation_id, s.device_profile_id, s.automation_workflow_id, s.device_adapter_id, s.dashboard_id, s.report_id,
	p.uuid::text as profile_uuid, p.name as profile_name, p.organization_id as profile_organization,
	w.uuid::text as workflow_uuid, w.name as workflow_name, w.organization_id as workflow_organization,
	d.uuid::text as adapter_uuid, d.name as adapter_name, d.organization_id as adapter_organization,
	b.uuid::text as dashboard_uuid, b.name as dashboard_name, m.uuid::text as report_uuid, m.title as report_name
	from public.assistant_conversations c
	join public.assistant_subjects s on s.conversation_id = c.id
	left join public.device_profiles p on p.id = s.device_profile_id and p.deleted_at is null
	left join public.automation_workflows w on w.id = s.automation_workflow_id
	left join public.device_adapters d on d.id = s.device_adapter_id
	left join public.dashboards b on b.id = s.dashboard_id and b.organization_id = c.organization_id
	left join public.reports m on m.id = s.report_id and m.organization_id = c.organization_id`

func conversations(ctx context.Context, where string, args ...any) ([]conversation, error) {
	return db.Select[conversation](ctx, `select `+conversationColumns+` `+where, args...)
}

// conversationByID is the conversation through the subject it last worked on.
func conversationByID(ctx context.Context, id string) (*conversation, error) {
	return conversationAbout(ctx, id, nil)
}

// conversationAbout is the conversation through one of its subjects: the named one, or
// the one it last worked on. A reply or proposal an older release wrote names none.
func conversationAbout(ctx context.Context, id string, subject *string) (*conversation, error) {
	where, args := `where c.id = ?::uuid and s.id = `+latestSubject, []any{id}
	if subject != nil {
		where, args = `where c.id = ?::uuid and s.id = ?::uuid`, []any{id, *subject}
	}
	found, err := conversations(ctx, where, args...)
	if err == nil && len(found) == 0 && subject == nil {
		if err = adopt(ctx, id); err == nil {
			found, err = conversations(ctx, where, args...)
		}
	}
	if err != nil || len(found) == 0 {
		return nil, err
	}

	return &found[0], nil
}

// again is the same view of the conversation as it is now, or nil when it is gone.
func (c *conversation) again(ctx context.Context) (*conversation, error) {
	return conversationAbout(ctx, c.ID, &c.SubjectID)
}

// locked is the same view under the conversation's lock, which whoever changes one of its
// subjects or proposals takes first. The lock is a statement of its own: a query that
// waited for a row reads the tables it joins as they were before it waited.
func (c *conversation) locked(ctx context.Context) (*conversation, error) {
	if err := lockConversation(ctx, c.ID); err != nil {
		return nil, err
	}
	fresh, err := c.again(ctx)
	if err != nil || fresh == nil {
		return nil, cmpErr(err)
	}

	return fresh, nil
}

func lockConversation(ctx context.Context, id string) error {
	_, err := db.Exec(ctx, `select id from public.assistant_conversations where id = ?::uuid for update`, id)

	return err
}

// throughEach is the conversation through each of its subjects, the first one first.
func throughEach(ctx context.Context, id string) ([]conversation, error) {
	return conversations(ctx, `where c.id = ?::uuid order by s.created_at, s.id <> c.id, s.id`, id)
}

// adopt gives a conversation an older release made its subject, from the columns that
// release writes, and that subject its replies and proposals.
func adopt(ctx context.Context, id string) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		made, err := db.Exec(ctx, `insert into public.assistant_subjects (id, conversation_id, kind, device_profile_id, device_adapter_id, automation_workflow_id,
				had_target, state, sdk_conversation_id, last_used_at, created_at, updated_at)
			select c.id, c.id, case when c.scope in ('onboarding', 'automation') then c.scope when c.scope = 'help' then 'general' else 'profile' end,
				c.device_profile_id, c.device_adapter_id, c.automation_workflow_id,
				coalesce(c.device_profile_id, c.device_adapter_id, c.automation_workflow_id) is not null, c.onboarding_state, c.sdk_conversation_id,
				coalesce(c.updated_at, c.created_at, ?), c.created_at, c.updated_at
			from public.assistant_conversations c where c.id = ?::uuid and not exists (select 1 from public.assistant_subjects s where s.conversation_id = c.id)
			on conflict do nothing`, date.Now(ctx).UTC(), id)
		if err != nil {
			return err
		}
		if rows, err := made.RowsAffected(); err != nil || rows == 0 {
			return err
		}
		for _, table := range []string{"assistant_runs", "assistant_proposals", "device_adapter_proposals"} {
			if _, err := db.Exec(ctx, `update public.`+table+` set subject_id = conversation_id where conversation_id = ?::uuid and subject_id is null`, id); err != nil {
				return err
			}
		}

		return nil
	})
}

// adoptAll is adopt for each of a person's conversations in an organization, before they
// are listed.
func adoptAll(ctx context.Context, organization, user int64) error {
	bare, err := db.Select[string](ctx, `select c.id::text from public.assistant_conversations c where c.organization_id = ? and c.user_id = ?
		and not exists (select 1 from public.assistant_subjects s where s.conversation_id = c.id)`, organization, user)
	if err != nil {
		return err
	}
	for _, id := range bare {
		if err := adopt(ctx, id); err != nil {
			return err
		}
	}

	return nil
}

// begin adds a subject to a conversation: the first takes the conversation's id.
func begin(ctx context.Context, c *conversation, first bool) error {
	c.SubjectID = c.ID
	if !first {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		c.SubjectID = id.String()
	}
	now := date.Now(ctx).UTC()
	c.HadTarget = c.DeviceProfileID != nil || c.DeviceAdapterID != nil || c.AutomationWorkflowID != nil || c.DashboardID != nil || c.ReportID != nil
	_, err := db.Exec(ctx, `insert into public.assistant_subjects (id, conversation_id, kind, device_profile_id, device_adapter_id, automation_workflow_id, dashboard_id, report_id,
			had_target, state, sdk_conversation_id, last_used_at, created_at, updated_at)
		values (?::uuid, ?::uuid, ?, ?, ?, ?, ?, ?, ?, ?::json, ?::uuid, ?, ?, ?)`, c.SubjectID, c.ID, kindOf(c.Scope), c.DeviceProfileID, c.DeviceAdapterID,
		c.AutomationWorkflowID, c.DashboardID, c.ReportID, c.HadTarget, c.OnboardingState, c.SDKConversationID, now, now.Truncate(time.Second), now.Truncate(time.Second))
	if err != nil {
		return err
	}

	return c.used(ctx)
}

// used makes this the subject the conversation last worked on, whatever the clock says.
func (c *conversation) used(ctx context.Context) error {
	_, err := db.Exec(ctx, `update public.assistant_subjects set last_used_at = greatest(?::timestamp, (select max(o.last_used_at) + interval '1 microsecond'
		from public.assistant_subjects o where o.conversation_id = ?::uuid and o.id <> ?::uuid)) where id = ?::uuid`,
		date.Now(ctx).UTC(), c.ID, c.SubjectID, c.SubjectID)

	return err
}

// mirror writes the subject to the columns of the conversation an older release reads.
// The conversation is touched when touch says so, or when its state or automation
// changed.
func (c *conversation) mirror(ctx context.Context, touch bool) error {
	_, err := db.Exec(ctx, `update public.assistant_conversations c set scope = `+scopeColumn+`, device_profile_id = s.device_profile_id,
			device_adapter_id = s.device_adapter_id, automation_workflow_id = s.automation_workflow_id, onboarding_state = s.state,
			sdk_conversation_id = s.sdk_conversation_id, updated_at = case when ? or c.onboarding_state::jsonb is distinct from s.state::jsonb
				or c.automation_workflow_id is distinct from s.automation_workflow_id then ? else c.updated_at end
		from public.assistant_subjects s where s.id = ?::uuid and c.id = s.conversation_id`,
		touch, date.Now(ctx).UTC().Truncate(time.Second), c.SubjectID)

	return err
}

// bindAdapter makes the data source a person chose, or made from a proposal, the one the
// work is about. A subject keeps the target it has, so another data source is another
// subject: one that was made for it, or a new one that goes on from this one's state and
// remembered messages.
func (c *conversation) bindAdapter(ctx context.Context, adapter int64) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	about := *c
	known, err := db.Select[string](ctx, `select id::text from public.assistant_subjects where conversation_id = ?::uuid and kind = 'onboarding' and device_adapter_id = ?`, c.ID, adapter)
	switch {
	case err != nil:
		return err
	case len(known) > 0:
		about.SubjectID = known[0]
	case c.DeviceAdapterID == nil && !c.removed():
		if _, err := db.Exec(ctx, `update public.assistant_subjects set device_adapter_id = ?, had_target = true, updated_at = ? where id = ?::uuid`, adapter, now, c.SubjectID); err != nil {
			return err
		}
	default:
		about.DeviceAdapterID = &adapter
		if err := begin(ctx, &about, false); err != nil {
			return err
		}
	}
	if err := about.used(ctx); err != nil {
		return err
	}

	return about.mirror(ctx, true)
}

// removed is whether the subject's target was deleted.
func (c *conversation) removed() bool {
	return c.HadTarget && c.ProfileUUID == nil && c.AdapterUUID == nil && c.WorkflowUUID == nil && c.DashboardUUID == nil && c.ReportUUID == nil
}

// target is what the subject is about as the API shows it, or null.
func (c *conversation) target() php.Value {
	for _, one := range [][2]*string{{c.AdapterUUID, c.AdapterName}, {c.WorkflowUUID, c.WorkflowName}, {c.DashboardUUID, c.DashboardName}, {c.ReportUUID, c.ReportName}, {c.ProfileUUID, c.ProfileName}} {
		if one[0] != nil {
			return object("uuid", one[0], "name", one[1])
		}
	}

	return nil
}

// subjectData is the subject as the API shows it. A person who may no longer use it sees
// that it is there and nothing it holds.
func (c *conversation) subjectData(allowed bool) *php.Object {
	var target, state php.Value
	if allowed {
		target, state = c.target(), decoded(c.OnboardingState)
	}

	return object("id", c.SubjectID, "kind", kindOf(c.Scope), "target", target, "removed", c.removed(), "allowed", allowed, "state", state,
		"last_used_at", api.TimeOrNull(c.LastUsedAt))
}

// owned is whether the conversation is the person's, in the organization: all that
// opening one asks for. What each subject asks for is allowed's.
func (c *conversation) owned(in *access.Context) *web.Response {
	if c.UserID != in.User.ID || c.OrganizationID != in.OrganizationID {
		return api.Message(404, "")
	}

	return nil
}
