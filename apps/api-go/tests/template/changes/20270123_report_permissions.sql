-- 20270123_report_permissions.sql: the permissions of reports (spec 046) are in the catalogue
-- as a group of their own after Organization. The built-in roles hold them: a member 8
-- permissions, not 7, a moderator 13, not 11, and an administrator 51, not 48. A role that was
-- narrowed or made by hand gains none. An organization a person belongs to says what they may do
-- with reports, which is what they may do with dashboards.
create or replace function pg_temp.permission_name(item jsonb) returns text language sql as $$
    select case jsonb_typeof(item) when 'string' then item #>> '{}' when 'object' then item ->> 'name' end
$$;
create or replace function pg_temp.with_reports(document jsonb) returns jsonb language plpgsql as $$
declare
    result jsonb;
    names text[];
    held jsonb;
    added text;
    beside text;
    counts constant jsonb := '{"member": [7, 8], "moderator": [11, 13], "organization-admin": [48, 51]}';
    role text;
    field text;
    at_position int;
begin
    if jsonb_typeof(document) = 'array' then
        select coalesce(jsonb_agg(pg_temp.with_reports(item) order by n), '[]'),
               array_agg(pg_temp.permission_name(item) order by n)
          into result, names
          from jsonb_array_elements(document) with ordinality as each (item, n);
        foreach added in array array['Report.create', 'Report.manage', 'Report.view'] loop
            -- Workflow.view tells a built-in role from one that was narrowed.
            beside := case added when 'Report.view' then 'Workflow.view' else replace(added, 'Report', 'Dashboard') end;
            if beside = any (names) and 'Dashboard.view' = any (names) and 'Organization.view' = any (names) and array_position(names, added) is null then
                held := result -> (array_position(names, beside) - 1);
                held := case jsonb_typeof(held) when 'string' then to_jsonb(added)
                    else jsonb_set(held, '{name}', to_jsonb(added)) || case when held ? 'group' then '{"group": "Report"}'::jsonb else '{}'::jsonb end end;
                -- Lists are ordered by name, or by group and then name.
                if names = (select array_agg(name order by name collate "C") from unnest(names) as name) then
                    select count(*) into at_position from unnest(names) as name where name < added collate "C";
                else
                    select count(*) into at_position from unnest(names) as name
                     where not (name like 'Role.%' or name like 'User.%' or name like 'Workflow.%') and not (name like 'Report.%' and name > added collate "C");
                end if;
                result := jsonb_insert(result, array[at_position::text], held);
                names := names[:at_position] || added || names[at_position + 1:];
            end if;
        end loop;
        -- The deployment commands list a role as name, display name, default and count.
        role := document ->> 0;
        if counts ? role and document -> 2 = 'true' and document -> 3 = counts -> role -> 0 then
            result := jsonb_set(result, '{3}', counts -> role -> 1);
        end if;

        return result;
    end if;
    if jsonb_typeof(document) = 'object' then
        select coalesce(jsonb_object_agg(key, pg_temp.with_reports(value)), '{}') into result from jsonb_each(document);
        if result ? 'device_profiles' and result -> 'dashboards' ? 'manage' then
            result := result || jsonb_build_object('reports', result -> 'dashboards');
        end if;
        role := case when counts ? (result ->> 'key') then result ->> 'key' else result ->> 'name' end;
        foreach field in array array['permissions_count', 'permissions'] loop
            if counts ? role and result -> field = counts -> role -> 0 then
                result := jsonb_set(result, array[field], counts -> role -> 1);
            end if;
        end loop;

        return result;
    end if;

    return document;
end $$;
update api_go_test.examples set example = pg_temp.with_reports(example::jsonb)::json
where example::text like '%device_profiles%'
    or name like 'members%'
    or name like 'platform-roles.index%'
    or name like 'platform-roles.show%'
    or name like 'member.update%'
    or name in ('role-permissions', 'roles', 'roles.manager', 'role.admin.effects', 'role.effects',
        'platform-roles.effects', 'platform-roles.update', 'platform-roles.update.same', 'platform-roles.update.back', 'platform-roles.update.administrator.same',
        'platform-organizations.permissions', 'platform-organizations.permissions.update', 'platform-organizations.permissions.update.same',
        'platform-organizations.permissions.update.roles', 'platform-organizations.permissions.update.open', 'platform-organizations.roles', 'platform-organizations.roles.acme',
        'platform-organizations.effects', 'platform-organization-store.effects', 'owned-billing.effects', 'sign-up.effects',
        'deployment.staging.left', 'deployment.staging-again.left');
