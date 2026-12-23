-- An opened conversation says what it is about and whether the page is shared, and opens
-- for the person it belongs to whatever they may still use (spec 045, step 1).
with shown as (
    select name, example::jsonb as example, example::jsonb #> '{response,body,data}' as data
    from api_go_test.examples
    where name in ('assistant-conversations.show.1', 'assistant-conversations.show.2', 'assistant-conversations.show.3', 'assistant-conversations.show.4',
        'assistant-conversations.show.recovered', 'assistant-conversations.viewer.show', 'assistant-conversations.viewer.show.help',
        'assistant-conversations.adapters.show', 'assistant-conversations.adapters.show.unbound')
)
update api_go_test.examples e
set example = jsonb_set(s.example, '{response,body,data}', s.data || jsonb_build_object('share_page', true, 'subjects', jsonb_build_array(jsonb_build_object(
    'id', s.data -> 'id',
    'kind', case s.data ->> 'scope' when 'help' then 'general' else s.data ->> 'scope' end,
    -- The recorded data source and automation have the names of their conversations.
    'target', case when coalesce(s.data ->> 'adapter_uuid', s.data ->> 'workflow_uuid') is not null
            then jsonb_build_object('uuid', coalesce(s.data ->> 'adapter_uuid', s.data ->> 'workflow_uuid'), 'name', s.data ->> 'title')
        when s.data ->> 'profile_uuid' is not null then jsonb_build_object('uuid', s.data ->> 'profile_uuid', 'name', s.data ->> 'profile_name') end,
    'removed', false, 'allowed', true, 'state', s.data -> 'onboarding_state', 'last_used_at', s.data -> 'updated_at'))))::json
from shown s where s.name = e.name;

-- With data sources turned off an onboarding conversation was not found. It opens now, and
-- holds back what it was working on.
with opened as (
    select example::jsonb #> '{response}' as response from api_go_test.examples where name = 'assistant-conversations.adapters.show'
), held as (
    select jsonb_agg(p || '{"code": null, "source": null, "fixtures": null, "removed_fixtures": null, "evidence": null, "adapter_name": null}' order by n) as proposals
    from opened, jsonb_array_elements(response #> '{body,data,adapter_proposals}') with ordinality as each (p, n)
)
update api_go_test.examples
set example = jsonb_set(example::jsonb, '{response}', jsonb_set(o.response, '{body,data}', (o.response #> '{body,data}')
    || jsonb_build_object('adapter_uuid', null, 'profile_uuid', null, 'profile_name', null, 'onboarding_state', null, 'adapter_proposals', h.proposals, 'subjects', jsonb_build_array(
        (o.response #> '{body,data,subjects,0}') || '{"target": null, "allowed": false, "state": null}'))))::json
from opened o, held h where name = 'assistant-conversations.show.onboarding-off';
