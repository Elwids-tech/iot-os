-- 20270205_help_reports_sending.sql: the reports' guide tells of sending reports by email, also
-- without review (spec 046, PR 13). A list keeps the fields it had of a guide.
create or replace function pg_temp.reports_sending(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'reports' then replace(replace(replace(replace(replace(replace(guide::text,
            '"revision": 7', '"revision": 8'),
            '"reminder"]', '"reminder", "send", "recipients", "unsubscribe"]'),
            '"Can a report be prepared every month by itself?", ', '"How do I send a report by email?", "Can a report be sent by itself?", "Can a report be prepared every month by itself?", '),
            'Nothing is sent to anybody else: you review and issue it. Working days', 'Nothing is sent to anybody else until you issue it. Working days'),
            'Its schedule prepares every day, or Monday to Friday, on the day after.</li>', 'Its schedule prepares every day, or Monday to Friday, on the day after.</li>\n<li>To send issued editions by email, choose <strong>Who gets it by email…</strong> in the menu of the report and add members. They get a link, so share the report with them too. <strong>Issue</strong> then offers to send the edition, and <strong>Send by email…</strong> in the menu of an issued edition sends it later and shows what became of each email. Each person gets a version once. Whoever gets a report can choose <strong>Stop emails</strong> in its menu.</li>\n<li>To send a report to people without an account, somebody who may manage the organization first turns on <strong>Also send reports to people without an account</strong> under <strong>Settings</strong>, <strong>General</strong>. They get the PDF, with every figure in it, and a link that stops the emails.</li>\n<li>To have a report sent without your review, choose <strong>Send it without review</strong> in <strong>Schedule…</strong>. You must have issued an edition yourself before. It is issued in your name with the platform''s figures and words, without explanations or actions, and says that nobody reviewed it.</li>'),
            'You switch the emails off under <strong>Settings</strong>, <strong>My notifications</strong>.</p>', 'You switch the emails off under <strong>Settings</strong>, <strong>My notifications</strong>.</p>\n<p>If a report was not sent by itself, its draft says why, and you were emailed. It waits when a reading covers less than 90% of the period, when an AI changed the report after you last issued it, when somebody had begun the draft, when anything would stop or warn you while issuing, or when it is about an earlier period than the latest after an interruption. Read it, then issue it yourself.</p>')::jsonb
        else guide end
$$;
create or replace function pg_temp.reports_sending_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.reports_sending(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.reports_sending_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.reports_sending_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.reports_sending(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"reports"';
