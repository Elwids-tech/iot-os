-- 20261231_portal_forge_colours.sql: an installed portal opens in the colours of Forge, the
-- default look (ADR-073).
update api_go_test.examples set example = replace(example::text, '#f3f6f9', '#f3f4f6')::json
where name like 'bootstrap.manifest%';
