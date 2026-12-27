// The routing file of the webhook receiver, one for all tenants (ADR-022).
const crypto = require("node:crypto");
const fs = require("node:fs/promises");
const path = require("node:path");
const { hashToken } = require("../webhook.cjs");
const { RESERVED, clientCommands, control } = require("./broker.cjs");
const { replaceFile } = require("./files.cjs");
const { ensure, id, stateRoot } = require("./settings.cjs");
const { provisionTenant } = require("./tenants.cjs");

const webhookTopic = (adapter) => RESERVED + "webhook/" + id(adapter);
const routesFile = () => path.join(stateRoot, "webhooks", "routes.json");
let routesLock = Promise.resolve();

async function readRoutes() {
  try {
    return JSON.parse(await fs.readFile(routesFile(), "utf8"));
  } catch (error) {
    // Only a file not written yet means no routes. Any other failure must stop the
    // change: saving over an unread file would drop every other tenant's route. A JSON
    // error quotes the file, which holds secrets, so only its name is passed on.
    if (error.code !== "ENOENT") throw Object.assign(new Error("The webhook routes cannot be read: " + (error.code || error.name)), { status: 503 });
    return { schema_version: "webhook-routes.v1", routes: {} };
  }
}

async function writeRoutes(data) {
  const dir = path.dirname(routesFile());
  const uid = Number(process.env.IOT_WEBHOOK_RECEIVER_UID || 1000);
  await fs.mkdir(dir, { recursive: true, mode: 0o700 });
  await fs.chown(dir, uid, uid).catch(() => {});
  await replaceFile(routesFile(), JSON.stringify({ ...data, schema_version: "webhook-routes.v1", generated_at: new Date().toISOString() }), uid);
}

// The webhook receiver's routing entry for one adapter, and its publish-only broker
// identity (ADR-022). Laravel calls this on every routing or secret change.
async function webhook(body) {
  const adapter = id(body.adapter_uuid);
  ensure(/^[A-Za-z0-9]{16,64}$/.test(body.ingest_id || ""), "Invalid ingest identifier");
  ensure(["sampling", "running", "paused", "removed"].includes(body.state), "Invalid webhook state");
  const mode = body.auth?.mode;
  ensure(body.state === "removed" || ["header", "hmac", "url"].includes(mode), "Invalid webhook authentication");
  const ctx = await provisionTenant(body.tenant);
  const username = "webhook-" + adapter;
  const job = routesLock.then(async () => {
    const data = await readRoutes();
    for (const [key, route] of Object.entries(data.routes))
      if (route.adapter_uuid === adapter && key !== body.ingest_id) delete data.routes[key];
    if (body.state === "removed") {
      await control(ctx.url, ctx.ca, body.tenant.ingress_admin_password, [{ command: "disableClient", username }]).catch(() => {});
      delete data.routes[body.ingest_id];
      await writeRoutes(data);
      return { configured: true };
    }
    const existing = data.routes[body.ingest_id];
    const known = existing?.adapter_uuid === adapter && existing.broker?.password && existing.broker.url === ctx.url;
    const password = known ? existing.broker.password : crypto.randomBytes(32).toString("hex");
    const topic = webhookTopic(adapter);
    // Re-provisioning disables the client, which would drop the receiver's live
    // connection on every secret change; the identity only changes with the broker.
    if (!known)
      await control(ctx.url, ctx.ca, body.tenant.ingress_admin_password, clientCommands(username, password, [
        { acltype: "publishClientSend", topic, allow: true, priority: 0 },
        { acltype: "subscribeLiteral", topic: topic + "/status", allow: true, priority: 0 },
        { acltype: "publishClientReceive", topic: topic + "/status", allow: true, priority: 0 },
      ]));
    ensure(Array.isArray(body.secrets) && body.secrets.length <= 2, "At most two active secrets");
    data.routes[body.ingest_id] = {
      adapter_uuid: adapter,
      tenant_uuid: id(body.tenant.uuid),
      state: body.state,
      broker: { url: ctx.url, ca: ctx.ca, username, password },
      topic,
      status_topic: topic + "/status",
      auth: {
        mode,
        header: body.auth.header || null,
        scheme: body.auth.scheme ?? null,
        signature_header: body.auth.signature_header || null,
        encoding: body.auth.encoding || null,
        prefix: body.auth.prefix || null,
        timestamp_header: body.auth.timestamp_header || null,
      },
      secrets: body.secrets.map((secret) => ({
        uuid: id(secret.uuid),
        ...(mode === "hmac" ? { key: String(secret.value) } : { sha256: hashToken(secret.value) }),
        expires_at: secret.expires_at || null,
      })),
    };
    await writeRoutes(data);
    return { configured: true };
  });
  routesLock = job.catch(() => {});
  return job;
}

async function removeRoutes(adapter) {
  const job = routesLock.then(async () => {
    const data = await readRoutes();
    const owned = Object.keys(data.routes).filter((key) => data.routes[key].adapter_uuid === adapter);
    for (const key of owned) delete data.routes[key];
    if (owned.length) await writeRoutes(data);
  });
  routesLock = job.catch(() => {});
  return job;
}

module.exports = { webhookTopic, readRoutes, webhook, removeRoutes };
