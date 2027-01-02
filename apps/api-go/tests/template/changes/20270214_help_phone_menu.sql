-- 20270214_help_phone_menu.sql: the guides name the phone's tab bar and menu (spec 056, PR 9).
-- A list keeps the fields it had of a guide.
create or replace function pg_temp.phone_menu(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'phone-app' then replace(replace(replace(replace(guide::text, '"revision": 3', '"revision": 4'),
            'open your user menu and choose <strong>Install app</strong>', 'open the menu and choose <strong>Install app</strong>'),
            'open your user menu and choose <strong>My notifications</strong>', 'open the menu and choose <strong>My notifications</strong>'),
            '<p>In the installed app, pull a page down',
            '<p>On a phone, the bar at the bottom of the screen has <strong>Home</strong>, <strong>Alerts</strong>, <strong>Devices</strong>, <strong>Dashboards</strong> and <strong>Assistant</strong>, each where you left it. The number on <strong>Alerts</strong> counts the alerts that wait for you. Everything else is in the menu: tap your organization''s name on <strong>Home</strong>, or the menu button at the top of the other main screens. On a computer, the menu of these steps is your user menu.</p>\n<p>In the installed app, pull a page down')::jsonb
        when 'two-step-sign-in' then replace(replace(guide::text, '"revision": 3', '"revision": 4'),
            'Open your user menu and choose <strong>Security</strong>.', 'Open your user menu, or the menu on a phone, and choose <strong>Security</strong>.')::jsonb
        when 'getting-started' then replace(replace(guide::text, '"revision": 1', '"revision": 2'),
            'from the selector at the top of the sidebar.', 'from the selector at the top of the sidebar, or of the menu on a phone.')::jsonb
        else guide end
$$;
create or replace function pg_temp.phone_menu_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.phone_menu(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.phone_menu_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.phone_menu_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.phone_menu(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"(phone-app|two-step-sign-in|getting-started)"';
