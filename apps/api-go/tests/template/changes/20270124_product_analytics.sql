-- 20270124_product_analytics.sql: an account says what the person was told of product
-- analytics (spec 055), and each organization whether its people's activity is recorded. No
-- recorded answer comes from a deployment that records, so they say null and false.
create or replace function pg_temp.with_product_analytics(document jsonb) returns jsonb language plpgsql as $$
declare
    result jsonb;
begin
    if jsonb_typeof(document) = 'array' then
        select coalesce(jsonb_agg(pg_temp.with_product_analytics(item) order by n), '[]') into result
          from jsonb_array_elements(document) with ordinality as each (item, n);

        return result;
    end if;
    if jsonb_typeof(document) <> 'object' then
        return document;
    end if;
    select coalesce(jsonb_object_agg(key, pg_temp.with_product_analytics(value)), '{}') into result from jsonb_each(document);
    if result ? 'device_adapters' and result ? 'agent_access' and result ? 'partner_connections' then
        result := result || '{"product_analytics": false}';
    end if;
    if result ? 'push_devices_elsewhere' and result ? 'impersonation' and result ? 'organizations' then
        result := result || '{"product_analytics": null}';
    end if;

    return result;
end
$$;
update api_go_test.examples
set example = jsonb_set(example::jsonb, '{response,body}', pg_temp.with_product_analytics(example::jsonb #> '{response,body}'))
where jsonb_typeof(example::jsonb #> '{response,body}') in ('object', 'array')
    and example::text like any (array['%"partner_connections"%', '%"push_devices_elsewhere"%']);
