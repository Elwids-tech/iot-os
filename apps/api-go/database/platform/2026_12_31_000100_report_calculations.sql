-- The figures of a draft (spec 046, research R2): what was asked, and the readings that came
-- back, one block for each reading and period. Working data: a row no draft points to is
-- deleted after a day.
create table public.report_calculations (
    id uuid primary key default gen_random_uuid(),
    organization_id bigint not null references public.organizations (id) on delete cascade,
    -- Calculated as this person, who may see the devices.
    user_id bigint not null references public.users (id) on delete cascade,
    definition jsonb not null,
    starts_on date not null,
    ends_on date not null,
    timezone varchar(64) not null,
    -- Until when an unfinished period is counted: the moment the calculation was asked for.
    counted_until timestamp(0) with time zone not null,
    status varchar(8) not null default 'queued' constraint report_calculations_status check (status in ('queued', 'running', 'ready', 'failed')),
    -- Finished answers by their key: a hash of the device, reading, limit, detail, period and zone.
    blocks jsonb not null default '{}'::jsonb constraint report_calculations_blocks check (jsonb_typeof(blocks) = 'object'),
    -- The alerts of both periods.
    alerts jsonb,
    error varchar(255),
    created_at timestamp(0) with time zone not null,
    finished_at timestamp(0) with time zone
);
create index report_calculations_organization_index on public.report_calculations (organization_id);
create index report_calculations_user_index on public.report_calculations (user_id);
create index report_calculations_created_index on public.report_calculations (created_at);

alter table public.report_editions add column calculation_id uuid references public.report_calculations (id) on delete set null;
alter table public.report_editions add constraint report_editions_calculation check (state = 'draft' or calculation_id is null);
create index report_editions_calculation_index on public.report_editions (calculation_id) where calculation_id is not null;

-- The alerts raised in a period (research R9).
create index automation_alerts_organization_id_activated_at_index on public.automation_alerts (organization_id, activated_at);
