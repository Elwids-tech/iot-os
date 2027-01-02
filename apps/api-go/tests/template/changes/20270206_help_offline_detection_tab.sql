-- 20270206_help_offline_detection_tab.sql: the devices' guide finds the Offline detection panel
-- on the Connectivity tab. A list keeps the fields it had of a guide.
create or replace function pg_temp.offline_tab(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'devices' then replace(replace(guide::text,
            '"revision": 10', '"revision": 11'),
            'On <strong>Overview</strong>, the <strong>Offline detection</strong> panel', 'On <strong>Connectivity</strong>, the <strong>Offline detection</strong> panel')::jsonb
        else guide end
$$;
create or replace function pg_temp.offline_tab_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.offline_tab(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.offline_tab_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.offline_tab_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.offline_tab(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"devices"';
