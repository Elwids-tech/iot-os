-- 20261223_assistant_cached_tokens.sql: what the provider kept of a prompt is charged at
-- its own price (spec 045, research R2), so the recorded reply by Claude Haiku costs
-- 0.000504 USD instead of 0.000582. As text, for the keys to keep their order.
update api_go_test.examples
set example = replace(replace(example::text, '"cost_usd":0.000582', '"cost_usd":0.000504'), '"spent_usd":1.461877', '"spent_usd":1.461799')::json
where name = 'assistant-automation-replies.effects';
