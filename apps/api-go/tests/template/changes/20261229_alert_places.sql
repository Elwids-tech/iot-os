-- 20261229_alert_places.sql: an alert says where its device stands in the hierarchy, or
-- the one place every device of a gateway or connection alert stands at.
create or replace function pg_temp.placed(alert jsonb) returns jsonb language sql as $$
    select case when alert ? 'latest' then jsonb_set(alert, '{latest}', pg_temp.placed(alert -> 'latest'))
        when alert ? 'held_count' then alert || jsonb_build_object('place', (
            select case when count(distinct coalesce(d.entity_id, 0)) = 1 then
                (select jsonb_build_object('uuid', e.uuid, 'name', e.name, 'path', e.path) from public.entities e where e.id = max(d.entity_id)) end
            from public.devices d
            where d.uuid::text = alert ->> 'device_uuid'
                or (alert ->> 'device_uuid' is null and d.uuid::text in (select one ->> 'uuid' from jsonb_array_elements(alert -> 'devices') as one))))
        else alert end
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then (
        select coalesce(jsonb_agg(pg_temp.placed(one) order by n), '[]')
        from jsonb_array_elements(example::jsonb #> '{response,body,data}') with ordinality as each (one, n))
    else pg_temp.placed(example::jsonb #> '{response,body,data}') end)::json
where name like 'alerts.%' and example::text like '%held_count%' and example::jsonb #> '{response,body,data}' is not null;
