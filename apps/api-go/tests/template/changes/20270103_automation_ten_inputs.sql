-- 20270103_automation_ten_inputs.sql: Correlate inputs and Boolean logic take up to ten
-- inputs, and the automation assistant is told so. As text, for the keys to keep their order.
update api_go_test.examples
set example = replace(example::text,
    'Nodes have id, type, config. Edges have',
    'Nodes have id, type, config. Ports in optional_inputs may stay unconnected: join.v1 and boolean.v1 take 2 to 10 inputs (a to j), so combine several devices in one of each instead of chaining pairs. A join passes input c on through output c, and gives nothing until every connected input has a usable value. Edges have')::json
where example::text like '%Nodes have id, type, config. Edges have%';
