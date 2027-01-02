import { test, expect, type Page } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { mockAssistant } from "./assistant-mock";

const org = "18b842d4-dbe9-44b7-a82f-8409bf31401a";
const gps = "18b842d4-dbe9-44b7-a82f-8409bf314d01";
const meter = "18b842d4-dbe9-44b7-a82f-8409bf314d02";
const geofence = "18b842d4-dbe9-44b7-a82f-8409bf314f01";
const box = "18b842d4-dbe9-44b7-a82f-8409bf314d03";
const light = "18b842d4-dbe9-44b7-a82f-8409bf314d04";
const yard = "18b842d4-dbe9-44b7-a82f-8409bf314e01";
const voltage = "18b842d4-dbe9-44b7-a82f-8409bf314f02";
const base = `/organizations/${org}/alerts`;
// Alert links must be UUIDs; anything else reads as a broken link.
const alertIds = { a1: "a0000000-0000-4000-8000-000000000001", a2: "a0000000-0000-4000-8000-000000000002", a3: "a0000000-0000-4000-8000-000000000003" };
const offlineIds = { box: "a0000000-0000-4000-8000-000000000011", gateway: "a0000000-0000-4000-8000-000000000012", stopped: "a0000000-0000-4000-8000-000000000013" };
const settings = `/organizations/${org}/settings/notifications`;
const now = Date.now();
const ago = (minutes: number) => new Date(now - minutes * 60000).toISOString();
const members = [
  { id: 1, name: "Manager", email: "manager@example.test" },
  { id: 2, name: "Operator Two", email: "operator@example.test" },
];

type Alert = Record<string, unknown> & { uuid: string };
type Operation = { uuid: string; target: string; generation: number; status: string; polls: number };
/** Records a pending deployment the way WorkflowDeploymentService does. */
function start(workflow: Record<string, unknown>, uuid: string, target: string): Operation {
  const generation = (workflow.deployment_generation as number) + 1;
  Object.assign(workflow, {
    deployment_generation: generation,
    deployment_status: "pending",
    pending_operation_uuid: uuid,
  });
  return { uuid, target, generation, status: "pending", polls: 0 };
}
const view = (workflow: Record<string, unknown>, op: Operation) => ({
  uuid: op.uuid,
  generation: op.generation,
  draft_revision: workflow.draft_revision,
  target: op.target,
  status: op.status,
  stopped_reason: null,
  diagnostic: null,
  created_at: new Date().toISOString(),
  completed_at: op.status === "pending" ? null : new Date().toISOString(),
});
/** Device offline alerts (spec 018): a device, a gateway listing two devices, and one monitoring stopped. */
const offlineAlerts = (manage: boolean): Alert[] => {
  const base = {
    severity: "warning",
    workflow_uuid: null,
    workflow_name: null,
    operation_uuid: null,
    condition: "active",
    cleared_at: null,
    acknowledged_at: null,
    acknowledged_by: null,
    acknowledged_by_name: null,
    assignee: null,
    assigned_at: null,
    execution_stopped_reason: null,
    site: { uuid: "s1", name: "Site A", timezone: "UTC" },
    place: null,
    cause: "death_certificate",
    last_observed_at: null,
    threshold_seconds: 900,
    threshold_automatic: true,
    reporting_interval_seconds: 60,
    poll_interval_seconds: null,
    grace_seconds: 120,
    stopped_reason: null,
    muted: false,
    held: false,
    held_count: 0,
    may_acknowledge: manage,
  };
  return [
    {
      ...base,
      uuid: offlineIds.gateway,
      kind: "gateway_offline",
      device_uuid: null,
      device_name: null,
      subject: { type: "gateway", uuid: yard, name: "Yard gateway" },
      devices: [
        { uuid: meter, name: "Energy meter" },
        { uuid: light, name: "RGB light" },
      ],
      devices_total: 2,
      episode: 1,
      activated_at: ago(3),
      offline_since: ago(5),
      last_seen_at: ago(5),
    },
    {
      ...base,
      uuid: offlineIds.box,
      kind: "device_offline",
      device_uuid: box,
      device_name: "Hot work box 2",
      subject: { type: "device", uuid: box, name: "Hot work box 2" },
      devices: [{ uuid: box, name: "Hot work box 2" }],
      devices_total: 1,
      episode: 2,
      cause: "missed_check_in",
      activated_at: ago(8),
      offline_since: ago(10),
      last_seen_at: ago(25),
      last_observed_at: ago(27),
      threshold_seconds: 1020,
      reporting_interval_seconds: 240,
      poll_interval_seconds: 300,
    },
    {
      ...base,
      uuid: offlineIds.stopped,
      kind: "device_offline",
      device_uuid: box,
      device_name: "Hot work box 2",
      subject: { type: "device", uuid: box, name: "Hot work box 2" },
      devices: [{ uuid: box, name: "Hot work box 2" }],
      devices_total: 1,
      episode: 1,
      condition: "cleared",
      activated_at: ago(400),
      cleared_at: ago(390),
      offline_since: ago(402),
      last_seen_at: ago(402),
      stopped_reason: "device_deactivated",
    },
  ];
};

