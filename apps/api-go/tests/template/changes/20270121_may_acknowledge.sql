-- 20270121_may_acknowledge.sql: an alert says whether the person asking may acknowledge it
-- (spec 053). A recorded answer is that of a person who may manage devices, except the
-- viewer's, and Asha's in Harbour Shop, where she may only view them; none of the alerts in
-- those had told either. The alert the viewer was refused had told them, so they are refused
-- another.
create or replace function pg_temp.may(alert jsonb, answer boolean) returns jsonb language sql as $$
    select case when alert ? 'latest' then jsonb_set(alert, '{latest}', pg_temp.may(alert -> 'latest', answer))
        when alert ? 'held_count' then alert || jsonb_build_object('may_acknowledge', answer)
        else alert end
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then (
        select coalesce(jsonb_agg(pg_temp.may(one, name not in ('alerts.index.viewer', 'alerts.show.viewer', 'alerts.index.harbour')) order by n), '[]')
        from jsonb_array_elements(example::jsonb #> '{response,body,data}') with ordinality as each (one, n))
    else pg_temp.may(example::jsonb #> '{response,body,data}', name not in ('alerts.index.viewer', 'alerts.show.viewer', 'alerts.index.harbour')) end)::json
where name like 'alerts.%' and example::text like '%held_count%' and example::jsonb #> '{response,body,data}' is not null;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{request,path}',
    to_jsonb(replace(example::jsonb #>> '{request,path}', '0000000a0001', '0000000a0003')))::json
where name = 'alerts.acknowledge.viewer';

-- The bell says it of each alert as well, with when it was acknowledged. An alert that is
-- gone, as the one of 0e0999, can not be, nor that of Harbour Shop by Asha.
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', (
    select coalesce(jsonb_agg(jsonb_set(one, '{alert}', one -> 'alert' || jsonb_build_object('acknowledged_at', null,
        'may_acknowledge', one #>> '{alert,uuid}' not like '%0999' and name <> 'bell.index.harbour')) order by n), '[]')
    from jsonb_array_elements(example::jsonb #> '{response,body,data}') with ordinality as each (one, n)))::json
where name like 'bell.index.%' and jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array';
