-- 20270117_polling_start_in_utc.sql: a polling start given in another time zone is kept,
-- and sent to the adapter runtime, as the same moment in UTC: 08:30+02:00 is 06:30. The
-- PHP application dropped the offset.
update api_go_test.examples
set example = replace(example::text, '"start_at":"2026-03-10T08:30:00+00:00"', '"start_at":"2026-03-10T06:30:00+00:00"')::json
where name = 'adapter-workers.job.poll';
