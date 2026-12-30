-- 20270204_report_email.sql: a person's email settings have the switch for report schedules (spec
-- 046, PR 12), on unless they change it. As text: the order of the recorded request counts.
update api_go_test.examples
set example = regexp_replace(example::text, '("operations_access"\s*:)', '"report_email":true,\1')::json
where name like 'notifications.preferences.%' and example::jsonb #> '{response,body,data,ticket_email}' is not null;
