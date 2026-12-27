-- 20270115_impersonation_ends_recorded.sql: a super administrator who lost the role while
-- acting as someone is signed out by leaving, and the activity log now says that it ended.
update api_go_test.examples
set example = jsonb_insert(example::jsonb, '{response,body,activity,-1}',
    jsonb_set(jsonb_set(jsonb_set(example::jsonb #> '{response,body,activity,-1}',
        '{event}', '"user.impersonation_ended"'), '{description}', '"user.impersonation_ended"'),
        '{created_at}', '"2026-03-08T09:02:25+00:00"'), true)::json
where name = 'impersonation.effects';
