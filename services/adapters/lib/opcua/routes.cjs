// The adapter manager's OPC UA routes (spec 038, contracts/manager-api.md): what a server
// offers, testing a connection, and browsing it before anything is deployed. Laravel
// sends the connection, its secrets and the organization's private ranges with each
// call. A session is kept per connection and closed after 2 idle minutes (research R8).
//
// A connection that cannot be made answers { reason, message, fix } with HTTP 200, so
// the API can show the reason and its fix.
const crypto = require("node:crypto");
const os = require("node:os");
const path = require("node:path");
const { exploreCertificate } = require("node-opcua-crypto");
const { children, read, search, similar } = require("./browse.cjs");
const { check } = require("./check.cjs");
const { checkRanges } = require("./address.cjs");
const { AttributeIds } = require("node-opcua-client");
const { resolveMap } = require("./resolve.cjs");
const { ConnectionFailed, endpoints, open } = require("./session.cjs");

const IDLE_MS = 2 * 60_000;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i;

function ensure(condition, message) {
  if (!condition) throw Error(message);
}

function certificateInfo(der) {
  if (!der) return null;
  const buffer = Buffer.from(der);
  const info = exploreCertificate(buffer).tbsCertificate;
  const names = { commonName: "CN", organizationName: "O", organizationalUnitName: "OU", localityName: "L", stateOrProvinceName: "ST", countryName: "C", domainComponent: "DC" };
  const subject = Object.entries(info.subject || {})
    .filter(([key, value]) => names[key] && typeof value === "string")
    .map(([key, value]) => `${names[key]}=${value}`)
    .join(", ");
  return {
    subject,
    fingerprint: crypto.createHash("sha256").update(buffer).digest("hex"),
    valid_from: info.validity?.notBefore?.toISOString?.() ?? null,
    valid_to: info.validity?.notAfter?.toISOString?.() ?? null,
    application_uri: info.extensions?.subjectAltName?.uniformResourceIdentifier?.[0] ?? null,
    der: buffer.toString("base64"),
  };
}

// The session settings of a connection as Laravel sends it: the connection, its secrets
// and the organization's private ranges. Shared by the manager's routes and the tenant
// runtime's source.
function settingsOf(body, { pkiRoot, allowPrivate = false }) {
  const c = body.connection || {};
  ensure(UUID.test(String(c.uuid)), "A connection uuid is required");
  ensure(typeof c.endpoint_url === "string" && c.endpoint_url.startsWith("opc.tcp://"), "An opc.tcp:// endpoint is required");
  const secrets = body.secrets || {};
  const platformRanges = body.platform_ranges || [];
  const privateRanges = checkRanges(body.private_ranges || [], platformRanges);
  const identity = c.identity || "anonymous";
  return {
    endpointUrl: c.endpoint_url,
    security: { policy: c.security_policy || "None", mode: c.security_mode || "None" },
    serverFingerprint: c.server_fingerprint || null,
    auth: identity === "username" ? { type: "username", username: secrets.username, password: secrets.password }
      : identity === "certificate" ? { type: "certificate", certificate: secrets.user_certificate, privateKey: secrets.user_private_key }
        : { type: "anonymous" },
    pki: secrets.client_certificate
      ? { root: pkiRoot, connection: c.uuid, certificate: secrets.client_certificate, privateKey: secrets.client_private_key }
      : null,
    pkiRoot,
    network: { allowPrivate, privateRanges, platformRanges },
  };
}

// The same connection signed in as its write identity (spec 040): null when the request
// carries no write sign-in.
function writeSettingsOf(body, options) {
  if (!body.write?.identity) return null;
  const s = body.secrets || {};
  return settingsOf({
    ...body,
    connection: { ...body.connection, identity: body.write.identity },
    secrets: { ...s, username: s.write_username, password: s.write_password, user_certificate: s.write_user_certificate, user_private_key: s.write_user_private_key },
  }, options);
}

