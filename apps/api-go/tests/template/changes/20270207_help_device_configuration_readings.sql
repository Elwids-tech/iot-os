-- 20270207_help_device_configuration_readings.sql: the guide to configuring a device follows the
-- page's list of readings, its bar of changes and its history. A list keeps the fields it had of a guide.
create or replace function pg_temp.configuration_readings(guide jsonb) returns jsonb language sql as $$
    select case guide ->> 'slug'
        when 'device-configuration' then replace(replace(replace(replace(guide::text,
            '"revision": 2', '"revision": 3'),
            'Check the parameter mappings. When every parameter has a source metric with the same name and a compatible type, those matches are selected for you; choose <strong>Review</strong> to see them. <strong>Convert units</strong> appears on a row only when the source may need a conversion.',
            'Check <strong>Readings</strong>. Each row shows a metric the device sends and the reading it is saved as. When every reading has a metric with the same name and a compatible type, those matches are selected for you. Rows under <strong>Needs attention</strong> come first. Open a row to choose another metric, convert units or allow commands.'),
            '<li>Choose <strong>Apply</strong>. It saves', '<li>Check the changes listed at the bottom of the page, then choose <strong>Apply</strong>. It saves'),
            '<li>Wait for the runtime result and check new readings.</li>',
            '<li>Wait for the runtime result and check new readings.</li>\n<li>To return to an earlier configuration, choose <strong>History</strong>. It lists what each configuration changed.</li>')::jsonb
        else guide end
$$;
create or replace function pg_temp.configuration_readings_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.configuration_readings(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.configuration_readings_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.configuration_readings_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.configuration_readings(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"device-configuration"';
