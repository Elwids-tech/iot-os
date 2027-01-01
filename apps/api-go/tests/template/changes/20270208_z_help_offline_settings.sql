-- 20270208_z_help_offline_settings.sql: the guides tell of offline settings and mutes (spec 018,
-- US5). What changed in each guide, as it is answered now: a section given by its id alone is as
-- it was. A list keeps the fields it had of a guide.
create or replace function pg_temp.offline_guides() returns jsonb language sql as $$ select $guides${
 "alerts": {
  "revision": 9,
  "questions": [
   "How do I add an alert?",
   "Does acknowledging an alert clear it?",
   "How do I assign an alert to a colleague?",
   "How do I acknowledge repeated alerts at once?",
   "Why did the alert bell not play a sound?",
   "Why did a device offline alert open?",
   "Why did nobody get an email for an offline alert?",
   "How do I mute offline alerts during maintenance?"
  ],
  "chunks": [
   {
    "id": "purpose"
   },
   {
    "id": "before-you-start"
   },
   {
    "id": "steps"
   },
   {
    "id": "offline-alerts",
    "title": "Offline alerts",
    "html": "<p>Every active device is watched for going offline. An offline alert opens after the device has been offline for its grace period without a break, and clears by itself once it has been back as long. The grace period is 2 minutes unless it is set, and a device that drops and returns within it raises no alert.</p>\n<ul>\n<li><strong>Death certificate</strong>: the device announced that it was going offline.</li>\n<li><strong>Missed check-in</strong>: the device has been silent for longer than its <strong>Offline after</strong>. The alert shows when the platform last heard from it and, for a device whose readings carry their own time, when its last reading was taken.</li>\n<li><strong>Gateway offline</strong>: one alert for a gateway lists every device behind it, instead of one alert per device. When the gateway returns, a device that still does not report gets its own alert once its own Offline after has passed.</li>\n</ul>\n<p><strong>Offline after</strong> is automatic unless the device or its profile sets it: three times how often the device usually reports, plus the polling interval for a device whose readings are fetched from a vendor’s service, at least 15 minutes and at most 7 days. A device reporting every 2 minutes through a 5-minute poll is offline after 15 minutes; one reporting once a day, after 3 days. Messages a device sends together, a few seconds apart, count as one report, so a sensor that sends two messages every two hours reports every two hours. Until a device has sent three reports it is still learning and is judged only by a death certificate. The alert shows the threshold it used and the intervals it came from.</p>\n<p>Platform maintenance never raises an offline alert: restarts, deploys, a lost broker connection, and an adapter being redeployed, restarted or paused show the device as unknown instead, and the time the platform could not hear it does not count as silence. Deactivating a device ends its open alert with the reason instead of clearing it.</p>\n<p>To change when a device counts as offline, how long an alert waits, or its severity, or to turn its offline alerts off, open the profile’s <strong>Offline alerts</strong> tab, or the device’s <strong>Connectivity</strong> tab for one device. <a href=\"/help/devices#offline-settings\">Read the devices guide</a>.</p>\n<p>Offline alerts send nothing yet: no email and no bell notification. They appear on this page, in the sidebar’s <strong>Alerts</strong> count, in the Event log, on the device page, and in the device list.</p>\n"
   },
   {
    "id": "mute-offline-alerts",
    "title": "Mute offline alerts",
    "html": "<p>Mute offline alerts before planned work, so that it opens nothing in the inbox. This needs permission to manage devices.</p>\n<ol>\n<li>Open the device, gateway, or place, open its <strong>⋯</strong> menu, and choose <strong>Mute offline alerts…</strong>. For every device of a profile, open the profile’s <strong>Offline alerts</strong> tab and choose <strong>Mute…</strong>.</li>\n<li>Choose how long: 1 hour, 8 hours, 1 day, or <strong>Until a date and time</strong>, at most 30 days ahead.</li>\n<li>Give a reason if it helps others, and choose <strong>Mute</strong>.</li>\n</ol>\n<p>A gateway’s mute covers the devices behind it, and a place’s covers every device in it and below it. An alert that opens meanwhile is kept out of the inbox, the counts, and the Event log; choose <strong>Filters</strong>, then <strong>Muted</strong>, to see it. When the mute ends, an alert that is still open appears. An alert that was open before the mute stays in the inbox, and automations keep running.</p>\n<p>The mutes in effect are listed at the top of <strong>Alerts</strong>, with who set each one, why, and until when. Choose <strong>End mute</strong> there or on the muted page to end one early.</p>\n"
   },
   {
    "id": "expected-result"
   },
   {
    "id": "troubleshooting"
   },
   {
    "id": "related-guides"
   }
  ]
 },
 "devices": {
  "revision": 12,
  "chunks": [
   {
    "id": "purpose"
   },
   {
    "id": "before-you-start"
   },
   {
    "id": "steps",
    "title": "Steps",
    "html": "<ol>\n<li>Open <strong>Devices</strong> and choose <strong>Add device</strong>.</li>\n<li>Choose how it sends its data: <strong>It speaks Sparkplug B</strong>, <strong>Through a gateway</strong>, manufacturer data where adapters are on, or <strong>It’s already sending data</strong> for a source that is waiting.</li>\n<li>Choose a published device profile, name the device, and choose <strong>Continue</strong>.</li>\n<li>Put the connection settings on the device, then check the connection and match its measurements to the profile.</li>\n<li>Activate, then inspect <strong>Overview</strong>, <strong>Measurements</strong>, and <strong>History</strong>.</li>\n<li>On <strong>Connectivity</strong>, the <strong>Offline detection</strong> panel shows whether the device is watched for going offline: when the platform last heard from it, when its last reading was taken, how often it usually reports, its polling interval if it is polled, and the offline settings in effect.</li>\n</ol>\n<p>To onboard many sources of one type behind one gateway at once (this needs both device management and activation permission):</p>\n<ol>\n<li>Open <strong>Connect → Discovery</strong> and filter by the gateway. Search to narrow the sources if needed.</li>\n<li>Select sources, or choose <strong>Select all N matching</strong> to select every matching source across pages. Sources that already have a device cannot be selected.</li>\n<li>Choose <strong>Bulk actions</strong>, then <strong>Onboard selected</strong>, pick a published profile, and set the device names, for example <code>Meter {device_id}</code>. Check the preview and the match summary: sources missing a metric the profile needs are skipped.</li>\n<li>Choose <strong>Onboard</strong>. The run panel shows each source's progress. Devices become active once the runtime confirms them.</li>\n<li>If some sources failed, choose <strong>Retry failed</strong>. Skipped sources need their own setup or a different profile.</li>\n</ol>\n<p>A run takes at most 500 sources. Running the same selection again creates no second device for any source.</p>\n<p>To track a gateway’s own health, such as its uptime, connection and device counts, add the gateway itself as a device:</p>\n<ol>\n<li>Open <strong>Devices → Add device</strong> and choose <strong>Through a gateway</strong>.</li>\n<li>Pick the gateway and tick <strong>The gateway itself</strong> instead of entering a device ID.</li>\n<li>Use the suggested gateway health profile. If the organization has none, choose <strong>Create gateway health profile</strong> (this needs permission to create and publish profiles); it is created and published with the metrics gateways built with the embedded SDK report.</li>\n<li>Name the device and continue. Once the gateway is connected, review its metrics and activate as usual.</li>\n</ol>\n<p>A gateway’s own metrics can be added as one device only.</p>\n<p>For firmware written with the platform’s embedded SDK, a device that connects directly has a <strong>Firmware</strong> group in <strong>Device actions</strong> (this needs connection-management permission). <strong>Download settings</strong> gives the private connection settings to unpack into a firmware starter’s <code>config/</code> folder. <strong>Download firmware kit</strong> gives a starter for the device’s profile and a chosen microcontroller with the settings already in place. Starters without credentials come from the profile’s <strong>Firmware</strong> tab. <a href=\"/help/firmware\">Read the firmware guide</a>.</p>\n<p>While adding a device that connects directly, the connection step offers <strong>I’m writing the firmware</strong>. Choose it, pick the microcontroller or platform, then choose <strong>Download starter</strong> for a starter for the device’s profile. With connection-management permission, <strong>Download firmware kit</strong> gives the starter with this device’s settings in place. <strong>Download setup bundle</strong> works as before.</p>\n<p>For a gateway, open it from <strong>Gateways</strong> and choose <strong>Firmware</strong> (or <strong>Firmware</strong> in the gateway’s row menu):</p>\n<ol>\n<li>Keep the preselected gateway health profile, or choose another. Without a published <code>gateway-health</code> profile, the SDK’s default health metrics are used.</li>\n<li>Check the device types, one published profile for each kind of device the gateway reads, up to 8. With nothing saved yet, the profiles of the devices already behind the gateway are suggested.</li>\n<li>Choose the microcontroller or platform, then <strong>Download starter</strong>.</li>\n<li>With connection-management permission, <strong>Download settings</strong> gives the gateway’s private settings and <strong>Download full kit</strong> gives the starter with them in place. Your choices are saved on the gateway for the next person who opens it.</li>\n</ol>\n"
   },
   {
    "id": "expected-result",
    "title": "Expected result",
    "html": "<p>The directory shows one status per device, from its lifecycle, configuration and presence. The device workspace provides applied configuration and latest data.</p>\n<p>The tabs above the list show <strong>All</strong>, <strong>Online</strong>, <strong>Offline</strong> and <strong>Needs setup</strong> devices, each with its count. <strong>Filters</strong> narrows the list by the other statuses, place, lifecycle and profile. <strong>Group by</strong> gathers the rows of the page by status, profile, gateway or place; a group's box selects its devices. Archived devices are hidden by default; the list footer says how many, and <strong>Show</strong> (or Lifecycle <strong>All</strong>) includes them.</p>\n<p>While an offline alert is open for a device, the list and the device page show it as <strong>Offline</strong> with the cause, such as “missed check-in” or “offline because gateway <em>name</em> is offline”, even if its connection still looks online. The <strong>Offline alert</strong> status filter lists only those devices. <a href=\"/help/alerts#offline-alerts\">Read the alerts guide</a>.</p>\n<p>The <strong>Offline detection</strong> panel’s state says how the device is being judged:</p>\n<ul>\n<li><strong>Waiting for first report</strong>: nothing has arrived since monitoring started, so it is never alerted.</li>\n<li><strong>Learning how often it reports</strong>: fewer than three reports so far (messages sent together, a few seconds apart, count as one); only a death certificate counts until the third.</li>\n<li><strong>Monitored</strong>, <strong>Going offline</strong> (within its grace period), <strong>Offline</strong>, or <strong>Coming back</strong>.</li>\n<li><strong>Offline since before monitoring started</strong>: it was already silent when monitoring began; it is watched again from its next report.</li>\n<li><strong>Adapter restarting</strong>, <strong>Adapter paused</strong> or <strong>Paused by the platform</strong>: the platform cannot hear it for a reason of its own, so silence is not counted.</li>\n</ul>\n"
   },
   {
    "id": "offline-settings",
    "title": "Offline settings",
    "html": "<p>A device’s offline settings come from its profile, and the profile’s from the platform’s defaults. Someone who may manage devices changes them, and they take effect when saved, without publishing the profile or activating the device.</p>\n<ol>\n<li>For every device of a profile, open the profile’s <strong>Offline alerts</strong> tab. For one device, open its <strong>Connectivity</strong> tab and choose <strong>Change settings</strong>.</li>\n<li>Change what you need and leave the rest as it is:\n<ul>\n<li><strong>Offline alerts</strong>: on or off.</li>\n<li><strong>Connection</strong>: <strong>Stays connected</strong> counts a lost connection as offline. <strong>Connects to report</strong> is for a device that disconnects between readings, so only silence counts.</li>\n<li><strong>Offline after</strong>: how long the device may be silent. <strong>Automatic</strong> learns it from how often the device reports.</li>\n<li><strong>Grace period</strong>: how long the device must stay offline before an alert opens.</li>\n<li><strong>Severity</strong>: critical, warning, or info.</li>\n</ul>\n</li>\n<li>Save.</li>\n</ol>\n<p>If <strong>Offline after</strong> is shorter than the time a device goes between reports, the page says <strong>Offline after is too short</strong> and offers a time that fits. A device cannot go back to <strong>Automatic</strong> while its profile sets a time.</p>\n<p>During planned work, mute the alerts instead of turning them off: open the device’s <strong>⋯</strong> menu and choose <strong>Mute offline alerts…</strong>. <a href=\"/help/alerts#mute-offline-alerts\">Read the alerts guide</a>.</p>\n"
   },
   {
    "id": "troubleshooting"
   },
   {
    "id": "related-guides"
   }
  ]
 },
 "gateways": {
  "revision": 4,
  "chunks": [
   {
    "id": "purpose"
   },
   {
    "id": "before-you-start"
   },
   {
    "id": "steps"
   },
   {
    "id": "expected-result",
    "title": "Expected result",
    "html": "<p>You can determine which gateway supplies a source and whether the platform has recently seen activity.</p>\n<p>When a gateway with two or more active devices goes offline, by announcing it or by falling silent together with all of its devices, one <strong>Gateway offline</strong> alert opens after the grace period, 2 minutes unless it is set, and lists its devices, instead of one alert per device. The gateway’s page shows the open alert, and its devices show “offline because gateway <em>name</em> is offline”. When the gateway returns and stays back as long, the alert clears; a device that still does not report then gets its own alert once its own <strong>Offline after</strong> has passed. <a href=\"/help/alerts#offline-alerts\">Read the alerts guide</a>.</p>\n<p>Before work on a gateway, open its <strong>⋯</strong> menu and choose <strong>Mute offline alerts…</strong>: the gateway and every device behind it stay out of the inbox until the time you choose. <a href=\"/help/alerts#mute-offline-alerts\">Read how muting works</a>.</p>\n"
   },
   {
    "id": "troubleshooting"
   },
   {
    "id": "related-guides"
   }
  ]
 },
 "profiles": {
  "revision": 4,
  "chunks": [
   {
    "id": "purpose"
   },
   {
    "id": "before-you-start"
   },
   {
    "id": "steps",
    "title": "Steps",
    "html": "<ol>\n<li>Open <strong>Device profiles</strong>, create or select a profile, and complete its identity in <strong>Overview</strong>.</li>\n<li>Add the device’s parameters in <strong>Parameters</strong>.</li>\n<li>Add calculations or alarm templates where needed.</li>\n<li>Save the draft. Each save is checked automatically.</li>\n<li>Choose <strong>Publish version</strong> in the profile header, or open <strong>Review</strong> first to see what the version contains.</li>\n<li>Apply the chosen published revision through each device’s configuration.</li>\n</ol>\n<p>To set when the profile’s devices count as offline and how severe the alert is, open <strong>Offline alerts</strong>. It is not part of a version: it takes effect when saved, for every device of the profile. <a href=\"/help/devices#offline-settings\">Read about offline settings</a>.</p>\n<p>To write firmware for a published profile, open <strong>Firmware</strong>, choose the microcontroller or platform and how the device connects, and choose <strong>Download starter</strong>. The starter holds the SDK, this profile’s metrics and instructions for an AI coding agent, and no credentials. A device’s connection settings come from its own page. <a href=\"/help/firmware\">Read the firmware guide</a>.</p>\n"
   },
   {
    "id": "expected-result"
   },
   {
    "id": "troubleshooting"
   },
   {
    "id": "related-guides"
   }
  ]
 }
}$guides$::jsonb $$;
create or replace function pg_temp.offline_guide(guide jsonb) returns jsonb language sql as $$
    select case when changed is null then guide else
        guide || jsonb_build_object('revision', changed -> 'revision')
        || case when guide ? 'questions' and changed ? 'questions' then jsonb_build_object('questions', changed -> 'questions') else '{}' end
        || case when guide ? 'chunks' then jsonb_build_object('chunks', (
            select jsonb_agg(coalesce(was.section, '{}') || now.section order by now.n)
            from jsonb_array_elements(changed -> 'chunks') with ordinality as now(section, n)
            left join jsonb_array_elements(guide -> 'chunks') as was(section) on was.section -> 'id' = now.section -> 'id')) else '{}' end
        end
    from (select pg_temp.offline_guides() -> (guide ->> 'slug') as changed) as found
