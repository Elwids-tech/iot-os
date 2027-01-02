-- 20270201_help_reports_periods.sql: the reports' guide tells of quarters, years and chosen dates,
-- of the next period and of corrections (spec 046, PR 9). A list keeps the fields it had of a guide.
create or replace function pg_temp.reports_periods(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'reports' then replace(replace(replace(replace(replace(replace(replace(replace(guide::text,
            '"revision": 4', '"revision": 5'),
            '"weekly", ', '"weekly", "quarter", "year", "next", "correct", "correction", '),
            'shows a week or a month of your devices as finished pages', 'shows a week, a month, a quarter or a year of your devices as finished pages'),
            '"What does issuing a report do?", ', '"What does issuing a report do?", "How do I make next month''s report?", "How do I correct a report I have issued?", '),
            'A report covers one week or one month of up to 30 devices.', 'A report covers a week, a month, a quarter, a year or the dates you choose, for up to 30 devices.'),
            'compares them with the period before and writes', 'compares them with the period before or the same period a year earlier, and writes'),
            '<strong>Go back</strong> makes one the current one, and nothing is lost.</li>', '<strong>Go back</strong> makes one the current one, and nothing is lost.</li>\n<li>When the next period is over, open the report and choose <strong>Prepare</strong>, with the name of that period. The pages, groups and targets are there already, and actions that are not done come along. The words are new: what you wrote last time stands beside each empty field, for you to compare. For any other period, choose <strong>Prepare another period…</strong> in the menu.</li>\n<li>To put an issued edition right, open its menu and choose <strong>Correct this edition…</strong>. You get a draft of version 2 with the same words. When you issue it, version 1 stays as it was and says that it was replaced.</li>'),
            'set a price first</strong> needs that under <strong>Devices and targets</strong>.', 'set a price first</strong> needs that under <strong>Devices and targets</strong>. A target you typed for a month is not used for a quarter: enter it again for the new length.')::jsonb
        else guide end
$$;
create or replace function pg_temp.reports_periods_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.reports_periods(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.reports_periods_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.reports_periods_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.reports_periods(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"reports"';
