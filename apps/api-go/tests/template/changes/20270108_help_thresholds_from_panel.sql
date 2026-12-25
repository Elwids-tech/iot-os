-- 20270108_help_thresholds_from_panel.sql: the dashboards guide says how thresholds are
-- edited from a panel and made from a panel's own ranges (spec 048 story 7).
update api_go_test.examples set example = replace(example::text,
    $was$<strong>Own colours only</strong> gives the panel ranges of its own. A threshold$was$,
    $now$<strong>Own colours only</strong> gives the panel ranges of its own. <strong>Edit thresholds</strong> changes the reading’s thresholds without leaving the editor. To make ranges you drew on a panel the reading’s, choose <strong>Use for this reading</strong> under them (<strong>Replace the reading’s thresholds</strong> where it already has some), pick every device of the profile or only this one, and confirm: it saves at once, even if you then leave the dashboard unsaved. A threshold$now$)::json
where name like 'help.%' and example::text ~ '"slug": ?"dashboards"';
