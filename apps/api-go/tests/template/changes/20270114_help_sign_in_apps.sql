-- 20270114_help_sign_in_apps.sql: Help has a guide to signing in to other applications with
-- an account here (spec 052). It is listed before the guide to two-step sign-in, and in the
-- recorded search before the one to automations.
create or replace function pg_temp.with_guide(guides jsonb, before text) returns jsonb language sql as $$
    select coalesce(jsonb_agg(g order by n, first), '[]') from (
        select g, n, 1 as first from jsonb_array_elements(guides) with ordinality as each (g, n)
        union all
        select '{"slug": "sign-in-apps", "title": "Sign in to other apps with your account", "section": "Your account", "contexts": ["settings.sign-in-apps"], "revision": 1, "summary": "Your team''s other tools, such as Grafana or a wiki, can sign people in with their account here. An administrator adds the app once; members approve it the first time. The app learns who you are and gets no access to devices or data.", "questions": ["How do I let my team sign in to Grafana with their account here?", "What does an app learn when I sign in to it?", "How do I stop an app from using my account?", "Why can''t someone sign in to our app?", "How do I replace an app''s secret?"]}'::jsonb, n, 0 from jsonb_array_elements(guides) with ordinality as each (g, n) where g ->> 'slug' = before) listed
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}',
    pg_temp.with_guide(example::jsonb #> '{response,body,data}', case name when 'help.admin.search' then 'automations' else 'two-step-sign-in' end))::json
where name in ('help.admin.index', 'help.admin.search', 'help.admin.search.only-context', 'help.admin.search.blank', 'help.viewer.index', 'help.adapters.admin.index');
