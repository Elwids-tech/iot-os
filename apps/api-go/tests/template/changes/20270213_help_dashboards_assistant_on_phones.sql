-- 20270213_help_dashboards_assistant_on_phones.sql: the guides tell how dashboards and the assistant
-- look on a phone (spec 056, PR 8). A list keeps the fields it had of a guide.
create or replace function pg_temp.phone_boards(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'dashboards' then replace(replace(guide::text, '"revision": 8', '"revision": 9'),
            'with view or edit access, and save.</li>\n</ol>',
            'with view or edit access, and save.</li>\n</ol>\n<p>On a phone, starred dashboards come first in the list, and gauges and single figures stand two to a row. <strong>Time range</strong> opens every time control, and <strong>Share</strong> and the other actions are under <strong>More actions</strong>. Editing needs a larger screen.</p>')::jsonb
        when 'assistant' then replace(replace(guide::text, '"revision": 13', '"revision": 14'),
            'to end it.</li>\n</ol>',
            'to end it.</li>\n</ol>\n<p>On a phone, <strong>Assistant</strong> is in the bar at the bottom of the screen. <strong>All conversations</strong> and <strong>New conversation</strong> are at the top of its page, and <strong>More actions</strong> has renaming and deleting. On another page, <strong>Ask the assistant</strong> is under <strong>More actions</strong>. An answer goes on while you are elsewhere.</p>')::jsonb
        else guide end
$$;
create or replace function pg_temp.phone_boards_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.phone_boards(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.phone_boards_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.phone_boards_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.phone_boards(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"(dashboards|assistant)"';
