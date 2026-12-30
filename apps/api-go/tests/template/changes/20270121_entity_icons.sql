-- 20270121_entity_icons.sql: an entity says its own icon and color, null until somebody
-- chooses them. As text: a stored save is known by a hash of the request, whose keys keep
-- their order.
update api_go_test.examples
set example = regexp_replace(example::text, '("children_count"\s*:)', '"icon":null,"color":null,\1', 'g')::json
where name ~ '^entities\.';
