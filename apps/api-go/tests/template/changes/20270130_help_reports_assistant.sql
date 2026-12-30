-- 20270130_help_reports_assistant.sql: the assistant's guide and the reports' tell how the
-- assistant drafts a management report (spec 046, PR 8). A list keeps the fields it had of a guide.
create or replace function pg_temp.reports_drafted(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'reports' then replace(replace(guide::text,
            '"revision": 2', '"revision": 3'),
            '"Can my own AI app make a report?"', '"Can the assistant make a report for me?", "Can my own AI app make a report?"')::jsonb
        when 'assistant' then replace(replace(replace(replace(guide::text,
            '"revision": 12', '"revision": 13'),
            '"Who can open a dashboard the assistant made?"', '"Who can open a dashboard the assistant made?", "Can the assistant make a management report?"'),
            'an automation, a dashboard, a place, a device profile,', 'an automation, a dashboard, a report, a place, a device profile,'),
            'brings the version before a saved change back.</li>\n<li>Ask',
            'brings the version before a saved change back.</li>\n<li>Ask for a report for management: say which place or devices, which month or week, and who reads it. The assistant shows its pages with their figures and says why it chose each. Ask for changes in your own words, then choose <strong>Save report</strong> or <strong>Discard</strong>. It asks you why something happened and never makes a cause up. Only you can issue a report.</li>\n<li>Ask')::jsonb
        else guide end
$$;
create or replace function pg_temp.reports_drafted_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.reports_drafted(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.reports_drafted_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.reports_drafted_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.reports_drafted(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"(assistant|reports)"';
