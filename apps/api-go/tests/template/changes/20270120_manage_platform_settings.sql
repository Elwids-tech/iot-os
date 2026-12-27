-- A super administrator's account says that they may manage the platform's features (spec
-- 049). Nobody else's says anything of it.
update api_go_test.examples
set example = jsonb_set(example::jsonb, '{response,body,data,capabilities,manage_platform_settings}', 'true')
where example::jsonb #> '{response,body,data,is_super_admin}' = 'true'
    and jsonb_typeof(example::jsonb #> '{response,body,data,capabilities}') = 'object';
