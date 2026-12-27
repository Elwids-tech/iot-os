// An adapter in its tenant's runtime: deploying a revision, pausing and removing it.
const fs = require("node:fs/promises");
const path = require("node:path");
const { brokerUrl } = require("../broker.cjs");
const { flowNodes, replaceFlow } = require("../flow.cjs");
const { settingsOf } = require("../opcua/routes.cjs");
const poll = require("../poll.cjs");
const { clientCommands, control, topics } = require("./broker.cjs");
const { admin, runtimeReady } = require("./runtimes.cjs");
const { allowPrivate, ensure, id, stateRoot } = require("./settings.cjs");
const { provisionClient, provisionTenant } = require("./tenants.cjs");
const { removeRoutes, webhookTopic } = require("./webhooks.cjs");

async function deploy(body) {
  const adapter = id(body.adapter_uuid);
  const ctx = await provisionTenant(body.tenant);
  const current = await runtimeReady(ctx);
  let source;
  if (body.source.type === "webhook") {
    const topic = webhookTopic(adapter);
    await control(ctx.url, ctx.ca, body.tenant.ingress_admin_password, clientCommands("adapter-" + adapter, body.source.password, [
      { acltype: "subscribeLiteral", topic, allow: true, priority: 0 },
      { acltype: "publishClientReceive", topic, allow: true, priority: 0 },
      { acltype: "publishClientSend", topic: topic + "/status", allow: true, priority: 0 },
    ]));
    source = {
      type: "webhook",
      url: ctx.url,
      username: "adapter-" + adapter,
      password: body.source.password,
      ca_certificate: ctx.ca,
      topics: [topic],
      managed: true,
    };
  } else if (body.source.type === "poll") {
    const { api_key, token, username, password, ca_certificate, ...settings } = body.source;
    poll.validateSettings(settings, { allowPrivate: allowPrivate() });
    source = { ...settings, api_key, token, username, password, ca_certificate, managed: false };
  } else if (body.source.type === "opcua") {
    // Collected by the tenant runtime through the connection Laravel sends with the
    // revision (spec 038 PR 5). The settings are checked here as browsing checks them.
    const { connection, point_map, secrets, private_ranges, platform_ranges, write } = body.source;
    settingsOf({ connection, secrets, private_ranges, platform_ranges }, { pkiRoot: path.join(stateRoot, "opcua-pki"), allowPrivate: allowPrivate() });
    ensure(point_map && Array.isArray(point_map.readings) && point_map.readings.length && Array.isArray(point_map.equipment) && point_map.equipment.length, "A point map is required");
    // The write sign-in of a revision with command points (spec 040): its identity and
    // the connection's write limit here, its secrets as write_* beside the others.
    ensure(write === undefined || (["username", "certificate"].includes(write?.identity) && (write.rate === undefined || (write.rate.per_second > 0 && write.rate.burst >= 1))), "The write sign-in is not valid");
    source = { type: "opcua", connection, point_map, secrets: secrets || {}, private_ranges: private_ranges || [], platform_ranges: platform_ranges || [], ...(write ? { write: { identity: write.identity, ...(write.rate ? { rate: write.rate } : {}) } } : {}) };
  } else if (body.source.type === "platform") {
    await provisionClient(
      body.tenant,
      "adapter-" + adapter,
      body.source.password,
      body.source.topics,
      true,
      ctx,
    );
    for (const hardware of body.hardware_credentials || []) {
      await provisionClient(body.tenant, hardware.username, hardware.password, body.source.topics, false, ctx);
    }
    source = {
      url: ctx.url,
      username: "adapter-" + adapter,
      password: body.source.password,
      ca_certificate: ctx.ca,
      topics: topics(body.source.topics),
      managed: true,
    };
  } else {
    source = {
      url: brokerUrl(
        body.source.url,
        process.env.IOT_ADAPTER_ALLOW_PRIVATE_BROKERS === "true",
      ),
      username: body.source.username,
      password: body.source.password,
      ca_certificate: body.source.ca_certificate,
      topics: topics(body.source.topics),
      managed: false,
    };
  }
  const tab = "adapter-" + adapter;
  const nodeId = (kind) => tab + "-" + kind;
  if (body.action !== "pause") {
    id(body.revision_uuid);
    ensure(
      body.profile && Array.isArray(body.profile.parameters),
      "Profile required",
    );
  }
  const flows = replaceFlow(
    current.flows,
    body,
    flowNodes(
      body,
      source,
      body.upstream,
      process.env.IOT_ADAPTER_CALLBACK_URL,
    ),
  );
  await admin(ctx, "POST", "/flows", { rev: current.rev, flows });
  const applied = await admin(ctx, "GET", "/flows");
  ensure(
    body.action === "pause"
      ? !applied.flows.some((n) => n.id === tab)
      : applied.flows.some(
          (n) =>
            n.id === nodeId("publisher") &&
            n.revision_uuid === body.revision_uuid,
        ),
    "Applied revision mismatch",
  );
  return { applied: true, broker_url: ctx.broker_url, ca_certificate: ctx.ca };
}

// Removes a deleted adapter from its tenant: its flow, broker identities, webhook
// routes, and the runtime's cursor, dedup, observed and birth-sequence files.
async function remove(body) {
  const adapter = id(body.adapter_uuid);
  const usernames = ["adapter-" + adapter, "webhook-" + adapter, ...(body.usernames || [])];
  for (const username of usernames)
    ensure(/^(adapter|webhook|device)-[a-f0-9-]{36}$/.test(username), "Invalid ingress identity");
  const ctx = await provisionTenant(body.tenant);
  const current = await runtimeReady(ctx);
  const tab = "adapter-" + adapter;
  if (current.flows.some((n) => n.id === tab || n.z === tab))
    await admin(ctx, "POST", "/flows", { rev: current.rev, flows: replaceFlow(current.flows, { adapter_uuid: adapter }, []) });
  await control(
    ctx.url,
    ctx.ca,
    body.tenant.ingress_admin_password,
    usernames.flatMap((username) => [
      { command: "deleteClient", username },
      { command: "deleteRole", rolename: username },
    ]),
    ["Client not found", "Role not found"],
  );
  await removeRoutes(adapter);
  const runtime = path.join(stateRoot, id(body.tenant.uuid), "runtime");
  await Promise.all(
    ["poll-" + adapter + ".json", "dedup-" + adapter + ".log", "observed-" + adapter + ".json", "bdseq-" + adapter + ".json", "births-" + adapter + ".json"].map(
      (file) => fs.rm(path.join(runtime, file), { force: true }),
    ),
  );
  return { removed: true };
}

module.exports = { deploy, remove };
