-- 20270208_offline_settings.sql: a device's offline settings have a revision, overrides, a
-- warning and a mute (spec 018, US5); none of the recorded devices has any. Only the
-- response passes through jsonb, which sorts keys: what a request sent is stored as it came.
update api_go_test.examples set example = (
    select json_object_agg(key, case when key = 'response' then jsonb_set(value::jsonb, '{body,data}', (value::jsonb #> '{body,data}') ||
        '{"revision": 0, "overrides": {"enabled": null, "style": null, "offline_after_seconds": null, "grace_seconds": null, "severity": null}, "warning": null, "mute": null}')::json
        else value end)
    from json_each(example))
where (example::jsonb #> '{response,body,data}') ?& array['effective', 'inherited_from', 'style_locked', 'state'];

-- Starting a configuration also sends the runtime the device's offline settings, whose poll
-- interval comes from its data source.
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,outbox}', (
    select jsonb_agg(sent order by position, part)
    from jsonb_array_elements(example::jsonb #> '{response,body,outbox}') with ordinality as was(type, position)
    cross join lateral (values (1, type), (2, case when type = '"device.activate.v1"' then '"device.connectivity-settings.v1"'::jsonb end)) as now(part, sent)
    where sent is not null))::json
where name in ('adapter-sources-activate.effects', 'adapter-servers-deploys.effects');

-- A device's health says its offline settings, where each comes from, and its mute. The
-- answer is in the example twice, as an object and as JSON in a text; a device that a data
-- source feeds connects to report, and the recorded one is polled every 5 minutes.
create or replace function pg_temp.with_offline_settings(answer text, fed boolean) returns text language sql as $$
    select replace(replace(answer, '"open_alert":', added || '"open_alert":'),
        '\"open_alert\":', replace(added, '"', '\"') || '\"open_alert\":')
    from (select '"settings":{"enabled":true,"style":"' || case when fed then 'connects_to_report' else 'stays_connected' end
        || '","offline_after_seconds":null,"grace_seconds":120,"severity":"warning","poll_interval_seconds":' || case when fed then '300' else 'null' end
        || '},"settings_from":{"enabled":"default","style":"'
        || case when fed then 'adapter' else 'default' end
        || '","offline_after_seconds":"automatic","grace_seconds":"default","severity":"default"},"suggested_offline_after_seconds":null,"mute":null,' as added) as settings
$$;
update api_go_test.examples set example = pg_temp.with_offline_settings(example::text, name = 'mcp.tool.health.adapter')::json
where name like 'mcp.tool.health%';
