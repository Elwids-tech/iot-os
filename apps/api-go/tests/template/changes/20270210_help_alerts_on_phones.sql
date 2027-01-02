-- 20270210_help_alerts_on_phones.sql: the guides tell how alerts look on a phone, and of pulling a
-- page down (spec 056, PR 4). A list keeps the fields it had of a guide.
create or replace function pg_temp.phone_alerts(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'alerts' then replace(replace(guide::text, '"revision": 9', '"revision": 10'),
            'My notifications are personal and apply across your organizations.</p>',
            'My notifications are personal and apply across your organizations.</p>\n<p>On a phone, <strong>Alerts</strong> opens on <strong>For you</strong>: the active alerts you were told about or are assigned. With none, it opens on <strong>All active</strong>. Each row says why, such as the newest value and its limit; tap its check to acknowledge it. Search and filters are icons at the top, and <strong>More actions</strong> has <strong>What I was told</strong> (the bell’s list, its sound and <strong>Mark all read</strong>), the <strong>Event log</strong>, <strong>Select</strong> and sorting.</p>')::jsonb
        when 'alert-notifications' then replace(replace(guide::text, '"revision": 6', '"revision": 7'),
            '(they can turn the sound off in the bell).',
            '(they can turn the sound off in the bell). On a phone the same list is <strong>What I was told</strong>, under <strong>More actions</strong> on <strong>Alerts</strong>.')::jsonb
        when 'phone-app' then replace(replace(replace(guide::text, '"revision": 2', '"revision": 3'),
            'You can also turn it on from the button at the bottom of the bell.',
            'You can also turn it on from <strong>Alerts</strong>, under <strong>More actions</strong> and <strong>What I was told</strong>.'),
            'which is how you deal with a lost phone.</li>\n</ol>',
            'which is how you deal with a lost phone.</li>\n</ol>\n<p>In the installed app, pull a page down from its top and let go to ask for its newest data. Pages also refresh by themselves.</p>')::jsonb
        else guide end
$$;
create or replace function pg_temp.phone_alerts_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.phone_alerts(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.phone_alerts_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.phone_alerts_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.phone_alerts(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"(alerts|alert-notifications|phone-app)"';
