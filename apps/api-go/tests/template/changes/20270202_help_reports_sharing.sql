-- 20270202_help_reports_sharing.sql: the reports' guide tells of sharing, and people who may only
-- read reports get it too (spec 046, PR 11). A list keeps the fields it had of a guide.
create or replace function pg_temp.reports_sharing(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'reports' then replace(replace(replace(replace(replace(replace(replace(guide::text,
            '"reports.create"', '"reports.view"'),
            '"revision": 5', '"revision": 6'),
            '"share", ', '"share", "reader", "access", '),
            '"How do I present a report in a meeting?", ', '"How do I share a report?", "Why can''t I see a report?", "How do I present a report in a meeting?", '),
            'you choose from the devices you may see.', 'you choose from the devices you may see. To read a report, open <strong>Reports</strong>: the ones that people share with you are there, with their issued editions.'),
            'says that it was replaced.</li>', 'says that it was replaced.</li>\n<li>A new report is private to you and to people who manage reports. Choose <strong>Share…</strong> in its menu to let in everyone who can see reports, or only the members and roles you add. <strong>Can view</strong> shows them issued editions, never a draft. <strong>Can edit</strong> lets them change drafts and issue them too, under their own name. Readers see every figure in the report, including those of devices they cannot open themselves.</li>'),
            '<p>A page that says <strong>To confirm</strong>', '<p>If a colleague cannot find a report, look at <strong>Share…</strong> in its menu, and check that an edition is issued: until then a reader is told that nothing is issued yet. They also need permission to see reports.</p>\n<p>A page that says <strong>To confirm</strong>')::jsonb
        else guide end
$$;
create or replace function pg_temp.reports_sharing_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.reports_sharing(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.reports_sharing_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.reports_sharing_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.reports_sharing(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"reports"';
-- A viewer's list has it too, where the administrator's does: behind the members' guide.
update api_go_test.examples viewer set example = jsonb_set(viewer.example::jsonb, '{response,body,data}', (
    select jsonb_agg(guide order by place) from (
        select each.guide, each.n::numeric as place from jsonb_array_elements(viewer.example::jsonb #> '{response,body,data}') with ordinality as each (guide, n)
        union all
        select admin.guide, (select each.n + 0.5 from jsonb_array_elements(viewer.example::jsonb #> '{response,body,data}') with ordinality as each (guide, n) where each.guide ->> 'slug' = 'members')
          from api_go_test.examples recorded, jsonb_array_elements(recorded.example::jsonb #> '{response,body,data}') as admin (guide)
         where recorded.name = 'help.admin.index' and admin.guide ->> 'slug' = 'reports') listed))::json
where viewer.name = 'help.viewer.index';
