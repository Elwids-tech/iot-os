# Portal on phones

On a phone the portal looks and works like an app: five main screens in a bar at the bottom,
what needs you first, and actions within reach of the thumb
([spec 056](../../specs/056-phone-app/spec.md)). It is the same portal, a progressive web app
that installs from the browser with no app store
([spec 033](../../specs/033-pwa-web-push/spec.md),
[ADR-047](../adr/ADR-047-progressive-web-app-before-native-apps.md)). A store app around it is
a [later step](../roadmap.md#ui).

This is what everyone gets under 768 CSS px, installed or in a browser's tab. Nothing scrolls
sideways or needs zooming. Tablets, landscape phones and computers keep the full layouts. How
the kit does it is in the design system's [Phones](../dev/design-system.md#phones) section.

Code: portal [`src/shell`](../../apps/portal/src/shell) (the tab bar, the menu and back),
[`src/alerts`](../../apps/portal/src/alerts),
[`src/home/PhoneHome.tsx`](../../apps/portal/src/home/PhoneHome.tsx),
[`src/devices/PhoneDevices.tsx`](../../apps/portal/src/devices/PhoneDevices.tsx),
[`src/devices/PhoneOverview.tsx`](../../apps/portal/src/devices/PhoneOverview.tsx),
[`src/dashboards`](../../apps/portal/src/dashboards); kit
[`page-header`](../../packages/ui/src/components/page-header.tsx),
[`tab-bar`](../../packages/ui/src/components/tab-bar.tsx),
[`filter-sheet`](../../packages/ui/src/components/filter-sheet.tsx),
[`data-table`](../../packages/ui/src/components/data-table.tsx) and
[`collection-page`](../../packages/ui/src/templates/collection-page.tsx); tests
`e2e/phone*.spec.ts` ([Testing](#testing)).

## Moving around

A bar at the bottom of the screen has the five main screens: **Home**, **Alerts**, **Devices**,
**Dashboards** and **Assistant**. A tab shows only for what you may open, and Assistant only
where it is on. The number on **Alerts** counts the active alerts that wait for you: assigned
to you, or sent to you and assigned to nobody.

- Another tab opens where you left it: the same device, filter and place on the page. The
  tab you are on leads to its main screen, and there to the top of the page. This lasts
  until the app is closed, you sign out or you switch organization.
- Back, in the header or as the phone's gesture, leads to the screen you came from. When a
  notification opened the installed app on an alert, back leads to the alerts.
- The bar makes way for a page's own bar (**Acknowledge alert**, **Save**) and for the
  keyboard.

Everything else is in the **menu**, opened by the organization's name on Home and by the
menu button on the other main screens: the organization and switching it, search, Reports,
Automations, Hierarchy, Gateways, Overrides and Discovery, the pages made for a computer, Help
and Support, and your own pages (appearance, notifications, security, signing out).

## Pages that work on a phone

| Page | On a phone |
| --- | --- |
| Sign-in, password reset, invitation | The card spans the screen with 16 px sides. An alert link opened while signed out signs in and then opens that alert. |
| Home | How many active alerts wait for you, or that none do and how many the organization has. The first one, the most severe and then the newest, is shown in full: its newest value and age, the limit and a chart when it watches one reading against one limit, and otherwise a sentence. **Acknowledge** and **Ask why** are on it; up to four more follow with their check. Below: devices, commands and automations that need a look, your dashboards, **Running** (devices, automations, new data sources) and recent commands. Alerts are asked for every 15 seconds. A part that cannot be loaded says so, and the rest stays. |
| Alerts | **For you**, **All active** and **Cleared**, with what is not acknowledged first. A row says why it is there and has a check that acknowledges it, where you may. Search and filters are icons in the header; **More actions** has **Select**, sorting, the event log and **What I was told** ([alerts](alerts.md#on-a-phone)). |
| Alert detail | What happened comes first, with the newest value large. **Ask why** and **Acknowledge alert** (for people who manage devices and anyone the alert told) are in a bar at the bottom of the screen, which then says who acknowledged it. The assignee picker is full width and the facts read as label and value rows. Email deliveries are cards with the recipient, status and attempts, and **Retry email** on a failed one. A link to an alert that is gone, or that you can no longer see, says *This alert isn't available* and nothing more. |
| Devices | One row for each device: its state, name, place and the one reading that stands for it, with its age. The reading is what its most severe active alert watches, in that alert's color, or else the first of its profile. **Offline**, **Not set up**, **No valid reading** and **No readings yet** stand in its place; a stale one is muted, with its age marked. The views are **All**, **Online**, **Offline** and **Needs setup**; filters are an icon in the header, and **More actions** has **Select** and the order. Selected devices can be placed, moved to another organization and exported. Quick edit and the rest of a row's menu are on the device's own page. |
| A device | The open alert, the main reading with its chart, the other readings as tiles (tap one for its chart and thresholds), then the controls, activity, location and details. **Data** lists every reading and compares them; **Commands and history** is a screen of its own ([devices](devices.md#on-a-phone)). |
| Dashboards | Starred dashboards first, each with when you last opened it and its folder; a star moves one there. The views stay above the list, search and filters are icons in the header, and **More actions** has making and importing one, **Select** and the order. **Select** holds what a row's menu does on a computer. |
| A dashboard | Panels in the order they read on a computer (top to bottom, then left to right). Gauges and single figures that follow each other stand two to a row; every other panel takes the full width, and so does every panel with text at 200%. Each kind keeps a readable height, which grows with the text. A wide table scrolls sideways inside its panel. **Time range** opens a sheet with every time control. The star is in the header; sharing, kiosk mode, the context panel, export and versions are under **More actions**. |
| Assistant | A tab of its own, with **All conversations** and **New conversation** in the header. The message box stays at the bottom, and above the keyboard while you write. An answer goes on while you are on another page. **Ask why** and **Ask the assistant** on other pages open the same conversation over the page, and closing it leads back. |
| Personal notification settings | Fits the screen. |

The header is one row. A main screen has its title, its tools and the menu; a screen further
in has back, its title and one action. The rest is behind **More actions**, which ends with
**Ask the assistant** and **Help** on every page. A long title wraps to two lines. There is no
bell: the number on **Alerts** counts what waits for you, and **What I was told** has the bell's
list. Search, Help and the assistant fill the screen.
Buttons and fields are drawn 36 px tall, and a button answers to a tap within 44 px.
Fields use 16 px text so iOS does not zoom in. Pages still fit with the phone's text at
200%; long rows wrap.

## Pulling a page down

In the installed app, pulling a page down from its top asks again for everything it shows
(`refreshPage`). What was there stays until the new answer is in, and a message says when a part
kept its old values, or that the phone is offline. Pages also refresh by themselves, so nothing
depends on the gesture. A browser's tab keeps the browser's own pull, which reloads the page. The
gesture is off on the assistant's page, in kiosk mode, and while a form or comment holds unsaved
words.

## The filter sheet

Lists show one **Filters** button with the number of active filters. It opens a sheet
from the bottom of the screen holding every filter the computer layout has: on Alerts
what to show (Active, Cleared, Both), Grouped or Individual, acknowledgement,
**Assigned to me**, kind, device, place, workflow and **Opened while muted**. Changes apply as you make them. **Clear
filters** returns to the default view and **Done** closes the sheet.

## Desktop only

Reachable on a phone, but laid out for a computer:

- **Editing dashboards.** A dashboard on a phone offers no **Edit**; **More actions**
  says *Editing needs a larger screen* where Edit would be. A link that opens a dashboard for editing opens it to
  read. The computer layout is never changed from a phone.
- **Automations, device profiles and device adapters**, and the other settings pages.

## Installing

**Install app**, in the phone's menu and in the user menu of a computer, installs the portal
where it isn't installed already.
The portal never shows install banners or prompts by itself.

| Where | What **Install app** does |
| --- | --- |
| Chrome, Edge or Samsung Internet on Android; Chrome or Edge on a computer | Opens the browser's own install prompt. |
| Safari on iPhone and iPad (iOS and iPadOS 16.4 or later) | Shows the steps: Share → **Add to Home Screen**, then open it from the Home Screen and sign in there once. |
| Other browsers | Points to the browser's menu (**Install app**, **Add to Home screen**, or **File → Add to Dock** in Safari on a Mac). |

The installed app opens in its own window, with the portal's name (*IoT OS*) and icon,
where the portal normally lands. **Install app** is hidden inside the installed app.

On iPhone and iPad the installed app keeps its own storage and sign-in, separate from
Safari's, so the person signs in once inside it.

On a billing account's [portal address](branding.md#the-installed-app) the installed
app carries that account's product name and icon instead: the manifest and the icon
files are answered per host. An app installed from one address is separate from one
installed from another, or from the platform's.

The icon is drawn from one SVG, `apps/portal/icons/app-icon.svg`. After changing it,
run `pnpm --filter @iot-os/portal icons` and commit the PNGs it writes to
`apps/portal/public/`; the image build needs no image tooling.

## Offline

The portal keeps no alerts, readings or other organization data on the device.

- **Opening without a connection** shows *You're offline. Alerts and readings need a
  connection.* with **Try again**, and nothing from an earlier session. It loads by
  itself once the API answers again.
- **Losing the connection on an open page** shows *You're offline. Values are from …*
  under the page header within 10 seconds. Values already on the page stay, with their
  own age labels, and queries pause until the connection returns.
- **Actions made offline fail at once** with *You're offline. Nothing was saved.*
  Nothing is queued to send later. When the connection drops while an action is on its
  way, the server may have acted before the answer was lost, so the message asks to
  check whether it was saved before trying again.

The connection store in `@iot-os/api-client` (`connection.ts`) decides whether the API
can be reached. It starts from the browser's `online` and `offline` events, and every
API request reports to it: any response is a success, a request with no response is a
failure (`ApiError` with status 0). A network without internet fires no event, so while
the page is visible it also probes the API's `/up`: once as soon as it goes offline (one
lost response then costs no more than a flicker), every 5 s after that, and while online
only after 10 s without a successful request.

## Updates

The service worker (`apps/portal/src/sw.ts`) precaches the app shell only: `index.html`
and the built JavaScript, CSS, fonts and icons. It registers no route for the API, so
nothing from the API host is cached. `runtime-config.js`, which names the API, is
fetched network-first, with the last copy used only when there is no network.

After a release:

- An open portal checks for a new version every 30 minutes while visible and whenever
  it becomes visible again. When one is ready it shows *A new version is available*
  with **Reload**.
- Without **Reload**, the new version runs the next time the app starts, once every
  window of it has closed, or when the browser's own reload restarts the only window
  open. An open page never switches versions underneath itself: the worker keeps
  serving the version it started with until then.
- `<meta name="build-id">` names the running build (`BUILD_ID`, else the git commit,
  else the build time).

The portal image has its own nginx config (`deploy/docker/portal/nginx.conf`): `/sw.js`
and `/manifest.webmanifest` are served `no-cache` and a missing one is a 404, never the
app's `index.html`.

## Push

Alerts reach an installed app, or a browser with push, as notifications
([alerts](alerts.md#push-notifications)). On iPhone and iPad push works only in the app
added to the Home Screen, so **My notifications** shows the install steps there instead
of the button. Elsewhere it works in the browser and in the installed app alike.

A device is one browser profile: the installed app and the browser on the same phone
share it on Android, and are separate on iPhone and iPad, where the app has its own
storage.

Push belongs to the address it was turned on at. Someone who has push on at the
platform's address and then opens a billing account's
[portal address](branding.md#push) is told once that alerts must be turned on again
there. A notification opens on the address that subscribed and shows that address's
icon; a device at one account's address gets no alerts of another account's
organizations.

## Signing out

Signing out removes everything the portal kept in the browser for that person: every
cached response, `sessionStorage` and the personal `localStorage` keys (selected and
last organization, the bell's last chime, dashboard panel display, the
push device this browser registered). The registry is
`apps/portal/src/pwa/personal-state.ts`. Display choices that are not about anyone
stay: theme, skin, palette, the bell's sound switch and table layouts. The app shell in
Cache Storage holds no one's data and stays. Signing out also closes the app's
notifications still on screen and unsubscribes the browser from push, and the API
forgets its device with the session, so the next person never inherits it. It waits on
the browser's push service for 3 seconds at most. Signed-in API responses are sent
`Cache-Control: no-store`, so the browser's HTTP cache keeps none of them.

## Testing

- Unit tests: `pnpm --filter @iot-os/api-client test` (the connection store) and
  `pnpm --filter @iot-os/portal test` (`src/pwa/*.test.ts`).
- `pnpm --filter @iot-os/portal exec playwright test -c playwright.pwa.config.ts` builds
  the portal, serves it with `vite preview` on 4174 with its service worker, and checks
  the manifest, the shell-only cache, the offline screen, the offline notice, that
  nothing is queued, and that a new release reaches the next launch (SC-006).
- The default Playwright config blocks service workers, so mocked specs are unaffected.
- `e2e/push-settings.spec.ts` stubs notification permission, the worker registration and
  `PushManager`; a real push needs the dev stack with a push key (spec 033 quickstart).
- `e2e/phone.spec.ts` and one `e2e/phone-<screen>.spec.ts` for each main screen, in the default
  config, check the phone pages at 320, 360 and 390 px and with text at 200%. `expectPhoneFit`
  holds the rules: no sideways scrolling, 44 px targets, and 16 px text in fields.
- `e2e/phone-inventory.spec.ts` holds that everything the phone had before spec 056 is still
  there, and that any tab is one tap away.
- `e2e/phone-looks.spec.ts` runs the accessibility check on the main screens in every skin and
  palette, in light and dark, and with a customer's brand.
