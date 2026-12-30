-- 20270127_find_devices_place.sql: find_devices says each device's place in the hierarchy, with
-- its path. The devices of these answers stand at their site, or nowhere. The answer is in the
-- example twice, once as text, so its quotes may be escaped.
update api_go_test.examples
set example = regexp_replace(regexp_replace(regexp_replace(example::text,
        '(\\*")site\1:null,', '\1site\1:null,\1place\1:null,', 'g'),
        '(\\*")site\1:(\{\1uuid\1:\1[0-9a-f-]+\1,\1name\1:\1([^"\\]+)\1)\},', '\1site\1:\2},\1place\1:\2,\1path\1:\1\3\1},', 'g'),
        '(path\\*":\\*")Packaging hall', '\1PackagingHall', 'g')::json
where name ~ '^mcp\.tool\.devices(\.|$)';