$$;
create or replace function pg_temp.offline_guide_all(guides jsonb) returns jsonb language sql as $$
    select coalesce(jsonb_agg(pg_temp.offline_guide(g) order by n), '[]') from jsonb_array_elements(guides) with ordinality as each (g, n)
$$;
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', case
    when jsonb_typeof(example::jsonb #> '{response,body,data}') = 'array' then pg_temp.offline_guide_all(example::jsonb #> '{response,body,data}')
    when example::jsonb #> '{response,body,data,articles}' is not null then
        jsonb_set(example::jsonb #> '{response,body,data}', '{articles}', pg_temp.offline_guide_all(example::jsonb #> '{response,body,data,articles}'))
    else pg_temp.offline_guide(example::jsonb #> '{response,body,data}') end)::json
where name like 'help.%' and example::text ~ '"slug": ?"(alerts|devices|gateways|profiles)"';

-- The profiles' guide speaks of alerts now, so a search for them finds it, before the reports'.
update api_go_test.examples set example = jsonb_set(example::jsonb, '{response,body,data}', (
    select jsonb_agg(guide order by position, part)
    from jsonb_array_elements(example::jsonb #> '{response,body,data}') with ordinality as was(found, position)
    cross join lateral (values (2, found), (1, case when found ->> 'slug' = 'reports' then (
        select g from api_go_test.examples every, jsonb_array_elements(every.example::jsonb #> '{response,body,data}') as g
        where every.name = 'help.admin.index' and g ->> 'slug' = 'profiles') end)) as now(part, guide)
    where guide is not null))::json
where name = 'help.admin.search.context';
