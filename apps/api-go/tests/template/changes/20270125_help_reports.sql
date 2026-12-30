-- 20270125_help_reports.sql: Help has a guide to management reports (spec 046), for who may make
-- them. It is listed before the guide to the hierarchy, and in the recorded search before the one
-- to current measurements.
create or replace function pg_temp.with_guide(guides jsonb, before text) returns jsonb language sql as $$
    select coalesce(jsonb_agg(g order by n, first), '[]') from (
        select g, n, 1 as first from jsonb_array_elements(guides) with ordinality as each (g, n)
        union all
        select '{"slug": "reports", "title": "Make a report for management", "section": "Reports", "contexts": ["reports"], "revision": 1, "summary": "A report shows a week or a month of your devices as finished pages: figures against the period before and your targets, groups side by side, alerts, actions and the decision you need.", "questions": ["How do I make a monthly report?", "How do I show each machine''s share as a percentage?", "How do I compare lines or areas in a report?", "What does issuing a report do?", "Why is there a star behind a figure?", "How do I present a report in a meeting?"]}'::jsonb, n, 0 from jsonb_array_elements(guides) with ordinality as each (g, n) where g ->> 'slug' = before) listed
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}',
    pg_temp.with_guide(example::jsonb #> '{response,body,data}', case name when 'help.admin.search' then 'device-measurements' else 'hierarchy' end))::json
where name in ('help.admin.index', 'help.admin.search', 'help.admin.search.context', 'help.admin.search.only-context', 'help.admin.search.blank', 'help.adapters.admin.index');
