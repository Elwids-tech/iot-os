-- 20261229_automation_plain_words.sql: the automation assistant names readings, limits and
-- times as a person would, not by their keys and seconds (spec 045, research R13).
update api_go_test.examples set example = replace(replace(example::text,
    'tell the user to check the binding''s freshness in the editor against how often the device really reports, because readings that arrive later than that will be ignored.',
    'tell the user in plain words after how many minutes a reading is ignored as too old, and to check in the editor that the device reports more often than that.'),
    '**bold** for the key point, and `code` for exact values and field names.',
    '**bold** for the key point. Write for someone who has never seen the schema: name a reading by its label, a comparison in words such as above or below, and a time in minutes or hours, never a key, a field, a node type or a number of seconds.')::json
where name like 'assistant-%';
