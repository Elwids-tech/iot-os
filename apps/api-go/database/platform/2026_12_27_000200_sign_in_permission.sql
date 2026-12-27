-- SignInApplication.manage goes to whoever may change the organization (spec 052, R11), in
-- every guard: each role, each direct grant and each restricted organization's ceiling that
-- holds Organization.update. A role past its organization's ceiling gets nothing more.
insert into public.permissions (name, guard_name, "group", created_at, updated_at)
select 'SignInApplication.manage', held.guard_name, 'Organization', date_trunc('second', now() at time zone 'UTC'), date_trunc('second', now() at time zone 'UTC')
  from public.permissions held
 where held.name = 'Organization.update'
on conflict (name, guard_name) do nothing;

insert into public.organization_permission (organization_id, permission_id)
select ceiling.organization_id, added.id
  from public.organization_permission ceiling
  join public.permissions held on held.id = ceiling.permission_id and held.name = 'Organization.update'
  join public.permissions added on added.name = 'SignInApplication.manage' and added.guard_name = held.guard_name
on conflict do nothing;

insert into public.role_has_permissions (permission_id, role_id)
select added.id, granted.role_id
  from public.role_has_permissions granted
  join public.permissions held on held.id = granted.permission_id and held.name = 'Organization.update'
  join public.permissions added on added.name = 'SignInApplication.manage' and added.guard_name = held.guard_name
  join public.roles role on role.id = granted.role_id
  left join public.organizations organization on organization.id = role.organization_id
 where organization.id is null or not organization.permissions_restricted
    or exists (select 1 from public.organization_permission ceiling where ceiling.organization_id = organization.id and ceiling.permission_id = added.id)
on conflict do nothing;

insert into public.model_has_permissions (permission_id, model_type, model_id, organization_id)
select added.id, granted.model_type, granted.model_id, granted.organization_id
  from public.model_has_permissions granted
  join public.permissions held on held.id = granted.permission_id and held.name = 'Organization.update'
  join public.permissions added on added.name = 'SignInApplication.manage' and added.guard_name = held.guard_name
  join public.organizations organization on organization.id = granted.organization_id
 where not organization.permissions_restricted
    or exists (select 1 from public.organization_permission ceiling where ceiling.organization_id = organization.id and ceiling.permission_id = added.id)
on conflict do nothing;
