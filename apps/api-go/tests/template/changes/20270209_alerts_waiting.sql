-- 20270209_alerts_waiting.sql: the bell's summary says how many of the person's own alerts
-- wait for somebody to acknowledge them (spec 056). Of the recorded alerts one does, and the
-- two members of its organization were told of it; a super administrator who is not a member
-- has none. Only the response passes through jsonb: what a request sent is stored as it came.
update api_go_test.examples set example = (
    select json_object_agg(key, case when key = 'response' then jsonb_set(value::jsonb, '{body,data,waiting}', case when name like 'bell.%.super' then '0' else '1' end::jsonb)::json
        else value end)
    from json_each(example))
where (example::jsonb #> '{response,body,data}') ? 'newest_unread_activation_id';
