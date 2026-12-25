-- Muting an automation's alert (spec 047): nobody is told of it, while the alert is still
-- recorded and the automation's other actions go on. Null `alerts_muted_until` mutes until
-- somebody unmutes.
alter table public.automation_workflows
    add column alerts_muted_at timestamp(0) with time zone,
    add column alerts_muted_until timestamp(0) with time zone,
    add column alerts_muted_by bigint references public.users (id) on delete set null,
    add constraint automation_workflows_alerts_muted check (alerts_muted_at is not null or (alerts_muted_until is null and alerts_muted_by is null));
create index automation_workflows_alerts_muted_by_index on public.automation_workflows (alerts_muted_by) where alerts_muted_by is not null;

-- Raised while muted: nobody heard of it, so nobody is told that it cleared either.
alter table public.automation_alerts add column muted boolean not null default false;
