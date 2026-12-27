-- 20270119_help_assistant_totals.sql: the assistant's guide says it can add up what many
-- meters used and say which used the most (spec 045). A list keeps the fields it had of a
-- guide.
create or replace function pg_temp.told(guide jsonb) returns jsonb language sql as $$
    select case when guide ->> 'slug' <> 'assistant' then guide else replace(replace(guide::text,
        '"revision": 9', '"revision": 10'),
        'past readings, or ask to compare two devices or two periods, where your organization',
        'past readings, ask to compare two devices or two periods, or ask what up to 30 meters used together and which used the most, where your organization')::jsonb end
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
