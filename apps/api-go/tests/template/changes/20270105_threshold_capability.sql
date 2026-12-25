-- 20270105_threshold_capability.sql: an organization a person belongs to says whether
-- they may set thresholds (spec 048). The recorded data gives Threshold.manage to
-- whoever has Device.manage, so the flag is the one devices.manage has there.
create or replace function pg_temp.with_threshold_capability(document jsonb) returns jsonb language plpgsql as $$
declare
    result jsonb;
begin
    if jsonb_typeof(document) = 'array' then
        select coalesce(jsonb_agg(pg_temp.with_threshold_capability(item) order by n), '[]') into result
        from jsonb_array_elements(document) with ordinality as each (item, n);

        return result;
    end if;
    if jsonb_typeof(document) = 'object' then
        select coalesce(jsonb_object_agg(key, pg_temp.with_threshold_capability(value)), '{}') into result from jsonb_each(document);
        if result ? 'device_profiles' and result -> 'devices' ? 'manage' then
            result := result || jsonb_build_object('thresholds', jsonb_build_object('manage', result -> 'devices' -> 'manage'));
        end if;

        return result;
    end if;

    return document;
end $$;
update api_go_test.examples set example = pg_temp.with_threshold_capability(example::jsonb)::json
where example::text like '%device_profiles%';