async function setup(page: Page, manage = true, offline = false) {
  const alert = (
    uuid: string,
    workflow: string,
    device: string,
    episode: number,
    extra: Record<string, unknown>,
  ): Alert => ({
    uuid,
    kind: "workflow",
    severity: "warning",
    workflow_uuid: workflow,
    workflow_name: workflow === geofence ? "GPS demo geofence" : "Phase voltage band",
    operation_uuid: uuid,
    device_uuid: device,
    device_name: device === gps ? "GPS tracker" : "Energy meter",
    episode,
    condition: "active",
    activated_at: ago(19),
    cleared_at: null,
    acknowledged_at: null,
    acknowledged_by: null,
    acknowledged_by_name: null,
    assignee: null,
    assigned_at: null,
    execution_stopped_reason: null,
    devices: [{ uuid: device, name: device === gps ? "GPS tracker" : "Energy meter" }],
    devices_total: 1,
    place: null,
    may_acknowledge: manage,
    ...extra,
  });
  const state = {
    alerts: [
      alert(alertIds.a3, geofence, gps, 3, {}),
      alert(alertIds.a2, voltage, meter, 2, {
        condition: "cleared",
        activated_at: ago(130),
        cleared_at: ago(100),
        acknowledged_at: ago(120),
        acknowledged_by: 1,
        acknowledged_by_name: "Manager",
      }),
      alert(alertIds.a1, geofence, gps, 1, {
        condition: "cleared",
        activated_at: ago(300),
        cleared_at: ago(280),
        assignee: members[1],
        assigned_at: ago(290),
      }),
      ...(offline ? offlineAlerts(manage) : []),
    ],
    comments: [] as Record<string, unknown>[],
    queries: [] as URLSearchParams[],
    acknowledgements: [] as Record<string, unknown>[],
    eventQueries: [] as URLSearchParams[],
    preferences: {
      revision: 0,
      email_enabled: true,
      operations_access: false,
      grid: Object.fromEntries(
        ["workflow", "service", "watchdog"].map((source) => [
          source,
          { critical: true, warning: true, info: false, recovery: false },
        ]),
      ),
    } as Record<string, unknown>,
    retried: false,
    bellReads: [] as Record<string, unknown>[],
    assigned: undefined as number | null | undefined,
    saved: null as Record<string, unknown> | null,
    posts: [] as Record<string, unknown>[],
    ops: {} as Record<string, Operation>,
    loseNextResponse: false,
    workflows: {
      [geofence]: {
        uuid: geofence,
        name: "GPS demo geofence",
        draft_revision: 2,
        deployment_generation: 1,
        deployment_status: "applied",
        applied_deployment_uuid: "op-0",
        pending_operation_uuid: null as string | null,
      },
      [voltage]: {
        uuid: voltage,
        name: "Phase voltage band",
        draft_revision: 1,
        deployment_generation: 0,
        deployment_status: "inactive",
        applied_deployment_uuid: null,
        pending_operation_uuid: null as string | null,
      },
    } as Record<string, Record<string, unknown>>,
    settings: {
      [geofence]: { enabled: true, notify_on_clear: true, recipient_ids: [1] },
      [voltage]: { enabled: false, notify_on_clear: false, recipient_ids: [] },
    } as Record<string, { enabled: boolean; notify_on_clear: boolean; recipient_ids: number[] }>,
  };
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.route("**/api/**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname.replace(`/api/v1/organizations/${org}`, "");
    const body = req.postData() ? req.postDataJSON() : null;
    const reply = (data: unknown, status = 200) =>
      route.fulfill({
        status,
        contentType: "application/json",
        body: JSON.stringify(data),
      });
    const page1 = (data: unknown[]) => ({
      data,
      meta: { current_page: 1, last_page: 1, total: data.length },
    });
    const context = {
      uuid: org,
      name: "Test workspace",
      slug: "test",
      capabilities: {
        devices: { view: true, manage, activate: manage, connections: false, command: false },
      },
    };
    if (url.pathname === "/api/v1/me")
      return reply({
        data: {
          id: 1,
          name: "Manager",
          email: "manager@example.test",
          email_verified_at: "2026-01-01",
          is_super_admin: false,
          capabilities: { platform_administration: false },
          organizations: [context],
        },
      });
    if (path === "/context") return reply({ data: context });
    // The alert bell in the header (spec 022).
    if (path === "/alert-notifications/summary")
      return reply({ data: { unread: 0, newest_unread_activation_id: null } });
    if (path === "/alert-notifications/read") {
      state.bellReads.push(body);
      return reply({ data: { unread: 0, newest_unread_activation_id: null } });
    }
    const matching = (q: URLSearchParams) =>
      state.alerts.filter(
        (a) =>
          (!q.get("condition") || a.condition === q.get("condition")) &&
          [a.workflow_name, a.device_name].join(" ").toLowerCase().includes((q.get("search") ?? "").toLowerCase()) &&
          (!q.get("acknowledged") ||
            (q.get("acknowledged") === "1") === Boolean(a.acknowledged_at)) &&
          (!q.get("device") ||
            a.device_uuid === q.get("device") ||
            (a.devices as { uuid: string }[]).some((d) => d.uuid === q.get("device"))) &&
          (!q.getAll("kind[]").length || q.getAll("kind[]").includes(a.kind as string)) &&
          (!q.get("workflow") || a.workflow_uuid === q.get("workflow")) &&
          (!q.get("assignee") || String(a.assignee?.id) === q.get("assignee")),
      );
    if (path === "/alerts") {
      const q = url.searchParams;
      state.queries.push(q);
      const rows = matching(q);
      if (q.get("group") === "source") {
        const groups = new Map<string, Alert[]>();
        for (const a of rows) {
          const subject = a.subject as { uuid: string } | undefined;
          const key = subject ? `${a.kind}|${subject.uuid}` : `${a.workflow_uuid}|${a.device_uuid}`;
          groups.set(key, [...(groups.get(key) ?? []), a]);
        }
        const data = [...groups.values()].map((items) => ({
          kind: items[0].kind,
          workflow_uuid: items[0].workflow_uuid,
          device_uuid: items[0].device_uuid,
          occurrences: items.length,
          unacknowledged: items.filter((a) => !a.acknowledged_at).length,
          active: items.filter((a) => a.condition === "active").length,
          first_activated_at: items.at(-1)!.activated_at,
          last_activated_at: items[0].activated_at,
          latest: items[0],
        }));
        if (q.get("sort") === "activated") data.reverse();
        return reply({ data, meta: { current_page: 1, last_page: 1, total: data.length } });
      }
      return reply({
        data: rows.slice(0, Number(q.get("per_page") ?? 25)),
        meta: { current_page: 1, last_page: 1, total: rows.length },
      });
    }
    // No automation here watches one reading against one limit.
    if (path === "/alert-readings") return reply({ data: [], meta: { readings_available: true } });
    if (path === "/alerts/acknowledge") {
      state.acknowledgements.push(body);
      const targets = body.alert_uuids
        ? state.alerts.filter((a) => body.alert_uuids.includes(a.uuid))
        : matching(
            new URLSearchParams({
              workflow: body.workflow_uuid,
              device: body.device_uuid,
              ...(body.condition && { condition: body.condition }),
            }),
          );
      const fresh = targets.filter((a) => !a.acknowledged_at);
      for (const a of fresh)
        Object.assign(a, {
          acknowledged_at: new Date().toISOString(),
          acknowledged_by: 1,
          acknowledged_by_name: "Manager",
        });
      return reply({ data: { acknowledged: fresh.length } });
    }
    if (url.pathname === "/api/v1/notifications/events") {
      state.eventQueries.push(url.searchParams);
      const events = [
        {
          uuid: "e2",
          source: "workflow",
          severity: "warning",
          status: "firing",
          active: true,
          title: "GPS demo geofence",
          summary: "Workflow condition activated; episode 3.",
          service: null,
          environment: null,
          link: `${base}/${alertIds.a3}`,
          labels: null,
          occurred_at: ago(19),
          last_seen_at: ago(19),
          occurrences: 1,
        },
        {
          // A device offline alert (spec 018): its own event type, which once crashed the log.
          uuid: "e3",
          source: "connectivity",
          severity: "warning",
          status: "firing",
          active: true,
          title: "Cold room sensor is offline",
          summary: "No data since the last report.",
          service: null,
          environment: null,
          link: `${base}/${offlineIds.box}`,
          labels: null,
          occurred_at: ago(30),
          last_seen_at: ago(30),
          occurrences: 1,
        },
        {
          uuid: "e1",
          source: "service",
          severity: "critical",
          status: "resolved",
          active: false,
          title: "ApiUnhealthy",
          summary: "API readiness restored",
          service: "api",
          environment: "staging",
          link: null,
          labels: null,
          occurred_at: ago(60),
          last_seen_at: ago(60),
          occurrences: 2,
        },
      ].filter(
        (e) =>
          (!url.searchParams.get("status") || (url.searchParams.get("status") === "active") === e.active) &&
          (!url.searchParams.get("source") || url.searchParams.get("source") === e.source),
      );
      return reply({
        data: events,
        summary: { critical: 0, warning: 1, info: 0, resolved: 1, sources: { workflow: 1, service: 0, watchdog: 0, connectivity: 1 } },
        meta: { current_page: 1, last_page: 1, total: events.length },
      });
    }
    if (url.pathname === "/api/v1/notifications/preferences") {
      if (req.method() === "PUT")
        state.preferences = { ...body, revision: (body.revision as number) + 1 };
      return reply({ data: state.preferences });
    }
    const alertMatch = path.match(/^\/alerts\/([0-9a-f-]{36})(\/.*)?$/);
    if (alertMatch) {
      const item = state.alerts.find((a) => a.uuid === alertMatch[1])!;
      const suffix = alertMatch[2] ?? "";
      if (suffix === "/acknowledge") {
        Object.assign(item, {
          acknowledged_at: new Date().toISOString(),
          acknowledged_by: 1,
          acknowledged_by_name: "Manager",
        });
        return reply({ data: item });
      }
      if (suffix === "/assignee") {
        state.assigned = body.user_id;
        Object.assign(item, {
          assignee: members.find((m) => m.id === body.user_id) ?? null,
          assigned_at: body.user_id ? new Date().toISOString() : null,
        });
        return reply({ data: item });
      }
      if (suffix === "/comments") {
        if (req.method() === "POST") {
          state.comments.push({
            uuid: body.uuid,
            body: body.body,
            created_by: 1,
            author_name: "Manager",
            created_at: new Date().toISOString(),
          });
          return reply({ data: body }, 201);
        }
        return reply(page1(state.comments));
      }
      if (suffix.endsWith("/retry")) {
        state.retried = true;
        return reply({ data: { status: "pending" } }, 202);
      }
      if (suffix === "/deliveries" && item.kind !== "workflow") return reply({ data: [] });
      if (suffix === "/deliveries")
        return reply({
          data: [
            {
              uuid: "d1",
              recipient_id: 1,
              recipient_name: "Manager",
              type: "activated",
              status: "sent",
              attempts: 1,
              retry_generation: 0,
              history: [{ attempt: 1, status: "accepted", created_at: ago(18) }],
              sent_at: ago(18),
              diagnostic: null,
            },
            {
              uuid: "d2",
              recipient_id: 2,
              recipient_name: "Operator Two",
              type: "activated",
              status: state.retried ? "pending" : "failed",
              attempts: 1,
              retry_generation: 0,
              history: [{ attempt: 1, status: "failed", created_at: ago(17) }],
              sent_at: null,
              diagnostic: "Mailbox unavailable",
            },
          ],
        });
      return reply({ data: item });
    }
    if (path === "/dashboards")
      return reply({
        data: [
          {
            uuid: "dash-1",
            name: "Fleet overview",
            widgets: [{ id: "w1", config: { sources: [{ device_uuid: gps }] } }],
          },
          {
            uuid: "dash-2",
            name: "Energy",
            widgets: [{ id: "w2", config: { sources: [{ device_uuid: meter }] } }],
          },
        ],
      });
    if (path === "/devices")
      return reply(
        page1([
          { uuid: gps, name: "GPS tracker", code: "gps-1" },
          { uuid: meter, name: "Energy meter", code: "meter-1" },
        ]),
      );
    if (path === "/workflows") return reply(page1(Object.values(state.workflows)));
    const workflowMatch = path.match(/^\/workflows\/([^/]+)(\/.*)?$/);
    if (workflowMatch) {
      const workflow = state.workflows[workflowMatch[1]];
      const suffix = workflowMatch[2] ?? "";
      if (suffix === "/notification-recipients") return reply(page1(members));
      if (suffix === "/notifications") {
        const settings = state.settings[workflowMatch[1]];
        if (req.method() === "PUT") {
          state.saved = body;
          Object.assign(settings, {
            enabled: body.enabled,
            notify_on_clear: body.notify_on_clear,
            recipient_ids: body.recipient_ids,
          });
        }
        return reply({
          data: {
            workflow_name: workflow.name,
            revision: state.saved ? 1 : 0,
            ...settings,
            recipients: members.filter((m) => settings.recipient_ids.includes(m.id)),
          },
        });
      }
      if (suffix === "/deployments" && req.method() === "POST") {
        state.posts.push({ ...body });
        const existing = state.ops[body.operation_uuid];
        if (!existing) {
          if (
            body.expected_generation !== workflow.deployment_generation ||
            workflow.pending_operation_uuid
          )
            return reply({ message: "Workflow changed. Reload before deploying." }, 409);
          state.ops[body.operation_uuid] = start(workflow, body.operation_uuid, body.target_state);
        }
        // The server applied the request but the response never arrives.
        if (state.loseNextResponse) {
          state.loseNextResponse = false;
          return route.abort("failed");
        }
        return reply({ data: workflow, deployment: view(workflow, state.ops[body.operation_uuid]) }, 202);
      }
      if (suffix.startsWith("/deployments/")) {
        const op = state.ops[suffix.split("/")[2]];
        if (!op) return reply({ message: "Not found." }, 404);
        op.polls++;
        if (op.status === "pending" && op.polls > 1) {
          op.status = "succeeded";
          Object.assign(workflow, {
            deployment_status: op.target === "inactive" ? "inactive" : "applied",
            applied_deployment_uuid: op.target === "inactive" ? null : op.uuid,
            pending_operation_uuid: null,
          });
        }
        return reply({ data: workflow, deployment: view(workflow, op) });
      }
      return reply({ data: workflow });
    }
    return reply({ data: [] });
  });
  return { state, errors };
}

