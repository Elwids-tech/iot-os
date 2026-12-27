// A tenant's Node-RED, by its admin API and the platform's OPC UA route.
const fs = require("node:fs/promises");
const path = require("node:path");
const { exists } = require("./files.cjs");
const { ensure, id, prefix, stateRoot } = require("./settings.cjs");

async function admin(ctx, method, url, body) {
  const response = await fetch(`http://${ctx.name}-runtime:1880${url}`, {
    method,
    headers: {
      Authorization: "Bearer " + ctx.state.adminToken,
      "Content-Type": "application/json",
      "Node-RED-API-Version": "v2",
      "Node-RED-Deployment-Type": "flows",
    },
    ...(body ? { body: JSON.stringify(body) } : {}),
    signal: AbortSignal.timeout(15000),
  });
  ensure(response.ok, "Node-RED deployment failed");
  return response.status === 204 ? {} : response.json();
}

async function runtimeReady(ctx) {
  for (let i = 0; i < 30; i++) {
    try {
      return await admin(ctx, "GET", "/flows");
    } catch {
      await new Promise((r) => setTimeout(r, 1000));
    }
  }
  throw Error("Tenant Node-RED runtime did not become ready");
}

// Spec 038: testing and browsing OPC UA servers. While the organization's runtime
// collects through a connection, browsing and reading go through that runtime's session,
// so a server that allows one session can still be browsed (T112). Laravel names the
// tenant with { uuid } when the organization has a runtime.
async function liveSession(route, body) {
  const tenant = body.tenant;
  if (!tenant?.uuid) return undefined;
  const file = path.join(stateRoot, id(tenant.uuid), "manager.json");
  if (!(await exists(file))) return undefined;
  const { adminToken } = JSON.parse(await fs.readFile(file, "utf8"));
  const { tenant: _tenant, ...forwarded } = body;
  const response = await fetch(`http://${prefix(tenant)}-runtime:1880/iot-os/opcua`, {
    method: "POST",
    headers: { Authorization: "Bearer " + adminToken, "Content-Type": "application/json" },
    body: JSON.stringify({ route, body: forwarded }),
    signal: AbortSignal.timeout(60000),
  });
  if (!response.ok) return undefined;
  return heldAnswer(await response.json());
}

// What a runtime's session answered, or undefined when it holds none. A runtime runs the
// version of its last deployment, and an older one lists the names of a point's states from
// 0 whatever their numbers are: "Auto" would be offered for the number that means off. An
// answer with such names is set aside, and the manager asks the server itself.
function heldAnswer({ held, states_at_numbers: numbered, result }) {
  if (!held) return undefined;
  const points = [...(result?.points || []), ...(result?.equipment || []).flatMap((e) => e.readings || [])];
  if (!numbered && points.some((p) => p.data_type === "state" && p.states)) return undefined;
  return result;
}

module.exports = { admin, heldAnswer, runtimeReady, liveSession };
