-- 20270101_alert_mute.sql: an automation says whether its alert is muted (spec 047); none
-- of the recorded ones is. Only the response passes through jsonb, which sorts keys: what
-- a request sent is stored as it came.
create or replace function pg_temp.unmuted(response jsonb) returns json language sql as $$
    select jsonb_set(response, '{body,data}', case
        when jsonb_typeof(response #> '{body,data}') = 'array' then (
            select jsonb_agg(one || '{"alert_mute": null}' order by n)
            from jsonb_array_elements(response #> '{body,data}') with ordinality as each (one, n))
        else (response #> '{body,data}') || '{"alert_mute": null}' end)::json
$$;
update api_go_test.examples set example = (
    select json_object_agg(key, case when key = 'response' then pg_temp.unmuted(value::jsonb) else value end)
    from json_each(example))
where (example::jsonb #> '{response,body,data}') ?& array['draft_revision', 'commands_held', 'moved_devices']
    or (example::jsonb #> '{response,body,data,0}') ?& array['draft_revision', 'moved_to', 'triggers'];
