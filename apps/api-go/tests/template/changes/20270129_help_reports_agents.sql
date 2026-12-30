-- 20270129_help_reports_agents.sql: the reports guide tells how a person's own AI app prepares a
-- report, what waits to be confirmed and how to go back to a version (spec 046, PR 6). The recorded
-- answers are lists, without the guide's text.
create or replace function pg_temp.reports_told(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(case when g ->> 'slug' <> 'reports' then g else
        jsonb_set(jsonb_set(g, '{revision}', '2'), '{questions}', (g -> 'questions') || '["Can my own AI app make a report?", "How do I go back to an earlier version of a report?"]'::jsonb) end order by n), '[]')
    from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', pg_temp.reports_told(example::jsonb #> '{response,body,data}'))::json
where name in ('help.admin.index', 'help.admin.search', 'help.admin.search.context', 'help.admin.search.only-context', 'help.admin.search.blank', 'help.adapters.admin.index');
