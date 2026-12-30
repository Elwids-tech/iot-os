-- 20270122_help_hierarchy_and_links.sql: the hierarchy guide tells how to place many devices,
-- give a place an icon and a color and attach dashboards, and the dashboards guide how to link
-- a panel to other dashboards. A list keeps the fields it had of a guide.
create or replace function pg_temp.told(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'hierarchy' then replace(replace(replace(replace(guide::text,
            '"revision": 2',
            '"revision": 3'),
            'Choose <strong>New entity</strong> for a top-level place, or open a place and choose <strong>Add inside</strong>. Only the types allowed there are offered, and the path name is suggested from the name.',
            'Choose <strong>New entity</strong> for a top-level place, or open a place and choose <strong>Add inside</strong>. Only the types allowed there are offered, and the path name is suggested from the name. Give a place an icon and a color to find it faster in the tree.'),
            'Place a device by choosing its place on the device page, or in <strong>Edit device</strong>. A single reading can sit somewhere else: on the device''s <strong>Data</strong> tab, choose <strong>Place this parameter</strong>.',
            'Place devices with <strong>Add devices</strong> on a place, or select them under <strong>Devices</strong> and choose <strong>Place in the hierarchy…</strong>. Both also move devices from the places they are at now. For one device, choose its place on the device page. A single reading can sit somewhere else: on the device''s <strong>Data</strong> tab, choose <strong>Place this parameter</strong>.'),
            'Open a place to see its <strong>Points</strong>, the latest value of each, and its <strong>Devices</strong>. Switch between that place alone and everything below it.',
            'Open a place to see its <strong>Points</strong>, the latest value of each, and its <strong>Devices</strong>. Switch between that place alone and everything below it. Under <strong>Dashboards</strong>, attach the dashboards people need there; each person sees only those they can open.')::jsonb
        when 'dashboards' then replace(replace(guide::text,
            '"revision": 7',
            '"revision": 8'),
            '<li>Choose <strong>Save</strong> to keep dashboard changes.',
            '<li>To lead people to other dashboards, open a panel''s <strong>…</strong> menu and choose <strong>Link dashboards…</strong>. Find them by name or by their place in the hierarchy. The names stand at the right of the panel''s footer, and each person sees only those they can open.</li>\n<li>Choose <strong>Save</strong> to keep dashboard changes.')::jsonb
        else guide end
$$;
create or replace function pg_temp.told_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.told(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.told_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.told_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.told(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"(hierarchy|dashboards)"';
