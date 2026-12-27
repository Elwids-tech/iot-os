-- An organization's application the platform turned off stays off until the platform turns
-- it on again (spec 052, US3).
alter table public.sign_in_applications add column stopped_by_platform boolean not null default false,
    add constraint sign_in_applications_stopped check (not stopped_by_platform or (disabled_at is not null and organization_id is not null));
