-- 20270113_sign_in_permission.sql: SignInApplication.manage (spec 052) is in the catalogue,
-- and whatever the recorded data gave Organization.update holds it too. An answer that lists
-- Organization.update lists it as well, with the flags Organization.update has there, and a
-- default administrator has 48 permissions, not 47.
create or replace function pg_temp.permission_name(item jsonb) returns text language sql as $$
    select case jsonb_typeof(item) when 'string' then item #>> '{}' when 'object' then item ->> 'name' end
$$;
create or replace function pg_temp.with_sign_in(document jsonb) returns jsonb language plpgsql as $$
declare
    result jsonb;
    names text[];
    held jsonb;
    at_position int;
begin
    if jsonb_typeof(document) = 'array' then
        select coalesce(jsonb_agg(pg_temp.with_sign_in(item) order by n), '[]'),
               array_agg(pg_temp.permission_name(item) order by n)
          into result, names
          from jsonb_array_elements(document) with ordinality as each (item, n);
        if 'Organization.update' = any (names) and array_position(names, 'SignInApplication.manage') is null then
            held := result -> (array_position(names, 'Organization.update') - 1);
            held := case jsonb_typeof(held) when 'string' then '"SignInApplication.manage"'::jsonb
                else jsonb_set(held, '{name}', '"SignInApplication.manage"') end;
            -- Lists are ordered by name, or by group and then name, which puts it after the
            -- last of the Organization group.
            if names = (select array_agg(name order by name collate "C") from unnest(names) as name) then
                select count(*) into at_position from unnest(names) as name where name < 'SignInApplication.manage' collate "C";
            else
                select max(n) into at_position from unnest(names) with ordinality as each (name, n) where name like 'Organization.%';
            end if;
            result := jsonb_insert(result, array[at_position::text], held);
        end if;
        -- The deployment commands list a role as name, display name, default and count.
        if document ->> 0 = 'organization-admin' and document -> 3 = '47' then
            result := jsonb_set(result, '{3}', '48');
        end if;

        return result;
    end if;
    if jsonb_typeof(document) = 'object' then
        select coalesce(jsonb_object_agg(key, pg_temp.with_sign_in(value)), '{}') into result from jsonb_each(document);
        if 'organization-admin' in (result ->> 'key', result ->> 'name') then
            if result -> 'permissions_count' = '47' then
                result := jsonb_set(result, '{permissions_count}', '48');
            end if;
            if result -> 'permissions' = '47' then
                result := jsonb_set(result, '{permissions}', '48');
            end if;
        end if;

        return result;
    end if;

    return document;
end $$;
update api_go_test.examples set example = pg_temp.with_sign_in(example::jsonb)::json
where name like 'members%'
    or name like 'platform-roles.index%'
    or name like 'platform-roles.show%'
    or name in ('member.update.self', 'role-permissions', 'roles', 'roles.manager', 'role.admin.effects', 'role.effects',
        'platform-roles.update', 'platform-roles.update.same', 'platform-roles.update.back', 'platform-roles.update.administrator.same',
        'platform-organizations.permissions', 'platform-organizations.permissions.update', 'platform-organizations.permissions.update.same',
        'platform-organizations.permissions.update.open', 'platform-organizations.roles', 'platform-organizations.roles.acme',
        'platform-organizations.effects', 'platform-organization-store.effects', 'owned-billing.effects', 'sign-up.effects',
        'deployment.staging.left', 'deployment.staging-again.left');
