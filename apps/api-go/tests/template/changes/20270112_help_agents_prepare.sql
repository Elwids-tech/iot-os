-- 20270112_help_agents_prepare.sql: the assistant's guide says where what a person's own AI
-- app prepared waits for them (ADR-078). A list keeps the fields it had of a guide.
create or replace function pg_temp.told(guide jsonb) returns jsonb language sql as $$
    select case when guide ->> 'slug' <> 'assistant' then guide else replace(replace(replace(guide::text,
        '"revision": 8', '"revision": 9'),
        '"Can I use the assistant from any page?"', '"Can I use the assistant from any page?", "Can my own AI app prepare changes for me?"'),
        'Your conversations are private to you.</p>\n',
        'Your conversations are private to you.</p>\n<p>An AI app you connected with <strong>Read and drafts</strong> in <strong>Settings</strong>, <strong>AI apps</strong> can prepare the same proposals. They wait in a conversation named <strong>Prepared by</strong> and the app''s name. Review and apply them as you do the assistant''s. Nothing is saved until you do.</p>\n')::jsonb end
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
