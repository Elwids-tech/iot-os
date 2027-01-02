-- 20270131_help_reports_powerpoint.sql: the reports' guide tells how to get a report into
-- PowerPoint (spec 046, PR 14). A list keeps the fields it had of a guide.
create or replace function pg_temp.reports_slides(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'reports' then replace(replace(replace(replace(replace(guide::text,
            '"revision": 3', '"revision": 4'),
            '"presentation", ', '"presentation", "powerpoint", "slides", '),
            '"How do I present a report in a meeting?"', '"How do I present a report in a meeting?", "How do I get a report into PowerPoint?"'),
            '<strong>Download PDF</strong> saves the file.', '<strong>Download PDF</strong> saves the file. For slides you can edit, open the menu of an issued edition and choose <strong>Download for PowerPoint</strong>.'),
            'even after the readings behind them are deleted.</p>', 'even after the readings behind them are deleted.</p>\n<p>The PowerPoint file has the same pages as slides. Text, tables and charts can be edited, and they take the look of your company''s template. The devices of a group are in the notes of its slide. What you change there does not change the report: the issued edition stays the record.</p>')::jsonb
        else guide end
$$;
create or replace function pg_temp.reports_slides_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.reports_slides(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.reports_slides_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.reports_slides_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.reports_slides(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"reports"';
