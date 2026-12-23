-- An opened conversation has the charts and comparisons below its replies (spec 045, step 3).
update api_go_test.examples
set example = jsonb_set(example::jsonb, '{response,body,data,views}', '[]')::json
where name like 'assistant-conversations.%' and example::jsonb #> '{response,body,data,subjects}' is not null
    and example::jsonb #> '{response,body,data,runs}' is not null;
