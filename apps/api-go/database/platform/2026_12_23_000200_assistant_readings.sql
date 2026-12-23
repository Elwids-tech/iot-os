-- Stored readings reach the AI provider only when an organization allows it (spec 045,
-- ADR-068): off until someone who may update the organization turns it on.
alter table public.organizations
    add column assistant_readings_enabled boolean default false not null,
    add column assistant_readings_changed_at timestamp(0);

-- What a reply looked up, for the person to see (FR-015): devices, readings, periods and
-- detail. Never a value.
alter table public.assistant_runs add column used jsonb;
