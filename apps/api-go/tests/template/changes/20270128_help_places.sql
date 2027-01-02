-- 20270128_help_places.sql: the assistant's guide tells how to ask about a line, a floor or a
-- plant, and what the groups below an answer are (spec 046, PR 15). A list keeps the fields it had
-- of a guide.
create or replace function pg_temp.told(guide jsonb) returns jsonb language sql as $$
    select case when guide ->> 'slug' <> 'assistant' then guide else replace(replace(replace(guide::text,
        '"revision": 11', '"revision": 12'),
        '"Can the assistant compare two devices?"', '"Can the assistant compare two devices?", "How do I ask about a line, a floor or a whole plant?"'),
        'from the menu on the chart.</li>\n<li>Ask for a dashboard,',
        'from the menu on the chart.</li>\n<li>Ask about a plant, a line or a floor: name it with <strong>@</strong> and ask what each line used, which area changed the most, or what share each has. The list shows where each place and device is, so that you can tell two with the same name apart. A place means everything in it and below it. The groups stand below the answer as <strong>Bars</strong>, a <strong>Doughnut</strong> with percentages or a <strong>Table</strong>. Choose a group to see its devices. The lines under them name what is not in the figure, such as a main meter that already counts the others.</li>\n<li>Ask for a dashboard,')::jsonb end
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
