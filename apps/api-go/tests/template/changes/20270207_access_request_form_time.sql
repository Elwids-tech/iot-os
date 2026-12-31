-- 20270207_access_request_form_time.sql: the public sites' form says how long its page was
-- open, and is refused without it, so what the recorded people sent says so too. The one
-- refused for sending too many never gets that far, and its answer is compared as written.
update api_go_test.examples
set example = case jsonb_typeof(example::jsonb #> '{request,body}')
    when 'string' then jsonb_set(example::jsonb, '{request,body}', to_jsonb((example::jsonb #>> '{request,body}') || '&form_time=60000'))
    else jsonb_set(example::jsonb, '{request,body,form_time}', '"60000"')
end::json
where name ~ '^access\.(closed|json|site)(\.|$)' and name <> 'access.json.too-many';