// The routes that work on an open session, whoever holds it: the manager's own, or the
// tenant runtime's while it collects (T112).
const SESSION_ROUTES = new Set(["/opcua/browse", "/opcua/read", "/opcua/search", "/opcua/similar", "/opcua/check"]);

async function operate(connection, route, body) {
  switch (route) {
    case "/opcua/browse":
      return children(connection, body.parent || null, { cursor: body.cursor || null });
    case "/opcua/read":
      ensure(Array.isArray(body.points) && body.points.length >= 1 && body.points.length <= 200, "Read 1 to 200 points");
      return { points: await read(connection, body.points) };
    case "/opcua/search":
      ensure(typeof body.text === "string" && body.text.trim().length > 0, "Search for some text");
      return search(connection, body.root || null, body.text.trim());
    case "/opcua/similar": {
      const e = body.equipment || {};
      ensure(typeof e.namespace_uri === "string" && Array.isArray(e.path) && e.path.length > 0, "Name the equipment with its namespace URI and path");
      ensure(Array.isArray(body.points) && body.points.length >= 1 && body.points.length <= 500, "Name 1 to 500 points");
      const by = body.by || "type";
      ensure(["type", "names", "pattern"].includes(by), "Look for similar equipment by type, names or pattern");
      const found = await similar(connection, e, body.points, { by, root: body.root || null });
      return { matches: [...found], truncated: Boolean(found.truncated) };
    }
    case "/opcua/check": {
      const map = body.point_map;
      ensure(map && Array.isArray(map.readings) && Array.isArray(map.equipment), "A point map is required");
      return check(connection, map);
    }
    default:
      throw Error("Unknown OPC UA route");
  }
}

// An answer from a tenant runtime older than spec 040 says nothing about writing: its
// reads carry no `writable` and its check verified no command point. Such an answer is
// set aside and the manager asks the server itself, so a command point is never passed
// by a runtime that did not look.
function saysNothingOfWriting(route, body, answer) {
  if (!answer || answer.reason) return false;
  if (route === "/opcua/read") return (answer.points || []).some((p) => "data_type" in p && !("writable" in p));
  // A check that looked says of every reading whether its point may be written (null
  // when it was not found), and counts the command points it verified.
  if (route === "/opcua/check")
    return typeof answer.totals?.commands !== "number" || (answer.equipment || []).some((e) => (e.readings || []).some((row) => !("writable" in row)));
  return false;
}

/**
 * The write check of a connection test (spec 040 FR-010): sign in as the write identity
 * and read what that identity may do with one command point. It writes nothing.
 * `map` is a point map cut down to one equipment, or null when no data source through
 * the connection has a command point yet.
 */
async function writeCheck(settings, map) {
  const connection = await open(settings);
  try {
    const reading = map?.readings?.find((r) => r.command);
    if (!reading) return { signed_in: true, point: null, writable: null };
    const [entry] = await resolveMap(connection, { ...map, equipment: map.equipment.slice(0, 1) });
    const node = entry?.points?.[reading.key];
    if (!node) return { signed_in: true, point: null, writable: null };
    const level = await connection.session.read({ nodeId: node, attributeId: AttributeIds.UserAccessLevel });
    return { signed_in: true, point: { source_id: entry.source_id, key: reading.key }, writable: level.statusCode.isGood() && (Number(level.value?.value) & 2) === 2 };
  } finally {
    await connection.close();
  }
}

// A failure to connect answers its reason; anything else is a request error.
async function guarded(run, onBroken = () => {}) {
  try {
    return await run();
  } catch (error) {
    if (error instanceof ConnectionFailed) {
      const answer = error.toJSON();
      if (error.reason === "server_certificate_changed" && error.presented) answer.server_certificate = certificateInfo(error.presented);
      return answer;
    }
    // A session that broke under a call is dropped, so the next call opens a new one.
    if (/BadSession|closed|disconnected|ECONNRESET/i.test(String(error?.message))) {
      onBroken();
      return new ConnectionFailed("unreachable", error).toJSON();
    }
    throw error;
  }
}

