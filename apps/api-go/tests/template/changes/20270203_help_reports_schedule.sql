-- 20270203_help_reports_schedule.sql: the reports' guide tells of schedules and daily reports
-- (spec 046, PR 12). A list keeps the fields it had of a guide.
create or replace function pg_temp.reports_schedule(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'reports' then replace(replace(replace(replace(replace(replace(replace(replace(guide::text,
            '"revision": 6', '"revision": 7'),
            '"monthly", ', '"monthly", "daily", '),
            '"restore"]', '"restore", "schedule", "automatic", "email", "reminder"]'),
            'A report shows a week, a month,', 'A report shows a day, a week, a month,'),
            'A report covers a week, a month, a quarter, a year or the dates you choose', 'A report covers a day, a week, a month, a quarter, a year or the dates you choose'),
            '"How do I correct a report I have issued?", ', '"Can a report be prepared every month by itself?", "How do I make a daily report?", "How do I correct a report I have issued?", '),
            'including those of devices they cannot open themselves.</li>', 'including those of devices they cannot open themselves.</li>\n<li>To have the next draft prepared for you, choose <strong>Schedule…</strong> in the menu of the report. Pick the day and the time: the first working day after the month, for example, or two working days before a meeting such as the second Thursday. You get an email when the draft is ready, and one more if it waits for three days. Nothing is sent to anybody else: you review and issue it. Working days are Monday to Friday, and public holidays are not known.</li>\n<li>For a report of every day, choose <strong>A day</strong> as its period. It compares the day with the same weekday a week earlier. Its schedule prepares every day, or Monday to Friday, on the day after.</li>'),
            '<p>A page that says <strong>To confirm</strong>', '<p>If drafts are no longer prepared, <strong>Schedule…</strong> says why. It stops when 12 drafts of a report wait, or when the person it is prepared for has left. Nothing is lost: choose <strong>Start again</strong> there. You switch the emails off under <strong>Settings</strong>, <strong>My notifications</strong>.</p>\n<p>A page that says <strong>To confirm</strong>')::jsonb
        else guide end
$$;
create or replace function pg_temp.reports_schedule_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.reports_schedule(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.reports_schedule_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.reports_schedule_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.reports_schedule(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"reports"';
