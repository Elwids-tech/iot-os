-- The platform's features a super administrator sets in the admin app (spec 049, ADR-075).
-- A setting with no row, or with a null value, follows the server's environment; a row kept
-- after a return to the server keeps its revision, so a page opened before cannot overwrite.
create table public.platform_settings (
    key text primary key,
    value jsonb,
    revision integer not null constraint platform_settings_revision check (revision > 0),
    updated_by bigint references public.users (id) on delete set null,
    updated_at timestamp(0) with time zone not null
);
