// The manager's HTTP interface, for the API alone: one bearer token, JSON both ways.
const crypto = require("node:crypto");
const http = require("node:http");
const path = require("node:path");
const { Routes: OpcuaRoutes } = require("../opcua/routes.cjs");
const { deploy, remove } = require("./adapters.cjs");
const { connectionTest, control } = require("./broker.cjs");
const { expiring } = require("./certificates.cjs");
const { liveSession } = require("./runtimes.cjs");
const { allowPrivate, ensure, id, stateRoot, token } = require("./settings.cjs");
const { provisionClient, provisionTenant } = require("./tenants.cjs");
const { decoderTest, pollTest } = require("./trials.cjs");
const { webhook } = require("./webhooks.cjs");

const locks = new Map();
const MAX_BODY = 8 * 1024 * 1024;

async function handle(route, body) {
  if (route === "/test") return decoderTest(body);
  if (route === "/connection-test") return connectionTest(body);
  if (route === "/webhook") return webhook(body);
  if (route === "/poll-test") return pollTest(body);
  if (route === "/provision")
    return provisionTenant(body.tenant).then((ctx) => ({
      broker_url: ctx.broker_url,
      ca_certificate: ctx.ca,
    }));
  if (route === "/credential") {
    const ctx = await provisionClient(
      body.tenant,
      body.username,
      body.password,
      body.topics,
      false,
    );
    return { broker_url: ctx.broker_url, ca_certificate: ctx.ca };
  }
  if (route === "/revoke") {
    const ctx = await provisionTenant(body.tenant);
    ensure(
      /^(adapter|device)-[a-f0-9-]{36}$/.test(body.username),
      "Invalid ingress identity",
    );
    await control(ctx.url, ctx.ca, body.tenant.ingress_admin_password, [
      { command: "disableClient", username: body.username },
    ]);
    return { revoked: true };
  }
  if (route === "/deploy") return deploy(body);
  if (route === "/remove") return remove(body);
  throw Error("Unknown manager operation");
}

const opcua = new OpcuaRoutes({ pkiRoot: path.join(stateRoot, "opcua-pki"), allowPrivate, live: liveSession });

const server = http.createServer(async (req, res) => {
  if (req.url === "/health" && req.method === "GET") {
    res.writeHead(token ? 200 : 503, { "Content-Type": "application/json" });
    // A count only: tenant runtimes share this network (ADR-010).
    return res.end(JSON.stringify({ ready: !!token, expiring_certificates: expiring() }));
  }
  const expected = Buffer.from("Bearer " + (token || ""));
  const received = Buffer.from(req.headers.authorization || "");
  if (
    !token ||
    expected.length !== received.length ||
    !crypto.timingSafeEqual(expected, received)
  ) {
    res.writeHead(401);
    return res.end();
  }
  if (req.method !== "POST") {
    res.writeHead(405);
    return res.end();
  }
  try {
    // Decoded once, whole: a chunk can end inside a character. What is over the limit is
    // read and dropped: an answer given while the caller still sends can be lost to a reset.
    const chunks = [];
    let size = 0;
    for await (const chunk of req) {
      size += chunk.length;
      if (size <= MAX_BODY) chunks.push(chunk);
    }
    ensure(size <= MAX_BODY, "Request too large");
    const body = JSON.parse(Buffer.concat(chunks).toString("utf8"));
    const key = body.tenant?.uuid;
    let result;
    if (req.url.startsWith("/opcua/")) {
      // Per connection, not per tenant: browsing must not wait behind a deployment.
      result = await opcua.handle(req.url, body);
      ensure(result !== undefined, "Unknown OPC UA route");
    } else if (key) {
      id(key);
      const previous = locks.get(key) || Promise.resolve();
      const job = previous.catch(() => {}).then(() => handle(req.url, body));
      locks.set(key, job);
      try {
        result = await job;
      } finally {
        if (locks.get(key) === job) locks.delete(key);
      }
    } else result = await handle(req.url, body);
    res.writeHead(200, {
      "Content-Type": "application/json",
      "Cache-Control": "no-store",
    });
    res.end(JSON.stringify(result));
  } catch (error) {
    // Not the request's fault: the API answers that it did not finish, and tries again.
    if (error.status === 503) console.error(error.message);
    res.writeHead(error.status === 503 ? 503 : 422, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ error: String(error.message).slice(0, 300) }));
  }
});

module.exports = { server };
