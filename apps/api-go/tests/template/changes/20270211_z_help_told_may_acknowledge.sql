-- 20270211_z_help_told_may_acknowledge.sql: the alerts guide says that a person whom an alert
-- notified can acknowledge it, from the bell too (spec 053). A list keeps the fields it had
-- of a guide.
create or replace function pg_temp.told(guide jsonb) returns jsonb language sql as $$
    select case when guide ->> 'slug' <> 'alerts' then guide else replace(replace(replace(guide::text,
        '"revision": 10', '"revision": 11'),
        'their respective device management capabilities. My notifications',
        'their respective device management capabilities. An alert that notified you is the exception: you can acknowledge it with viewing permission alone. My notifications'),
        'select one to open its alert, or choose <strong>Mark all read</strong>.',
        'select one to open its alert, choose <strong>Acknowledge</strong> on one that nobody has answered, or choose <strong>Mark all read</strong>.')::jsonb end
$$;
create or replace function pg_temp.told_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.told(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.told_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.told_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.told(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"alerts"';