class Routes {
  /**
   * live(route, body): asks the tenant runtime to run a session route through the
   * session it collects with; resolves to the answer, or undefined when the runtime holds
   * no such session (a server that allows one session can then still be browsed, T112).
   */
  constructor({ pkiRoot = path.join(os.tmpdir(), "iot-os-opcua"), allowPrivate = () => false, idleMs = IDLE_MS, live = null } = {}) {
    this.pkiRoot = pkiRoot;
    this.allowPrivate = allowPrivate;
    this.idleMs = idleMs;
    this.live = live;
    this.sessions = new Map(); // connection uuid -> { key, connection: Promise, timer }
  }

  settings(body) {
    return settingsOf(body, { pkiRoot: this.pkiRoot, allowPrivate: this.allowPrivate() });
  }

  // One session per connection, replaced when its settings change.
  async session(body) {
    const settings = this.settings(body);
    const uuid = body.connection.uuid;
    const key = crypto.createHash("sha256").update(JSON.stringify(settings)).digest("hex");
    let held = this.sessions.get(uuid);
    if (held && held.key !== key) {
      await this.close(uuid);
      held = null;
    }
    if (!held) {
      held = { key, connection: open(settings), timer: null };
      this.sessions.set(uuid, held);
      held.connection.catch(() => this.sessions.get(uuid) === held && this.sessions.delete(uuid));
      held.connection.then((c) => c.client.once("close", () => this.sessions.get(uuid) === held && this.sessions.delete(uuid)), () => {});
    }
    clearTimeout(held.timer);
    held.timer = setTimeout(() => this.close(uuid), this.idleMs);
    held.timer.unref?.();
    return held.connection;
  }

  async close(uuid) {
    const held = this.sessions.get(uuid);
    if (!held) return;
    this.sessions.delete(uuid);
    clearTimeout(held.timer);
    const connection = await held.connection.catch(() => null);
    await connection?.close();
  }

  async closeAll() {
    await Promise.all([...this.sessions.keys()].map((uuid) => this.close(uuid)));
  }

  guarded(run) {
    return guarded(run);
  }

  // The same connection, signed in as its write identity; the session is closed at once.
  async writeCheck(body) {
    const settings = writeSettingsOf(body, { pkiRoot: this.pkiRoot, allowPrivate: this.allowPrivate() });
    const answer = await guarded(() => writeCheck(settings, body.write.point_map || null));
    return answer.reason ? { signed_in: false, reason: answer.reason, message: answer.message, fix: answer.fix ?? null } : answer;
  }

  async handle(route, body) {
    if (SESSION_ROUTES.has(route)) {
      if (this.live) {
        const answer = await this.live(route, body).catch(() => undefined);
        if (answer !== undefined && !saysNothingOfWriting(route, body, answer)) return answer;
      }
      return guarded(async () => operate(await this.session(body), route, body));
    }
    switch (route) {
      case "/opcua/endpoints":
        return this.guarded(async () => {
          const settings = this.settings(body);
          const offered = await endpoints(settings.endpointUrl, settings);
          return { endpoints: offered.map(({ server_certificate: der, ...rest }) => ({ ...rest, server_certificate: certificateInfo(der) })) };
        });
      case "/opcua/test":
        return this.guarded(async () => {
          await this.close(body.connection?.uuid);
          const connection = await this.session(body);
          const answer = { connected: true, limits: connection.limits, clock_difference_ms: connection.clockDifferenceMs, security: connection.security };
          // A write sign-in that fails does not fail the test: reading goes on (spec 040).
          if (body.write) answer.write = await this.writeCheck(body);
          return answer;
        });
      default:
        return undefined;
    }
  }
}

module.exports = { Routes, SESSION_ROUTES, certificateInfo, guarded, operate, saysNothingOfWriting, settingsOf, writeCheck, writeSettingsOf };
