-- What an assistant conversation works on (spec 045, step 1; ADR-067): each profile,
-- onboarding, automation, dashboard or general question is a subject of its conversation,
-- with its own target, state and remembered messages. The columns of assistant_conversations
-- the subjects replace stay, and the application goes on writing them, so an older release
-- can serve this database.

create table public.assistant_subjects (
    id uuid primary key,
    conversation_id uuid not null references public.assistant_conversations (id) on delete cascade,
    kind varchar(16) not null constraint assistant_subjects_kind check (kind in ('general', 'profile', 'onboarding', 'automation', 'dashboard')),
    device_profile_id bigint references public.device_profiles (id) on delete set null,
    device_adapter_id bigint references public.device_adapters (id) on delete set null,
    automation_workflow_id bigint references public.automation_workflows (id) on delete set null,
    dashboard_id bigint references public.dashboards (id) on delete set null,
    -- True once a target was set, so a deleted target differs from none yet.
    had_target boolean default false not null,
    -- json and not jsonb: the automation editor compares its draft byte for byte.
    state json,
    sdk_conversation_id uuid,
    last_used_at timestamp(6) not null,
    created_at timestamp(0),
    updated_at timestamp(0)
);

create index assistant_subjects_conversation_id_last_used_at_index on public.assistant_subjects (conversation_id, last_used_at);
create unique index assistant_subjects_general_unique on public.assistant_subjects (conversation_id) where kind = 'general';
create unique index assistant_subjects_profile_unique on public.assistant_subjects (conversation_id, device_profile_id) where kind = 'profile';
create unique index assistant_subjects_onboarding_unique on public.assistant_subjects (conversation_id, device_adapter_id) where kind = 'onboarding';
create unique index assistant_subjects_automation_unique on public.assistant_subjects (conversation_id, automation_workflow_id) where kind = 'automation';
create unique index assistant_subjects_dashboard_unique on public.assistant_subjects (conversation_id, dashboard_id) where kind = 'dashboard';
-- Deleting a target clears it from its subjects.
create index assistant_subjects_device_profile_id_index on public.assistant_subjects (device_profile_id);
create index assistant_subjects_device_adapter_id_index on public.assistant_subjects (device_adapter_id);
create index assistant_subjects_automation_workflow_id_index on public.assistant_subjects (automation_workflow_id);
create index assistant_subjects_dashboard_id_index on public.assistant_subjects (dashboard_id);

alter table public.assistant_conversations
    add column share_page boolean default true not null,
    add column titled_by_person boolean default false not null;

alter table public.assistant_runs
    add column subject_id uuid references public.assistant_subjects (id) on delete cascade,
    add column page_context jsonb,
    add column evidence jsonb;
create index assistant_runs_subject_id_index on public.assistant_runs (subject_id);

alter table public.assistant_proposals
    add column subject_id uuid references public.assistant_subjects (id) on delete cascade;
create index assistant_proposals_conversation_id_index on public.assistant_proposals (conversation_id);
create index assistant_proposals_subject_id_index on public.assistant_proposals (subject_id);

-- A proposal for a data source outlives its conversation: the data source's page shows it.
alter table public.device_adapter_proposals
    add column subject_id uuid references public.assistant_subjects (id) on delete set null;
create index device_adapter_proposals_subject_id_index on public.device_adapter_proposals (subject_id);

-- One row for each tool the assistant calls, shaped like agent_activity.
create table public.assistant_activity (
    id bigserial primary key,
    run_id uuid references public.assistant_runs (id) on delete set null,
    organization_id bigint not null references public.organizations (id) on delete cascade,
    user_id bigint not null references public.users (id) on delete cascade,
    tool varchar(64) not null,
    targets jsonb default '[]' not null constraint assistant_activity_targets check (jsonb_typeof(targets) = 'array' and jsonb_array_length(targets) <= 20),
    outcome varchar(16) not null constraint assistant_activity_outcome check (outcome in ('answered', 'refused', 'failed')),
    reason varchar(64),
    duration_ms integer not null,
    created_at timestamp(0) not null
);
create index assistant_activity_run_id_index on public.assistant_activity (run_id);
create index assistant_activity_organization_id_created_at_index on public.assistant_activity (organization_id, created_at);
create index assistant_activity_created_at_index on public.assistant_activity (created_at);

-- Each conversation there is gets its one subject, which takes the conversation's own id.
insert into public.assistant_subjects (id, conversation_id, kind, device_profile_id, device_adapter_id, automation_workflow_id, had_target, state,
    sdk_conversation_id, last_used_at, created_at, updated_at)
select id, id, case when scope in ('onboarding', 'automation') then scope when scope = 'help' then 'general' else 'profile' end,
    device_profile_id, device_adapter_id, automation_workflow_id,
    coalesce(device_profile_id, device_adapter_id, automation_workflow_id) is not null, onboarding_state,
    sdk_conversation_id, coalesce(updated_at, created_at, now() at time zone 'UTC'), created_at, updated_at
from public.assistant_conversations;

update public.assistant_runs set subject_id = conversation_id;
update public.assistant_proposals set subject_id = conversation_id;
update public.device_adapter_proposals p set subject_id = p.conversation_id
where exists (select 1 from public.assistant_subjects s where s.id = p.conversation_id);
