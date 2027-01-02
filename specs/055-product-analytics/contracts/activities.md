# Contract: the list of activities

`contracts/analytics/v1/activities.json` is the contract once written; this is what it must
say. Adding an activity or a detail changes that file, the portal's typed list, the API's copy
and the documentation together. Removing or renaming one is a new version only if its meaning
changes; an old page's activity is otherwise dropped.

## Kinds of detail

| Kind | Allowed |
| --- | --- |
| `id` | A UUID of the platform |
| `count` | A whole number, 0 to 10,000 |
| `flag` | True or false |
| `word` | One word of the detail's own list |
| `words` | Up to 20 different words of the detail's own list |

There is no kind for free text, so none can be sent. A detail is required unless marked `?`.

## Dashboards (`module: dashboards`)

| Activity | Details |
| --- | --- |
| `dashboard_opened` | `dashboard` id · `from` word: `library`, `home`, `place`, `panel_link`, `other` · `mode` word: `normal`, `kiosk` · `panel_count` count · `can_edit` flag |
| `dashboard_create_started` | `method` word: `blank`, `template`, `profile`, `import`, `duplicate`, `device` |
| `dashboard_created` | `dashboard` id · `method` as above · `panel_count` count |
| `dashboard_edit_started` | `dashboard` id · `by` word: `person`, `assistant` |
| `panel_editor_opened` | `dashboard` id · `panel_type` · `is_new` flag |
| `panel_editor_closed` | `dashboard` id · `panel_type` · `is_new` flag · `result` word: `applied`, `cancelled` |
| `dashboard_save_failed` | `dashboard` id · `reason` word: `panel_open`, `no_name`, `invalid_panel`, `changed_elsewhere`, `refused`, `unreachable` · `panel_type`? |
| `dashboard_saved` | `dashboard` id · `panels_added` count · `panels_removed` count · `panel_count` count |
| `dashboard_edit_discarded` | `dashboard` id · `panels_added` count |
| `dashboard_access_changed` | `dashboard` id · `access` word, as the API's `access` |
| `dashboard_view_changed` | `dashboard` id · `control` word: `range`, `compare`, `refresh` |

`panel_type` is a word: the keys of the portal's `widgetRegistry` (`status`, `gauge`, `table`,
`controls`, `device_health`, `timeseries`, `consumption`, `state_history`, `color_history`,
`location`, `alerts`, `text`). A test fails when the registry has one the list does not.

## Alerts (`module: alerts`)

| Activity | Details |
| --- | --- |
| `alerts_viewed` | `grouping` word: `grouped`, `individual` · `filters` words: `condition`, `acknowledged`, `assignee`, `kind`, `device`, `place`, `automation`, `search` |
| `alert_bell_opened` | `unread` word: `0`, `1-5`, `6-20`, `21+` |
| `alert_opened` | `alert` id · `via` word: `bell`, `email`, `push`, `list`, `dashboard`, `other` · `kind` word, as the API's alert kinds · `condition` word: `active`, `cleared` · `acknowledged` flag · `age` word: `under_5m`, `under_1h`, `under_1d`, `older` |
| `alert_acknowledged` | `alert` id? · `where` word: `detail`, `list`, `occurrences`, `dashboard` · `count` count |
| `alert_assigned` | `alert` id · `to` word: `self`, `other`, `nobody` |
| `alert_commented` | `alert` id |
| `alert_delivery_retried` | `alert` id · `channel` word: `email`, `push` |
| `alert_mute_changed` | `automation` id · `length` word: `1h`, `8h`, `1d`, `until_unmuted`, `unmuted` |
| `alert_recipients_saved` | `automation` id · `recipient_count` count |
| `my_notifications_saved` | `email` flag · `push` flag |

`filters` names what is in use and never holds a value: `search` says that somebody searched,
not for what. `alert` is left out of `alert_acknowledged` when several were acknowledged.
