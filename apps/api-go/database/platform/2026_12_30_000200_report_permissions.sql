-- The permissions of reports go to the built-in roles as those of dashboards did (spec 046,
-- FR-035): the administrator all, a moderator view and create, a member view. A custom role
-- gets nothing until somebody chooses, and a restricted organization's role only what its
-- ceiling already holds, so nothing until platform staff add it there.
insert into public.permissions (name, guard_name, "group", created_at, updated_at)
select added.name, guard.name, 'Report', date_trunc('second', now() at time zone 'UTC'), date_trunc('second', now() at time zone 'UTC')
  from (values ('Report.view'), ('Report.create'), ('Report.manage')) as added (name)
 cross join (values ('web'), ('sanctum')) as guard (name)
on conflict (name, guard_name) do nothing;

insert into public.role_has_permissions (permission_id, role_id)
select added.id, role.id
  from public.roles role
  join (values ('organization-admin', 'Report.view'), ('organization-admin', 'Report.create'), ('organization-admin', 'Report.manage'),
               ('moderator', 'Report.view'), ('moderator', 'Report.create'), ('member', 'Report.view')) as given (role, permission)
    on given.role = role.name
  join public.permissions added on added.name = given.permission and added.guard_name = role.guard_name
  join public.organizations organization on organization.id = role.organization_id
 where role.is_default
   and (not organization.permissions_restricted
    or exists (select 1 from public.organization_permission ceiling where ceiling.organization_id = organization.id and ceiling.permission_id = added.id))
on conflict do nothing;
