-- 20261223_assistant_proposal_subjects.sql: each proposal in an opened conversation names
-- the work it belongs to (spec 045, PR 4). These conversations hold one subject, which has
-- the conversation's id.
update api_go_test.examples e
set example = jsonb_set(e.example::jsonb, '{response,body,data,proposals}', (
    select jsonb_agg(p || jsonb_build_object('subject_id', e.example::jsonb #> '{response,body,data,id}') order by n)
    from jsonb_array_elements(e.example::jsonb #> '{response,body,data,proposals}') with ordinality as each (p, n)))::json
where (name like 'assistant-conversations.show.%' or name like 'assistant-conversations.viewer.show%' or name like 'assistant-conversations.adapters.show%')
    and jsonb_typeof(example::jsonb #> '{response,body,data,proposals}') = 'array' and jsonb_array_length(example::jsonb #> '{response,body,data,proposals}') > 0;

update api_go_test.examples e
set example = jsonb_set(e.example::jsonb, '{response,body,data,adapter_proposals}', (
    select jsonb_agg(p || jsonb_build_object('subject_id', e.example::jsonb #> '{response,body,data,id}') order by n)
    from jsonb_array_elements(e.example::jsonb #> '{response,body,data,adapter_proposals}') with ordinality as each (p, n)))::json
where (name like 'assistant-conversations.show.%' or name like 'assistant-conversations.viewer.show%' or name like 'assistant-conversations.adapters.show%')
    and jsonb_typeof(example::jsonb #> '{response,body,data,adapter_proposals}') = 'array' and jsonb_array_length(example::jsonb #> '{response,body,data,adapter_proposals}') > 0;
