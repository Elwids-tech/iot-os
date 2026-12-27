-- 20270116_geofence_assignment_target.sql: a geofence's assignment says whether its rule
-- is to be on or off (`target`), which its status alone does not say once it is `failed`.
-- As text: a stored save is known by a hash of the request, whose keys keep their order.
update api_go_test.examples
set example = regexp_replace(regexp_replace(example::text,
    '("applied_geofence_revision"\s*:\s*(?:\d+|null)\s*,\s*"status"\s*:\s*"removing"\s*,)', '\1"target":"inactive",', 'g'),
    '("applied_geofence_revision"\s*:\s*(?:\d+|null)\s*,\s*"status"\s*:\s*"(?!removing)\w+"\s*,)', '\1"target":"active",', 'g')::json
where name ~ '^(apps\.geofences|fences)\.(index|show|store|update)';
