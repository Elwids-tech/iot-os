-- 20270212_help_device_on_phones.sql: the guides tell how a device looks on a phone, and where its
-- controls are there (spec 056, PR 7). A list keeps the fields it had of a guide.
create or replace function pg_temp.phone_device(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'devices' then replace(replace(guide::text, '"revision": 12', '"revision": 13'),
            'and the offline settings in effect.</li>\n</ol>',
            'and the offline settings in effect.</li>\n</ol>\n<p>On a phone, <strong>Overview</strong> starts with the alert that is open, if any, and the reading that stands for the device, with its chart. The other readings are tiles: tap one for its chart, its thresholds and <strong>Add to dashboard</strong>. What you can change follows under <strong>Controls</strong>. <strong>Data</strong> lists every reading, and the other actions are under <strong>More actions</strong>.</p>')::jsonb
        when 'device-controls' then replace(replace(guide::text, '"revision": 2', '"revision": 3'),
            '<p>To pick a colour, select',
            '<p>On a phone there is no <strong>Controls</strong> tab: the controls are on <strong>Overview</strong>, under the readings. <strong>Commands and history</strong> there shows what was sent and what became of it.</p>\n<p>To pick a colour, select')::jsonb
        else guide end
$$;
create or replace function pg_temp.phone_device_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.phone_device(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.phone_device_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.phone_device_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.phone_device(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"(devices|device-controls)"';
