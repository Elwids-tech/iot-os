#!/usr/bin/env node
// Runs only against the disposable Devices harness and its MQTT simulator.
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { spawnSync } from "node:child_process";
import { createRequire } from "node:module";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { randomUUID, randomBytes, createCipheriv, createHash, createHmac } from "node:crypto";
import { browserKeys, mailDirectory, pushDirectory, readPush } from "./lib/delivery-sinks.mjs";
const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const require = createRequire(join(root, "apps/portal/package.json"));
const { request } = require("@playwright/test");
const env = JSON.parse(readFileSync(process.argv[2], "utf8"));
assert.ok(
  env.directory.includes("iot-devices-v1-"),
  "Disposable harness required",
);
const resources = JSON.parse(
  readFileSync(join(env.directory, "verified-resources.json"), "utf8"),
);
const origin = `http://127.0.0.1:${env.ports.portal}`;
const context = await request.newContext({
  baseURL: `http://127.0.0.1:${env.ports.api}`,
  extraHTTPHeaders: {
    Accept: "application/json",
    Origin: origin,
    Referer: origin + "/",
  },
});
await context.get("/sanctum/csrf-cookie");
async function api(method, path, data, status) {
  const cookie = (await context.storageState()).cookies.find(
    (c) => c.name === "XSRF-TOKEN",
  );
  const r = await context.fetch(path, {
    method,
    data,
    headers: cookie ? { "X-XSRF-TOKEN": decodeURIComponent(cookie.value) } : {},
  });
  const body = await r.json();
  assert.equal(
    r.status(),
    status ?? 200,
    `${method} ${path}: ${JSON.stringify(body)}`,
  );
  return body;
}
async function until(label, read, predicate, seconds = 35) {
  const end = Date.now() + seconds * 1000;
  let value;
  while (Date.now() < end) {
    value = await read();
    if (predicate(value)) return value;
    await new Promise((r) => setTimeout(r, 300));
  }
  throw new Error(`${label}: ${JSON.stringify(value)}`);
}
// laravelEncrypt is Crypt::encryptString with the application's key, as the
// `encrypted` cast stores a value.
function laravelEncrypt(text) {
  const key = Buffer.from(env.apiEnv.APP_KEY.replace(/^base64:/, ""), "base64");
  const iv = randomBytes(16);
  const cipher = createCipheriv("aes-256-cbc", key, iv);
  const value = Buffer.concat([cipher.update(text, "utf8"), cipher.final()]).toString("base64");
  const ivText = iv.toString("base64");
  const mac = createHmac("sha256", key).update(ivText + value).digest("hex");
  return Buffer.from(JSON.stringify({ iv: ivText, value, mac, tag: "" })).toString("base64");
}
function sql(statement) {
  const result = spawnSync("psql", ["-h", "127.0.0.1", "-p", String(env.ports.postgres), "-U", "devices_test", "-d", "iot_devices_test", "-v", "ON_ERROR_STOP=1", "-Atqc", statement], {
    env: { ...process.env, PGPASSWORD: env.DEVICE_TEST_DB_PASSWORD },
    encoding: "utf8",
  });
  assert.equal(result.status, 0, result.stderr);
  return result.stdout.trim();
}
function landed(folder) {
  return readdirSync(folder).sort().map((name) => JSON.parse(readFileSync(join(folder, name), "utf8")));
}
let saved;
let pushDevice;
const base = `/api/v1/organizations/${resources.org}/workflows`;
try {
  const me = (
    await api("POST", "/api/v1/auth/login", {
      email: "shared.operator@example.test",
      password: "password",
    })
  ).data;
  const settings = (await api("GET", base + "/dag/settings")).data;
  await api("PUT", base + "/dag/settings", {
    revision: settings.revision,
    enabled: true,
    stopped: false,
  });
  const fixture = JSON.parse(
    readFileSync(
      join(root, "contracts/rules/v2/workflow.fixture.json"),
      "utf8",
    ),
  );
  const choices = [resources.meter, resources.light, resources.light];
  const parameters = [
    resources.meter.artifact.definition.parameters.find(
      (p) => p.data_type === "number" && p.kind !== "derived",
    ),
    resources.light.artifact.definition.parameters.find(
      (p) => p.key === "brightness",
    ),
    resources.light.artifact.definition.parameters.find(
      (p) => p.key === "power",
    ),
  ];
  fixture.bindings = fixture.bindings.map((b, i) => ({
    ...b,
    device_uuid: choices[i].device.uuid,
    configuration_uuid: choices[i].device.applied_configuration_uuid,
    generation: choices[i].device.deployment_generation,
    parameter_uuid: parameters[i].uuid,
    data_type: i === 2 ? "boolean" : "number",
    unit: parameters[i].unit ?? "",
  }));
  const latest = (
    await api(
      "GET",
      `/api/v1/organizations/${resources.org}/devices/${resources.light.device.uuid}/measurements/latest`,
    )
  ).data;
  const target = !latest.find((r) => r.parameter_uuid === parameters[2].uuid)
    .value;
  for (const n of fixture.nodes) {
    if (n.type === "window.v1")
      Object.assign(n.config, {
        duration_seconds: 4,
        slide_seconds: 4,
        lateness_seconds: 1,
      });
    if (n.type === "compare.v1") n.config.value = -1;
    if (n.type === "action.command.v1") n.config.value = target;
  }
  const validation = await api("POST", base + "/dag/validate", {
    workflow: fixture,
  });
  assert.equal(validation.valid, true, JSON.stringify(validation));
  saved = (
    await api(
      "POST",
      base,
      { name: "Cross-device automation verification", workflow: fixture },
      201,
    )
  ).data;
  const path = base + "/" + saved.uuid;
  const hash = saved.definition_hash;
  await api("PUT", path + "/layout", {
    layout_revision: 0,
    layout: { positions: { temperature: { x: 10, y: 20 } } },
  });
  assert.equal((await api("GET", path)).data.definition_hash, hash);
  const start = Math.floor(Date.now() / 4000) * 4000;
  const iso = (s) => new Date(start + s * 1000).toISOString();
  const steps = [
    { at: iso(0), event: null },
    ...fixture.bindings
      .slice(0, 2)
      .map((b) => ({
        at: iso(1),
        event: {
          schema_version: "telemetry.committed.v1",
          event_id: randomUUID(),
          telemetry_id: randomUUID(),
          sequence: "1",
          organization_uuid: resources.org,
          device_uuid: b.device_uuid,
          configuration_uuid: b.configuration_uuid,
          generation: b.generation,
          readings: [
            {
              parameter_uuid: b.parameter_uuid,
              key: b.role,
              data_type: b.data_type,
              unit: b.unit || null,
              value: 200,
              quality: "good",
              observed_at: iso(1),
              received_at: iso(1),
              historical: false,
            },
          ],
        },
      })),
    { at: iso(5), event: null },
  ];
  const sim = await api("POST", path + "/simulate", {
    draft_revision: saved.draft_revision,
    steps,
  });
  assert.ok(
    sim.steps
      .flatMap((s) => s.intents)
      .some((a) => a.kind === "action.command.v1"),
    "Simulation proposes command",
  );
  assert.equal(
    (await api("GET", path + "/actions")).data.length,
    0,
    "Simulation is side effect free",
  );
  const operation = {
    operation_uuid: randomUUID(),
    draft_revision: saved.draft_revision,
    expected_generation: 0,
    target_state: "active",
    command_grants: [
      {
        node_id: "stop_pump",
        binding: "pump",
        value: target,
        cooldown_seconds: 60,
        max_per_minute: 1,
        expires_at: new Date(Date.now() + 3600000).toISOString(),
      },
    ],
  };
  // The alert goes to the person who made the automation: to the bell, the mailbox and
  // a browser that turned push on. The browser's push service is the harness's own:
  // the endpoint is registered as a push service's https address, then pointed at it.
  const notifications = (await api("GET", path + "/notifications")).data;
  await api("PUT", path + "/notifications", {
    revision: notifications.revision,
    enabled: true,
    notify_on_clear: false,
    recipient_ids: [me.id],
  });
  const browser = browserKeys();
  const channel = randomUUID();
  pushDevice = (
    await api(
      "POST",
      "/api/v1/notifications/push/devices",
      {
        endpoint: `https://push.example.test/verify/${channel}`,
        keys: { p256dh: browser.p256dh, auth: browser.auth },
        content_encoding: "aes128gcm",
        label: "Verification browser",
      },
      201,
    )
  ).data;
  const push = (await api("GET", "/api/v1/notifications/push")).data;
  await api("PUT", "/api/v1/notifications/push", {
    revision: push.revision,
    enabled: true,
    levels: { critical: true, warning: true, info: true, recovery: true },
  });
  const endpoint = `http://127.0.0.1:${env.ports.push}/verify/${channel}`;
  const endpointHash = createHash("sha256").update(endpoint).digest("hex");
  sql(`update public.push_devices set endpoint = '${laravelEncrypt(endpoint)}', endpoint_hash = '${endpointHash}' where uuid = '${pushDevice.uuid}'`);
  // First with the alert muted (spec 047): the command goes out and nobody is told.
  await api("PUT", path + "/alert-mute", { muted: true, minutes: 60 });
  await api("POST", path + "/deployments", operation, 202);
  await api("POST", path + "/deployments", operation, 202);
  await until(
    "Applied deployment",
    () => api("GET", path),
    (r) => r.data.deployment_status === "applied",
  );
  const outcomes = await until(
    "MQTT command observed",
    () => api("GET", path + "/actions"),
    (r) =>
      r.data.some(
        (a) =>
          a.kind === "action.command.v1" && a.status === "observed_at_target",
      ),
  );
  assert.equal(
    outcomes.data.filter((a) => a.kind === "action.command.v1").length,
    1,
  );
  assert.ok(
    outcomes.data.some(
      (a) => a.kind === "action.alert.v1" && a.status === "succeeded",
    ),
  );
  const inBell = (r) => r.data.filter((n) => JSON.stringify(n).includes(saved.name));
  const listed = async () =>
    (await api("GET", `/api/v1/organizations/${resources.org}/alerts`)).data.filter((a) => JSON.stringify(a).includes(saved.name));
  const unfolded = (text) => text.replace(/=\r\n/g, "").replace(/\r\n[ \t]+/g, " ");
  const aboutIt = (messages) =>
    messages.filter((m) => m.to.some((to) => to.includes(me.email)) && unfolded(m.message).includes(saved.name));
  const toBrowser = (requests) => requests.filter((r) => r.path === `/verify/${channel}`);
  assert.equal((await listed()).length, 1, "A muted alert is still listed");
  // Then turned off, unmuted and activated again, which raises a new alert.
  await api("POST", path + "/deployments", {
    operation_uuid: randomUUID(), draft_revision: saved.draft_revision, expected_generation: 1, target_state: "inactive", command_grants: [],
  }, 202);
  const off = await until("Turned off", () => api("GET", path), (r) => r.data.deployment_status === "inactive");
  assert.equal((await api("PUT", path + "/alert-mute", { muted: false })).data, null);
  await api("POST", path + "/deployments", {
    ...operation, operation_uuid: randomUUID(), expected_generation: off.data.deployment_generation,
  }, 202);
  const bell = await until(
    "Alert in the bell",
    () => api("GET", `/api/v1/organizations/${resources.org}/alert-notifications`),
    (r) => inBell(r).length > 0,
  );
  assert.ok(bell.meta.unread >= 1, JSON.stringify(bell.meta));
  const mail = await until(
    "Alert in the mailbox",
    () => landed(mailDirectory(env.directory)),
    (messages) => aboutIt(messages).length > 0,
  );
  const pushed = await until(
    "Alert pushed to the browser",
    () => landed(pushDirectory(env.directory)),
    (requests) => toBrowser(requests).length > 0,
  );
  const delivered = pushed.find((r) => r.path === `/verify/${channel}`);
  assert.equal(delivered.headers["content-encoding"], "aes128gcm");
  assert.match(delivered.headers.authorization ?? "", /^vapid t=.+, k=.+/);
  const payload = JSON.parse(readPush(Buffer.from(delivered.body, "base64"), browser));
  assert.match(payload.url, new RegExp(`/organizations/${resources.org}/alerts`), JSON.stringify(payload));
  // One of each: the muted alert, raised before this one, told nobody.
  assert.equal(inBell(bell).length, 1, "The muted alert stayed out of the bell");
  assert.equal(aboutIt(mail).length, 1, "The muted alert sent no email");
  assert.equal(toBrowser(pushed).length, 1, "The muted alert sent no push");
  assert.equal((await listed()).length, 2, "Both alerts are listed");
  const health = (await api("GET", base + "/dag/health")).data;
  assert.equal(health.consumer_healthy, true);
  console.log(
    "PASS v2 validation, immutable save/layout, side-effect-free cross-device window simulation",
  );
  console.log(
    "PASS real committed telemetry → finalized DAG join → durable alert + authorized MQTT command → observed target; activation retry deduplicated",
  );
  console.log("PASS a muted alert is recorded and tells nobody, while its command is sent");
  console.log(
    "PASS the alert reached the bell, the mailbox and a subscribed browser (decrypted push)",
  );
} finally {
  if (saved) {
    const w = (await api("GET", base + "/" + saved.uuid)).data;
    await api(
      "POST",
      base + "/" + saved.uuid + "/deployments",
      {
        operation_uuid: randomUUID(),
        draft_revision: w.draft_revision,
        expected_generation: w.deployment_generation,
        target_state: "inactive",
        command_grants: [],
      },
      202,
    );
    await until(
      "Disable acknowledgement",
      () => api("GET", base + "/" + saved.uuid),
      (r) => r.data.deployment_status === "inactive",
    );
  }
  // Removing the browser also signs this session out, so it goes last.
  if (pushDevice) {
    const cookie = (await context.storageState()).cookies.find((c) => c.name === "XSRF-TOKEN");
    const removed = await context.fetch(`/api/v1/notifications/push/devices/${pushDevice.uuid}`, {
      method: "DELETE",
      headers: cookie ? { "X-XSRF-TOKEN": decodeURIComponent(cookie.value) } : {},
    });
    if (!removed.ok()) console.error(`Removing the verification browser answered ${removed.status()}`);
  }
  await context.dispose();
}
