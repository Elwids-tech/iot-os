-- 20270126_help_agents_provider.sql: the assistant's guide says that what a person's own AI app
-- reads goes to that app's provider (spec 046, PR 5). A list keeps the fields it had of a guide.
create or replace function pg_temp.told(guide jsonb) returns jsonb language sql as $$
    select case when guide ->> 'slug' <> 'assistant' then guide else replace(replace(guide::text,
        '"revision": 10', '"revision": 11'),
        'Review and apply them as you do the assistant''s. Nothing is saved until you do.</p>',
        'Review and apply them as you do the assistant''s. Nothing is saved until you do. What the app reads, such as readings and alerts, goes to its own AI provider, which this platform neither chose nor controls.</p>')::jsonb end
$$;
create or replace function pg_temp.told_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.told(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.told_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.told_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.told(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"assistant"';
