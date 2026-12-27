-- 20270118_state_names_asked_again.sql: saving a point map with a state command asks the
-- server for the states' names also when each has a label, which may be the name of
-- another state. The PHP application asked only when a label was missing.
update api_go_test.examples
set example = (rtrim(rtrim(example::text), '}') || repeat('}', length(rtrim(example::text)) - length(rtrim(rtrim(example::text), '}')) - 1)
	|| ', "runtime": ' || (select commands.example -> 'runtime' from api_go_test.examples commands where commands.name = 'adapter-saves-opcua.update.commands')::text || '}')::json
where name = 'adapter-saves-opcua.update.latest';