/** Makes TanStack Query treat the window as refocused, which refetches stale queries. */
const refocus = (page: Page) =>
  page.evaluate(() => window.dispatchEvent(new Event("visibilitychange")));

/** The rows of the alerts table. */
const alertRows = (page: Page) => page.getByRole("table", { name: "Alerts", exact: true }).locator("tbody tr");
const openFilters = async (page: Page) => {
  await page.getByRole("button", { name: /^Filters/ }).click();
  return page.getByRole("dialog", { name: "Filters", exact: true });
};

async function pick(page: Page, label: string, option: string) {
  await page.getByRole("combobox", { name: label, exact: true }).click();
  await page.getByRole("option", { name: option, exact: true }).click();
}

/** No accessibility violations, once what fades in has settled: mid-fade its contrast is lower. */
async function expectAccessible(page: Page) {
  await page.waitForFunction(() =>
    document.getAnimations().every((animation) => animation.playState !== "running" || animation.effect?.getTiming().iterations === Infinity),
  );
  expect((await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa"]).analyze()).violations).toEqual([]);
}

test("filters the list, then acknowledges, assigns, retries and comments in the detail", async ({
  page,
}) => {
  const { state, errors } = await setup(page);
  await page.goto(base);
  // Active alerts first, repeats of one workflow on one device grouped.
  const rows = alertRows(page);
  await expect(rows).toHaveCount(1);
  await expect(page.getByRole("radio", { name: "Active 1" })).toBeChecked();
  await expect(page.getByRole("radio", { name: "Cleared 2" })).toBeVisible();
  // The figures over the list open the rows they count, and mark the ones on show.
  const summary = page.getByRole("navigation", { name: "Summary" });
  await expect(summary.getByRole("link", { name: "Active now: 1" })).toHaveAttribute("aria-current", "true");
  await summary.getByRole("link", { name: /^Cleared, unacknowledged/ }).click();
  await expect(page).toHaveURL(/condition=cleared&acknowledged=0$/);
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Acknowledgement: Unacknowledged");
  await page.getByRole("button", { name: "Remove Acknowledgement filter" }).click();
  await page.getByRole("radio", { name: /^All/ }).click();
  await expect(page).toHaveURL(/condition=all/);
  await expect(rows).toHaveCount(2);
  await expect(rows.first()).toContainText("GPS demo geofence");
  await expect(rows.first().getByRole("link", { name: "GPS tracker", exact: true })).toHaveAttribute("href", `/organizations/${org}/devices/${gps}`);
  await expect(rows.first().getByText("Active", { exact: true })).toBeVisible();
  await expect(rows.first()).toContainText("19 min");
  await expect(rows.first()).toContainText("2 in 5 h");
  await expect(rows.nth(1).getByText("Cleared", { exact: true })).toBeVisible();
  await expect(rows.nth(1)).toContainText("30 min");
  await expect(page.getByText("· 3 alerts, repeats grouped")).toBeVisible();

  // Search asks the server, for the figures on the tabs too.
  await page.getByRole("searchbox", { name: "Search alerts" }).fill("voltage");
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toContainText("Phase voltage band");
  await expect(page.getByRole("radio", { name: "All 1" })).toBeChecked();
  await page.getByRole("searchbox", { name: "Search alerts" }).fill("");
  await expect(rows).toHaveCount(2);
  // Oldest first, and back.
  await page.getByRole("button", { name: "Activated" }).click();
  await expect(page).toHaveURL(/sort=activated/);
  await expect(rows.first()).toContainText("Phase voltage band");
  await page.getByRole("button", { name: "Activated" }).click();
  await expect(rows.first()).toContainText("GPS demo geofence");
  // Grouped by device, each heading says what nobody has acknowledged.
  await page.getByRole("combobox", { name: "Group by" }).click();
  await page.getByRole("option", { name: "Device", exact: true }).click();
  await expect(page.getByRole("row", { name: /Device: GPS tracker 1 source 2 unacknowledged/ })).toBeVisible();
  await page.getByRole("combobox", { name: "Group by" }).click();
  await page.getByRole("option", { name: "None", exact: true }).click();

  const filters = await openFilters(page);
  await expect(filters.getByRole("radio", { name: "Grouped" })).toBeChecked();
  await filters.getByRole("radio", { name: "Individual" }).click();
  await expect(page).toHaveURL(/view=individual/);
  await expect(rows).toHaveCount(3);
  await pick(page, "Acknowledgement", "Unacknowledged");
  await expect(page).toHaveURL(/acknowledged=0/);
  await expect(rows).toHaveCount(2);
  await pick(page, "Device", "GPS tracker");
  await expect(page).toHaveURL(new RegExp(`device=${gps}`));
  await pick(page, "Workflow", "GPS demo geofence");
  await expect(page).toHaveURL(new RegExp(`workflow=${geofence}`));
  // The picker closes and hands focus back first; then Escape closes Filters.
  await expect(page.getByRole("combobox", { name: "Workflow", exact: true })).toBeFocused();
  await page.keyboard.press("Escape");
  // Individual, unacknowledged, the device and the workflow.
  await expect(page.getByRole("button", { name: "Filters, 4 active" })).toHaveAttribute("aria-expanded", "false");
  await page.keyboard.press("Escape");
  await expect
    .poll(() =>
      state.queries.some(
        (q) =>
          q.get("acknowledged") === "0" &&
          q.get("device") === gps &&
          q.get("workflow") === geofence &&
          q.get("per_page") !== "1",
      ),
    )
    .toBe(true);
  await expect(rows).toHaveCount(2);

  await rows.first().getByRole("link", { name: "GPS demo geofence — GPS tracker", exact: true }).click();
  // The details slide in over the list, which waits behind with its row marked.
  await expect(page.getByRole("dialog", { name: "Alert", exact: true })).toContainText("1 of 2");
  await expect(rows.first()).toHaveAttribute("data-current", "true");
  const detail = page.getByRole("region", { name: "Alert detail" });
  // The heading names the automation; the device and the occurrence sit around it.
  await expect(
    detail.getByRole("heading", { name: "GPS demo geofence", exact: true }),
  ).toBeVisible();
  await expect(detail.getByText(/· Occurrence 3$/)).toBeVisible();
  // Nothing in the list view says what the automation watches, so no sentence or chart is made up.
  await expect(detail.getByRole("region", { name: "What happened" })).toHaveCount(0);
  await expect(detail.locator("dl").getByText("Unacknowledged", { exact: true })).toBeVisible();
  await expect(detail.getByRole("link", { name: "GPS tracker" })).toHaveAttribute(
    "href",
    `/organizations/${org}/devices/${gps}`,
  );
  await expect(detail.getByRole("link", { name: "Fleet overview" })).toHaveAttribute(
    "href",
    `/organizations/${org}/dashboards/dash-1`,
  );
  await expect(detail.getByRole("link", { name: "Energy" })).toHaveCount(0);
  await expect(
    detail.getByRole("link", { name: "GPS demo geofence", exact: true }),
  ).toHaveAttribute("href", `${settings}/${geofence}`);

  await detail.getByRole("button", { name: "Acknowledge alert" }).click();
  await expect(detail.getByText("Acknowledged by Manager")).toBeVisible();
  await expect(detail.getByRole("button", { name: "Acknowledge alert" })).toHaveCount(0);
  await expect(detail.getByText("Active", { exact: true }).first()).toBeVisible();

  // The other occurrences of this workflow on this device; one cleared one is still unacknowledged.
  await expect(detail.getByRole("button", { name: "Raised 2 times on this device" })).toHaveAttribute("aria-expanded", "true");
  const occurrences = detail.getByRole("list", { name: "Recent occurrences" });
  await expect(occurrences.getByRole("listitem")).toHaveCount(2);
  await expect(detail.getByRole("link", { name: "Show all 2" })).toHaveAttribute(
    "href",
    `${base}?view=individual&condition=all&workflow=${geofence}&device=${gps}`,
  );
  await detail.getByRole("button", { name: "Acknowledge all cleared (1)" }).click();
  await expect(detail.getByText("Acknowledged 1 cleared alert.")).toBeVisible();
  expect(state.acknowledgements.at(-1)).toEqual({
    workflow_uuid: geofence,
    device_uuid: gps,
    condition: "cleared",
  });
  await expect(detail.getByRole("button", { name: /Acknowledge all cleared/ })).toHaveCount(0);

  await pick(page, "Assignee", "Operator Two");
  await expect(detail.getByText("Assigned to Operator Two")).toBeVisible();
  expect(state.assigned).toBe(2);

  await detail.getByRole("button", { name: "Retry email" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Retry email" }).click();
  await expect(page.getByRole("alertdialog")).toHaveCount(0);
  expect(state.retried).toBe(true);

  await detail.getByLabel("Add a comment").fill("Checked with dispatch.");
  await detail.getByRole("button", { name: "Add comment" }).click();
  await expect(detail.getByText("Comment by Manager")).toBeVisible();
  await expect(detail.getByText("Checked with dispatch.")).toBeVisible();

  expect(errors).toEqual([]);
  await expectAccessible(page);
});

test("the sheet steps through the list, closes to its row, and leaves the assistant within reach", async ({ page }) => {
  const { errors } = await setup(page);
  await mockAssistant(page, {});
  await page.goto(`${base}?condition=all`);
  const rows = alertRows(page);
  // Stepping follows the order on screen: by device, the meter comes before the tracker.
  await page.getByRole("combobox", { name: "Group by" }).click();
  await page.getByRole("option", { name: "Device", exact: true }).click();
  await page.getByRole("link", { name: "Phase voltage band — Energy meter" }).click();
  await expect(page.getByRole("dialog", { name: "Alert", exact: true })).toContainText("1 of 2");
  await page.keyboard.press("j");
  await expect(page.getByRole("dialog", { name: "Alert", exact: true }).getByRole("heading", { name: "GPS demo geofence", exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  await page.getByRole("combobox", { name: "Group by" }).click();
  await page.getByRole("option", { name: "None", exact: true }).click();
  // Anywhere on the row opens it.
  await rows.first().getByText("19 min").click();
  const sheet = page.getByRole("dialog", { name: "Alert", exact: true });
  await expect(sheet).toBeFocused();
  await expect(sheet).toContainText("1 of 2");
  await expect(sheet.getByRole("button", { name: "Previous alert" })).toBeDisabled();
  await sheet.getByRole("button", { name: "Next alert" }).click();
  await expect(sheet.getByRole("heading", { name: "Phase voltage band", exact: true })).toBeVisible();
  await expect(sheet).toContainText("2 of 2");
  await page.keyboard.press("k");
  await expect(sheet.getByRole("heading", { name: "GPS demo geofence", exact: true })).toBeVisible();
  // Its place in the list comes from the address, so the next step need not wait for the alert.
  for (const [key, position] of [["j", "2 of 2"], ["k", "1 of 2"], ["j", "2 of 2"], ["k", "1 of 2"]]) {
    await page.keyboard.press(key);
    await expect(sheet).toContainText(position);
  }
  await expect(sheet.getByRole("heading", { name: "GPS demo geofence", exact: true })).toBeVisible();
  // The page behind cannot be used; the assistant, docked beside the sheet, can.
  await expect(page.locator('[data-slot="sidebar-inset"]')).toHaveAttribute("inert", "");
  await sheet.getByRole("button", { name: "Ask the assistant" }).click();
  const assistant = page.getByRole("complementary", { name: "Assistant", exact: true });
  await assistant.getByRole("textbox").first().fill("What happened here?");
  await page.keyboard.press("Escape");
  await expect(sheet).toBeVisible();
  const [beside, docked] = [await sheet.boundingBox(), await assistant.boundingBox()];
  expect(beside!.x + beside!.width).toBeLessThanOrEqual(docked!.x + 1);
  await assistant.getByRole("textbox").first().fill("");
  await assistant.getByRole("button", { name: /^Close/ }).click();
  // Closing returns to the same list, with the row focused.
  await sheet.getByRole("button", { name: "Close", exact: true }).click();
  await expect(sheet).toHaveCount(0);
  await expect(page).toHaveURL(`${base}?condition=all`);
  await expect(rows.first().getByRole("link", { name: "GPS demo geofence — GPS tracker" })).toBeFocused();
  // J moves down the rows, Enter opens one, Escape closes it.
  await page.keyboard.press("j");
  await expect(rows.nth(1).getByRole("link", { name: "Phase voltage band — Energy meter" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(sheet.getByRole("heading", { name: "Phase voltage band", exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(sheet).toHaveCount(0);
  await expect(page.locator('[data-slot="sidebar-inset"]')).not.toHaveAttribute("inert");
  expect(errors).toEqual([]);
});

test("notification settings live in Settings, list the email state and disable a workflow after confirming", async ({
  page,
}) => {
  const { state, errors } = await setup(page);
  await page.goto(base);
  await page.getByRole("link", { name: "Notification settings" }).click();
  await expect(page).toHaveURL(new RegExp(`${settings}$`));
  await expect(page.getByRole("heading", { level: 1, name: "Settings" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Notifications" })).toBeVisible();
  await expect(
    page.getByRole("navigation", { name: "Settings sections" }).getByRole("link", { name: "Notifications", exact: true }),
  ).toHaveAttribute("aria-current", "page");
  const row = page.getByRole("row", { name: /GPS demo geofence/ });
  await expect(row).toContainText("Active");
  await expect(row).toContainText("On");
  await expect(row).toContainText("1");
  await expect(row).toContainText("Email");
  await expect(page.getByRole("row", { name: /Phase voltage band/ })).toContainText("Off");

  await page.getByRole("link", { name: "GPS demo geofence", exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`${settings}/${geofence}$`));
  await expect(page.getByRole("heading", { level: 1, name: "GPS demo geofence" })).toBeVisible();
  await expect(page.getByRole("link", { name: /alerts?$/ })).toHaveAttribute(
    "href",
    `${base}?condition=all&workflow=${geofence}`,
  );
  const detail = page.getByRole("region", { name: "Workflow notifications" });
  await expect(detail.getByText("Draft revision 2")).toBeVisible();
  await expect(detail.getByRole("button", { name: "Activate" })).toBeDisabled();
  await expect(detail.getByText("Already active")).toBeVisible();
  await detail.getByRole("button", { name: "Disable workflow" }).click();
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toContainText("Disable GPS demo geofence?");
  await dialog.getByRole("button", { name: "Disable workflow" }).click();
  await expect(detail.getByText("Workflow disabled.")).toBeVisible();
  expect(state.posts).toHaveLength(1);
  expect(state.posts[0]).toMatchObject({
    target_state: "inactive",
    draft_revision: 2,
    expected_generation: 1,
  });
  expect(Object.values(state.ops)[0].polls).toBeGreaterThan(1);
  await expect(detail.getByText("Inactive", { exact: true })).toBeVisible();
  await expect(detail.getByRole("button", { name: "Activate" })).toBeEnabled();
  await expect(detail.getByRole("button", { name: "Disable workflow" })).toBeDisabled();

  await detail.getByLabel("Email when the condition clears").click();
  await detail.getByRole("button", { name: "Save notification settings" }).click();
  await expect(detail.getByText("Notification settings saved.")).toBeVisible();
  expect(state.saved).toMatchObject({ notify_on_clear: false, recipient_ids: [1] });
  await expectAccessible(page);
  await page.getByRole("link", { name: "Back to Notifications" }).click();
  await expect(row).toContainText("No email");

  expect(errors).toEqual([]);
  await expectAccessible(page);
});

test("a lost deployment response is resolved before retrying, so it is never sent twice", async ({
  page,
}) => {
  const { state, errors } = await setup(page);
  await page.goto(`${settings}/${geofence}`);
  // CSS locator: the open dialog hides the page from the accessibility tree.
  const detail = page.locator("section[aria-label='Workflow notifications']");
  await detail.getByRole("button", { name: "Disable workflow" }).click();
  const dialog = page.getByRole("alertdialog");
  state.loseNextResponse = true;
  await dialog.getByRole("button", { name: "Disable workflow" }).click();
  await expect(dialog).toContainText("Action needs attention");
  // A refocus refetches the workflow, whose generation has moved on in the meantime.
  await refocus(page);
  await expect(detail.getByText("Inactive", { exact: true })).toBeVisible();
  await dialog.getByRole("button", { name: "Disable workflow" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(detail.getByText("Workflow disabled.")).toBeVisible();
  expect(state.posts).toHaveLength(1);
  expect(Object.keys(state.ops)).toHaveLength(1);
  expect(errors).toEqual([]);
});

test("after our operation settles, polling follows another user's operation", async ({ page }) => {
  const { state } = await setup(page);
  await page.goto(`${settings}/${geofence}`);
  const detail = page.getByRole("region", { name: "Workflow notifications" });
  await detail.getByRole("button", { name: "Disable workflow" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Disable workflow" }).click();
  await expect(detail.getByText("Workflow disabled.")).toBeVisible();
  state.ops["op-other"] = start(state.workflows[geofence], "op-other", "active");
  await refocus(page);
  await expect(detail.getByText("Waiting for the runtime to confirm…")).toBeVisible();
  await expect(detail.getByText("Active", { exact: true })).toBeVisible();
  await expect(detail.getByText("Workflow disabled.")).toHaveCount(0);
  expect(state.ops["op-other"].polls).toBeGreaterThan(1);
});

test("opening an alert reads its notifications in the bell once", async ({ page }) => {
  const { state, errors } = await setup(page, false);
  await page.goto(`${base}/${alertIds.a3}`);
  await expect(page.getByRole("heading", { name: /GPS demo geofence/ }).first()).toBeVisible();
  await expect.poll(() => state.bellReads).toEqual([{ alert_uuid: alertIds.a3 }]);
  // Refreshing the detail does not read it again.
  await refocus(page);
  await page.waitForTimeout(500);
  expect(state.bellReads).toEqual([{ alert_uuid: alertIds.a3 }]);
  await page.goto(`${base}/${alertIds.a2}`);
  await expect.poll(() => state.bellReads).toEqual([{ alert_uuid: alertIds.a3 }, { alert_uuid: alertIds.a2 }]);
  expect(errors).toEqual([]);
});

test("a comment being written survives turning the phone", async ({ page }) => {
  const { errors } = await setup(page);
  await page.setViewportSize({ width: 844, height: 390 });
  await page.goto(`${base}/${alertIds.a3}`);
  await page.getByLabel("Add a comment").fill("Draft kept across layouts");
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(
    page.getByRole("heading", { level: 1, name: "GPS demo geofence — GPS tracker" }),
  ).toBeVisible();
  await expect(page.getByLabel("Add a comment")).toHaveValue("Draft kept across layouts");
  await page.setViewportSize({ width: 1440, height: 1000 });
  await expect(page.getByRole("dialog", { name: "Alert", exact: true })).toBeVisible();
  await expect(page.getByLabel("Add a comment")).toHaveValue("Draft kept across layouts");
  // Closing asks first, and discarding it is final.
  await page.getByRole("button", { name: "Close", exact: true }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: /discard/i }).click();
  await alertRows(page).first().getByRole("link").first().click();
  await expect(page.getByLabel("Add a comment")).toHaveValue("");
  expect(errors).toEqual([]);
});

test("mobile shows one pane at a time without sideways scroll", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const { errors } = await setup(page);
  await page.goto(base);
  const list = page.getByRole("list", { name: "Alerts, 1 not acknowledged" });
  await list.getByRole("link", { name: "GPS demo geofence — GPS tracker", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "GPS demo geofence — GPS tracker" })).toBeVisible();
  await expect(list).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await expectAccessible(page);
  await page.getByRole("link", { name: "Back to Alerts" }).click();
  await expect(list).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.goto(`${settings}/${geofence}`);
  await expect(page.getByRole("heading", { level: 1, name: "GPS demo geofence" })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await expectAccessible(page);
  expect(errors).toEqual([]);
});

test("the assistant sees the open alert and the filters, once readings may go to the provider", async ({ page }) => {
  const readings = { enabled: true, may_change: false };
  await setup(page);
  await mockAssistant(page, { readings });
  await page.goto(`${base}/${alertIds.a1}?acknowledged=0`);
  await page.getByRole("button", { name: "Ask the assistant" }).click();
  const panel = page.getByRole("complementary", { name: "Assistant", exact: true });
  const line = panel.getByRole("button", { name: /^Sees/ });
  await expect(line).toHaveText("Sees GPS demo geofence — GPS tracker · filtered by condition and acknowledged");
  await line.click();
  const what = page.getByRole("dialog", { name: "What the assistant sees" });
  await expect(what.getByRole("listitem").first()).toContainText("Alert");
  readings.enabled = false;
  await page.reload();
  await page.getByRole("button", { name: "Ask the assistant" }).click();
  await expect(line).toHaveText("Sees which page you are on");
});

test("viewers read alerts without management actions", async ({ page }) => {
  await setup(page, false);
  await page.goto(`${base}/${alertIds.a1}`);
  const detail = page.getByRole("region", { name: "Alert detail" });
  await expect(detail.getByText("Operator Two", { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Notification settings", includeHidden: true })).toHaveCount(0);
  await expect(detail.getByRole("button", { name: "Acknowledge alert" })).toHaveCount(0);
  await expect(detail.getByRole("combobox", { name: "Assignee" })).toHaveCount(0);
  await expect(detail.getByLabel("Add a comment")).toHaveCount(0);
  await expect(detail.getByRole("button", { name: /^Raised \d+ times on this device/ })).toBeVisible();
  await expect(detail.getByRole("list", { name: "Recent occurrences" })).toBeVisible();
  await expect(detail.getByRole("button", { name: /Acknowledge all cleared/ })).toHaveCount(0);
  await expect(page.getByRole("checkbox", { name: /^Select/, includeHidden: true })).toHaveCount(0);
  await expect(page.getByRole("button", { name: /Acknowledge selected/ })).toHaveCount(0);
  // The old address redirects into Settings, which explains the missing access.
  await page.goto(`${base}/notifications`);
  await expect(page).toHaveURL(new RegExp(`${settings}$`));
  await expect(page.getByText("Settings unavailable")).toBeVisible();
});

test("a viewer acknowledges the alerts that told them, and no others", async ({ page }) => {
  const { state, errors } = await setup(page, false);
  Object.assign(state.alerts[0], { may_acknowledge: true });

  // A source of several alerts can hold some that did not tell them, so there is nothing to select.
  await page.goto(`${base}?condition=all`);
  await expect(alertRows(page).first()).toContainText("2 unacknowledged");
  const source = page.getByRole("checkbox", { name: "Select GPS demo geofence — GPS tracker" });
  await expect(source).toHaveCount(0);

  await page.goto(`${base}?condition=all&view=individual`);
  await expect(page.getByRole("checkbox", { name: "Select GPS demo geofence — GPS tracker, occurrence 1" })).toBeDisabled();
  await page.getByRole("checkbox", { name: "Select all rows on this page" }).check();
  await page.getByRole("button", { name: "Acknowledge selected (1)" }).click();
  await expect(page.getByText("Acknowledged 1 alert.")).toBeVisible();
  expect(state.acknowledgements).toEqual([{ alert_uuids: [alertIds.a3] }]);

  // A source of the one alert that told them goes by that alert, never by its automation.
  Object.assign(state.alerts[0], { acknowledged_at: null, acknowledged_by: null, acknowledged_by_name: null });
  await page.goto(base);
  await source.check();
  await page.getByRole("button", { name: "Acknowledge selected (1)" }).click();
  await expect.poll(() => state.acknowledgements.at(-1)).toEqual({ alert_uuids: [alertIds.a3] });
  expect(state.acknowledgements).toHaveLength(2);

  // The alert's own page: acknowledging, and nothing else a manager has.
  Object.assign(state.alerts[0], { acknowledged_at: null, acknowledged_by: null, acknowledged_by_name: null });
  await page.goto(`${base}/${alertIds.a3}`);
  const detail = page.getByRole("region", { name: "Alert detail" });
  await expect(detail.getByRole("combobox", { name: "Assignee" })).toHaveCount(0);
  await expect(detail.getByLabel("Add a comment")).toHaveCount(0);
  await detail.getByRole("button", { name: "Acknowledge alert" }).click();
  await expect(detail.getByRole("button", { name: "Acknowledge alert" })).toHaveCount(0);
  expect(state.alerts[0].acknowledged_at).toBeTruthy();
  expect(errors).toEqual([]);
  await expectAccessible(page);
});

test("an automation alert says what crossed its limit and charts the reading around it", async ({ page }) => {
  const { state, errors } = await setup(page);
  const voltageReading = "9e000000-0000-4000-8000-000000000001";
  // The cleared Phase voltage band alert on the energy meter.
  Object.assign(state.alerts[1], {
    trigger: {
      readings: [{ device_uuid: meter, parameter_uuid: voltageReading, name: "Phase voltage", unit: "V" }],
      condition: { kind: "compare", operator: "gt", value: 240 },
      sustained_seconds: null,
      window: null,
    },
  });
  const asked: URL[] = [];
  await page.route("**/measurements/history**", (route) => {
    asked.push(new URL(route.request().url()));
    return route.fulfill({
      contentType: "application/json",
      body: JSON.stringify({
        data: [
          {
            configuration_uuid: "c1",
            unit: "V",
            data_type: "number",
            points: [
              { at: ago(150), value: 231, count: 1 },
              { at: ago(125), value: 243.5, count: 1 },
              { at: ago(95), value: 236, count: 1 },
            ],
          },
        ],
      }),
    });
  });
  await page.goto(`${base}/${alertIds.a2}?condition=all`);
  const detail = page.getByRole("region", { name: "Alert detail" });
  await expect(detail.getByRole("heading", { name: "Phase voltage band", exact: true })).toBeVisible();
  const happened = detail.getByRole("region", { name: "What happened" });
  await expect(happened).toContainText("Phase voltage went above 240 V.");
  await expect(
    happened.getByRole("img", { name: "Phase voltage: V around this alert, with its limit of 240" }),
  ).toBeVisible();
  // The alert keeps no value, so the figure is the chart's last reading and says so.
  await expect(happened).toContainText("Last reading shown 236 V");
  await expect(happened.getByRole("link", { name: "Open the device" })).toHaveAttribute(
    "href",
    `/organizations/${org}/devices/${meter}`,
  );
  // That reading only, from before the alert was raised so the crossing shows.
  expect(asked[0].pathname).toContain(`/devices/${meter}/measurements/history`);
  expect(asked[0].searchParams.get("parameter_uuid")).toBe(voltageReading);
  expect(Date.parse(asked[0].searchParams.get("from")!)).toBeLessThan(Date.parse(state.alerts[1].activated_at!));
  expect(errors).toEqual([]);
  await expectAccessible(page);
});

test("acknowledges whole sources after confirming and single selected alerts directly", async ({
  page,
}) => {
  const { state, errors } = await setup(page);
  Object.assign(state.alerts[1], { acknowledged_at: null, acknowledged_by: null, acknowledged_by_name: null });
  await page.goto(`${base}?condition=all`);
  const rows = alertRows(page);
  await expect(rows.first()).toContainText("2 unacknowledged");
  await expect(rows.first()).toContainText("2 in 5 h");
  await page.getByRole("checkbox", { name: "Select GPS demo geofence — GPS tracker" }).check();
  await expect(page.getByText("1 source selected")).toBeVisible();
  await page.getByRole("button", { name: "Acknowledge selected (2)" }).click();
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toContainText("Acknowledge 2 alerts?");
  await dialog.getByRole("button", { name: "Acknowledge" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("Acknowledged 2 alerts.")).toBeVisible();
  // "All" sends no condition, so every unacknowledged alert of the source is acknowledged.
  expect(state.acknowledgements).toEqual([{ workflow_uuid: geofence, device_uuid: gps }]);
  await expect(rows.first()).toContainText("Acknowledged");
  await expect(page.getByRole("checkbox", { name: "Select GPS demo geofence — GPS tracker" })).toBeDisabled();

  await (await openFilters(page)).getByRole("radio", { name: "Individual" }).click();
  await page.keyboard.press("Escape");
  await expect(rows).toHaveCount(3);
  await page.getByRole("checkbox", { name: "Select all rows on this page" }).check();
  await expect(page.getByRole("checkbox", { name: "Select Phase voltage band — Energy meter, occurrence 2" })).toBeChecked();
  await page.getByRole("button", { name: "Acknowledge selected (1)" }).click();
  await expect(page.getByRole("alertdialog")).toHaveCount(0);
  await expect(page.getByText("Acknowledged 1 alert.")).toBeVisible();
  expect(state.acknowledgements.at(-1)).toEqual({ alert_uuids: [alertIds.a2] });
  await expect(page.getByRole("checkbox", { name: "Select Phase voltage band — Energy meter, occurrence 2" })).toBeDisabled();
  expect(errors).toEqual([]);
  await expectAccessible(page);
});

test("the event log lives in Alerts, email preferences in Settings, and old links redirect", async ({
  page,
}) => {
  const { state, errors } = await setup(page);
  await page.goto(`/organizations/${org}/notifications?status=resolved`);
  await expect(page).toHaveURL(new RegExp(`${base}/events\\?status=cleared$`));
  await expect(page.getByRole("tab", { name: "Event log" })).toHaveAttribute("aria-selected", "true");
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("State: Cleared");
  await expect.poll(() => state.eventQueries.at(-1)?.get("organization")).toBe(org);
  expect(state.eventQueries.at(-1)?.get("status")).toBe("cleared");
  const log = page.getByRole("table", { name: "Event log" });
  await expect(log.getByRole("row")).toHaveCount(2);
  await expect(log).toContainText("Cleared");
  await expect(page.getByText(/Recover|Resolved/)).toHaveCount(0);
  await expect(page.getByText("Active by type")).toBeVisible();
  await page.getByRole("button", { name: "Workflow alerts" }).click();
  await expect(page).toHaveURL(/status=active/);
  await expect(page).toHaveURL(/source=workflow/);
  await expect(log.getByRole("row")).toHaveCount(2);
  await expect(log).toContainText("Active");
  // Device offline alerts are an event type of their own; the log once failed on them.
  await page.getByRole("button", { name: "Device offline" }).click();
  await expect(page).toHaveURL(/source=connectivity/);
  await expect(log.getByRole("row")).toHaveCount(2);
  await expect(log).toContainText("Cold room sensor is offline");
  await expect(log.getByRole("row").nth(1)).toContainText("Device offline");
  await expect(page.getByRole("group", { name: "Active filters" })).toContainText("Type: Device offline");
  await expectAccessible(page);

  await expect(page.getByRole("tab", { name: "Email preferences" })).toHaveCount(0);
  await page.goto(`${base}/preferences`);
  await expect(page).toHaveURL(new RegExp(`/organizations/${org}/settings/my-notifications$`));
  await expect(page.getByRole("heading", { name: "My notifications" })).toBeVisible();
  await expect(page.getByRole("columnheader", { name: "Cleared" })).toBeVisible();
  await page.getByRole("button", { name: "Turn off all emails" }).click();
  await expect(page.getByText("All alert emails are off")).toBeVisible();
  expect(state.preferences.email_enabled).toBe(false);
  await expect(page.getByRole("button", { name: "Turn off all emails" })).toBeDisabled();
  await expectAccessible(page);

  await page.goto(`/organizations/${org}/notifications?tab=preferences`);
  await expect(page).toHaveURL(new RegExp(`/organizations/${org}/settings/my-notifications$`));
  await page.goto(`${base}/events`);
  await page.getByRole("tab", { name: "Alerts" }).click();
  await expect(page).toHaveURL(new RegExp(`${base}$`));
  await expect(alertRows(page).first()).toBeVisible();
  expect(errors).toEqual([]);
});

test("device offline alerts list beside automations, filter by kind and explain going offline (spec 018)", async ({ page }) => {
  const { state, errors } = await setup(page, true, true);
  await page.goto(base);
  const rows = alertRows(page);
  await expect(rows.getByRole("link", { name: "Device offline — Hot work box 2", exact: true })).toBeVisible();
  await expect(rows.filter({ hasText: "Hot work box 2" })).toContainText("Missed check-in");
  await expect(rows.filter({ hasText: "Hot work box 2" })).toContainText("Site A");
  await expect(rows.getByRole("link", { name: "GPS demo geofence — GPS tracker", exact: true })).toBeVisible();

  await openFilters(page);
  await page.getByRole("combobox", { name: "Kind", exact: true }).click();
  await expect(page.getByRole("option")).toHaveText(["Automation", "Device offline", "Gateway offline", "Connection lost", "Override not released"]);
  await page.getByRole("option", { name: "Gateway offline" }).click();
  await expect(page).toHaveURL(/kind=gateway_offline/);
  await page.keyboard.press("Escape");
  await page.keyboard.press("Escape");
  await expect.poll(() => state.queries.at(-1)?.getAll("kind[]")).toEqual(["gateway_offline"]);
  await expect(page.getByRole("button", { name: "Filters, 1 active" })).toBeVisible();
  await expect(rows).toHaveCount(1);
  await rows.getByRole("link", { name: "Gateway offline — Yard gateway", exact: true }).click();

  const detail = page.getByRole("region", { name: "Alert detail" });
  await expect(detail.getByRole("link", { name: "Yard gateway" })).toHaveAttribute("href", `/organizations/${org}/gateways/${yard}`);
  await expect(detail.getByRole("heading", { name: "Offline details" })).toBeVisible();
  await expect(detail.getByText("Death certificate")).toBeVisible();
  const affected = detail.getByRole("table", { name: "Affected devices" });
  await expect(affected.getByRole("link", { name: "RGB light" })).toHaveAttribute("href", `/organizations/${org}/devices/${light}`);
  await expect(affected.getByRole("link", { name: "Energy meter" })).toBeVisible();
  // Nothing is sent in this release: no email delivery and no workflow settings to link to.
  await expect(detail.getByText("No email or push was requested for this alert.")).toBeVisible();
  await expect(detail.getByRole("link", { name: "Notification settings" })).toHaveCount(0);
  await expectAccessible(page);

  // Phones: one device alert, its last heard and observed times and the automatic threshold.
  await page.setViewportSize({ width: 375, height: 812 });
  await page.goto(`${base}/${offlineIds.box}`);
  await expect(page.getByRole("heading", { level: 1, name: "Device offline — Hot work box 2" })).toBeVisible();
  const narrow = page.getByRole("region", { name: "Alert detail" });
  // The sentence and one line carry the cause, last heard and the threshold; the workings fold away.
  await expect(narrow.getByText(/^Hot work box 2 has been offline since /)).toBeVisible();
  await expect(narrow.getByText("Missed check-in")).toBeVisible();
  await expect(narrow.getByText("Offline after 17 min, automatic")).toBeVisible();
  await expect(narrow.getByText("Site A")).toBeVisible();
  await expect(narrow.getByText("Last reading observed")).toHaveCount(0);
  await narrow.getByRole("button", { name: "Offline details" }).click();
  await expect(narrow.getByText("Last reading observed")).toBeVisible();
  await expect(narrow.getByText("Automatic: 3 × 4 min reporting interval + 5 min poll, at least 15 min")).toBeVisible();
  await expect(narrow.getByRole("table", { name: "Affected devices" })).toHaveCount(0);
  // The earlier, stopped occurrence of the same device.
  await narrow.getByRole("button", { name: "This device has gone offline 2 times" }).click();
  await expect(narrow.getByRole("list", { name: "Recent occurrences" })).toContainText("Stopped");
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await expectAccessible(page);

  await narrow.getByRole("link", { name: "Occurrence 1" }).click();
  await expect(page.getByRole("region", { name: "Alert detail" }).getByText("Monitoring stopped")).toBeVisible();
  await expect(page.getByRole("region", { name: "Alert detail" }).getByText(/Device deactivated\./)).toBeVisible();
  expect(errors).toEqual([]);
});

test("acknowledging a device offline source acknowledges its alerts by id, not by workflow", async ({ page }) => {
  const { state, errors } = await setup(page, true, true);
  await page.goto(`${base}?condition=all`);
  await expect(alertRows(page).filter({ hasText: "Hot work box 2" })).toContainText("2 unacknowledged");
  await page.getByRole("checkbox", { name: "Select Device offline — Hot work box 2" }).check();
  await page.getByRole("button", { name: "Acknowledge selected (2)" }).click();
  await page.getByRole("alertdialog").getByRole("button", { name: "Acknowledge" }).click();
  await expect(page.getByText("Acknowledged 2 alerts.")).toBeVisible();
  expect(state.acknowledgements).toEqual([{ alert_uuids: [offlineIds.box, offlineIds.stopped] }]);
  // The gateway listing the same devices is another source and stays unacknowledged.
  expect(state.alerts.find((a) => a.uuid === offlineIds.gateway)?.acknowledged_at).toBeNull();
  expect(errors).toEqual([]);
});
