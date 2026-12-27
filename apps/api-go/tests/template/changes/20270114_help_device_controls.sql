-- 20270114_help_device_controls.sql: the device controls guide describes the redrawn tiles:
-- when a change is sent, how to pick a colour, and what each message means. A list keeps
-- the fields it had of a guide.
create or replace function pg_temp.told(guide jsonb) returns jsonb language sql as $$
    select case when guide ->> 'slug' <> 'device-controls' then guide else guide || '{"revision": 2}'
        || case when guide -> 'chunks' is null then '{}'::jsonb else jsonb_build_object('chunks', (
            select jsonb_agg(chunk || coalesce(case chunk ->> 'id'
                when 'steps' then '{"html": "<ol>\n<li>Open <strong>Controls</strong> and find the setting. Each tile shows its name and the value the device last reported.</li>\n<li>Change it. A switch or a choice is sent at once, and a slider when you let go.</li>\n<li>For a number, a text or a colour, choose the value and select <strong>Set</strong>, or press Enter. <strong>Cancel</strong> or Escape keeps the current value. Leaving the field sends nothing.</li>\n<li>Wait while the tile says <strong>Setting to…</strong>. The value changes when the device reports it.</li>\n</ol>\n<p>To pick a colour, select the colour bar. Type a code such as <code>#2F80ED</code>, move over the colours, or select one of the ready ones, then select <strong>Set</strong>.</p>\n"}'
                when 'troubleshooting' then '{"html": "<p><strong>Not set to</strong> a value means the device refused it or did not confirm it in time; the tile says which. <strong>Could not be confirmed</strong> means the value may still have reached the device, so check the device before you send it again. While a device is offline the tiles show the last values and nothing can be sent. <strong>View only</strong> means you need the permission to send commands. A missing control may mean the parameter is read-only or unsupported. A matching value cannot prove a physical sound or motion occurred.</p>\n"}'
            end::jsonb, '{}') order by n)
            from jsonb_array_elements(guide -> 'chunks') with ordinality as each (chunk, n))) end end
$$;
create or replace function pg_temp.told_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.told(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.told_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.told_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.told(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"device-controls"';
