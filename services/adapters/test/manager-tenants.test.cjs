// The adapter manager's tenants over its HTTP interface: provisioning, broker accounts,
// deployments, webhook routes and removal, with docker, the brokers and Node-RED faked.
const { after, before, describe, test } = require("node:test");
const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");
const world = require("./fake-tenants.cjs");
const { assertConforms, contract } = require("./contract-check.cjs");
const { hashToken } = require("../lib/webhook.cjs");
const { server } = require("../manager.cjs");

const { broker, container, post, state, tenant } = world;
const PASSWORD = "p".repeat(40);
const adapterId = (n) => `20000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const names = (t) => {
  const name = `adapter-${crypto.createHash("sha256").update("manager-test").digest("hex").slice(0, 8)}-${t.uuid}`;
  return { broker: name + "-mqtt", runtime: name + "-runtime" };
};
const file = (t, ...parts) => path.join(state, t.uuid, ...parts);
const read = (t, ...parts) => fs.readFileSync(file(t, ...parts), "utf8");
const mode = (t, ...parts) => (fs.statSync(file(t, ...parts)).mode & 0o777).toString(8);
const routesFile = path.join(state, "webhooks", "routes.json");
const routes = () => JSON.parse(fs.readFileSync(routesFile, "utf8"));
const allows = (t, username) => broker(names(t).broker).roles[username].map((acl) => `${acl.acltype} ${acl.topic} ${acl.allow}`).sort();
const ok = async (answer) => {
  const { status, body } = await answer;
  assert.equal(status, 200, JSON.stringify(body));
  return body;
};
const refused = async (answer, message, status = 422) => {
  const { status: actual, body } = await answer;
  assert.equal(actual, status, JSON.stringify(body));
  assert.match(body.error, message);
};
const provision = (t) => ok(post(server, "/provision", { tenant: t }));

// What a device relies on: the CA it was given signs the broker's certificate for both
// names the broker is reached by, and the broker's own user can read the key.
function assertUsableCertificate(t, ca) {
  assert.equal(read(t, "tls", "ca.crt"), ca);
  for (const host of ["mqtt.example.com", names(t).broker])
    execFileSync("openssl", ["verify", "-CAfile", file(t, "tls", "ca.crt"), "-verify_hostname", host, "-purpose", "sslserver", file(t, "tls", "server.crt")], { stdio: "pipe" });
  const certificate = new crypto.X509Certificate(read(t, "tls", "server.crt"));
  assert.equal(certificate.checkPrivateKey(crypto.createPrivateKey(read(t, "tls", "server.key"))), true);
  assert.equal(world.owners.get(path.join(t.uuid, "tls", "server.key")), 1883);
  assert.equal(mode(t, "tls", "server.key"), "600");
  assert.equal(mode(t, "ca.key"), "600");
}

before(() => new Promise((resolve) => server.listen(0, "127.0.0.1", resolve)));
after(() => {
  server.close();
  world.cleanUp();
});

describe("provisioning a tenant", () => {
  test("starts its broker and runtime, limited, with its own certificates and no open access", async () => {
    const t = tenant();
    const answer = await provision(t);
    assert.deepEqual(Object.keys(answer).sort(), ["broker_url", "ca_certificate"]);
    assert.equal(answer.broker_url, `mqtts://mqtt.example.com:${t.listen_port}`);
    assertUsableCertificate(t, answer.ca_certificate);
    assert.equal(mode(t), "700");
    assert.equal(mode(t, "manager.json"), "600");

    const [mqtt, runtime] = [container(names(t).broker), container(names(t).runtime)];
    for (const { args, Config } of [mqtt, runtime]) {
      assert.equal(Config.Labels["iot.adapter.managed"], "true");
      assert.equal(Config.Labels["iot.adapter.project"], "manager-test");
      assert.match(args.join(" "), /--restart unless-stopped .*--network platform-test .*--security-opt no-new-privileges/);
    }
    const host = `/host/adapters/${t.uuid}`;
    assert.match(mqtt.args.join(" "), new RegExp(`--memory 256m --cpus 0.5 .* -p 127.0.0.1:${t.listen_port}:8883 -v ${host}/broker:/mosquitto/data -v ${host}/tls:/certs:ro -v ${host}/mosquitto.conf:/mosquitto/config/mosquitto.conf:ro example/broker:test$`));
    assert.match(runtime.args.join(" "), new RegExp(`--memory 512m --cpus 1 .*--cap-drop ALL -v ${host}/runtime:/data .*IOT_ADAPTER_ALLOW_PRIVATE_BROKERS=false .*IOT_ADAPTER_POLL_REQUESTS_PER_MINUTE=60 example/runtime:test$`));
    assert.equal(world.owners.get(path.join(t.uuid, "runtime")), 1000);
    assert.match(read(t, "mosquitto.conf"), /^listener 8883\nallow_anonymous false\n/);
    assert.deepEqual(broker(names(t).broker).defaults, { publishClientSend: false, publishClientReceive: false, subscribe: false, unsubscribe: true });

    // Secrets reach docker through its environment: arguments show in the process list.
    const secrets = Object.values(JSON.parse(read(t, "manager.json"))).concat(world.ADMIN_PASSWORD);
    const calls = world.dockerCalls().filter((call) => JSON.stringify(call.args).includes(t.uuid));
    assert.ok(calls.some((call) => call.args[1] === "--rm" && call.env.BOOTSTRAP_PASSWORD === world.ADMIN_PASSWORD));
    for (const secret of secrets) assert.ok(!calls.some((call) => call.args.join(" ").includes(secret)));
  });

  test("again changes nothing: same certificates, secrets and containers", async () => {
    const t = tenant();
    const first = await provision(t);
    const before = { secrets: read(t, "manager.json"), certificate: read(t, "tls", "server.crt"), broker: container(names(t).broker), runtime: container(names(t).runtime), openssl: world.opensslCalls().length };
    assert.deepEqual(await provision(t), first);
    assert.equal(read(t, "manager.json"), before.secrets);
    assert.equal(read(t, "tls", "server.crt"), before.certificate);
    assert.equal(world.opensslCalls().length, before.openssl);
    for (const kind of ["broker", "runtime"]) assert.deepEqual(container(names(t)[kind]), { ...before[kind], starts: 2 });
  });

  test("on another port recreates its broker only, and keeps its certificates", async () => {
    const t = tenant();
    const first = await provision(t);
    const before = container(names(t).runtime);
    const answer = await provision({ ...t, listen_port: 25000 });
    assert.equal(answer.broker_url, "mqtts://mqtt.example.com:25000");
    assert.equal(answer.ca_certificate, first.ca_certificate);
    assert.match(container(names(t).broker).args.join(" "), / -p 127\.0\.0\.1:25000:8883 /);
    assert.equal(container(names(t).broker).starts, 1);
    assert.equal(container(names(t).runtime).created, before.created);
  });

  // Whatever step fails, the next request completes the tenant.
  for (const [step, fail] of [
    ["issuing the CA", () => world.failOnce("openssl", "^req -x509")],
    ["making the broker's key", () => world.failOnce("openssl", "server.csr -subj")],
    ["signing the broker's certificate", () => world.failOnce("openssl", "^x509 -req")],
    ["writing the CA out", () => world.failOnce("openssl", "after:^req -x509")],
    ["writing the broker's certificate out", () => world.failOnce("openssl", "after:^x509 -req")],
    ["giving the broker its key", () => world.refuseChownOnce(/server\.key$/)],
    ["writing the tenant's secrets", () => world.tearWriteOnce(/manager\.json/)],
    ["writing the broker's settings", () => world.tearWriteOnce(/mosquitto\.conf/)],
    ["creating the broker's accounts", () => world.failOnce("docker", "^run --rm")],
    ["starting the broker", () => world.failOnce("docker", "^run -d --name \\S+-mqtt ")],
    ["starting the runtime", () => world.failOnce("docker", "^run -d --name \\S+-runtime ")],
  ])
    test(`that failed at ${step} is completed by the next request`, async () => {
      const t = tenant();
      fail();
      assert.equal((await post(server, "/provision", { tenant: t })).status, 422);
      const answer = await provision(t);
      assertUsableCertificate(t, answer.ca_certificate);
      assert.ok(container(names(t).broker) && container(names(t).runtime));
      // Node-RED answers to the secrets on disk, so what was kept is what runs.
      assert.equal(container(names(t).runtime).env.IOT_NODE_RED_ADMIN_TOKEN, JSON.parse(read(t, "manager.json")).adminToken);
    });

  test("that failed while replacing a container is completed by the next request", async () => {
    const t = tenant();
    await provision(t);
    world.failOnce("docker", "^run -d --name \\S+-mqtt ");
    const moved = { ...t, listen_port: 25001 };
    assert.equal((await post(server, "/provision", { tenant: moved })).status, 422);
    assert.equal(container(names(t).broker), null);
    await provision(moved);
    assert.match(container(names(t).broker).args.join(" "), / -p 127\.0\.0\.1:25001:8883 /);
  });

  test("whose broker never answers says so, and completes once it does", async (t) => {
    const mine = tenant();
    // The manager waits a second between its 15 attempts.
    const real = globalThis.setTimeout;
    t.mock.method(globalThis, "setTimeout", (run, ms, ...args) => real(run, ms === 1000 ? 1 : ms, ...args));
    broker(names(mine).broker).refuse = () => true;
    await refused(post(server, "/provision", { tenant: mine }), /^Tenant broker did not become ready$/);
    assert.equal(container(names(mine).runtime), null);
    broker(names(mine).broker).refuse = null;
    await provision(mine);
    assert.ok(container(names(mine).runtime));
  });

  test("leaves a container of another project alone", async () => {
    const t = tenant();
    const foreign = path.join(world.root, "containers", names(t).broker + ".json");
    fs.writeFileSync(foreign, JSON.stringify({ Image: "id-of-example/broker:test", Config: { Labels: { "iot.adapter.project": "another" } }, args: [], env: {}, starts: 1 }));
    await refused(post(server, "/provision", { tenant: t }), /^Runtime resource ownership mismatch$/);
    assert.equal(container(names(t).broker).starts, 1);
  });

  test("with an identifier or port that is not valid touches nothing", async () => {
    const calls = world.dockerCalls().length;
    const found = fs.readdirSync(state).length;
    const t = tenant();
    for (const uuid of ["../../etc", "a/b", t.uuid + "/x"]) await refused(post(server, "/provision", { tenant: { ...t, uuid } }), /^Invalid resource identifier$/);
    for (const listen_port of [80, 70000, "20001", 20000.5, undefined]) await refused(post(server, "/provision", { tenant: { ...t, listen_port } }), /^Invalid tenant port$/);
    assert.equal(world.dockerCalls().length, calls);
    assert.equal(fs.readdirSync(state).length, found);
  });
});

describe("a tenant's broker accounts", () => {
  const username = "device-30000000-0000-4000-8000-000000000001";
  test("a device's credential publishes to its topics and nothing else, and can be revoked", async () => {
    const t = tenant();
    const answer = await ok(post(server, "/credential", { tenant: t, username, password: PASSWORD, topics: ["plant/1/#", "plant/2/state"] }));
    assert.equal(answer.broker_url, `mqtts://mqtt.example.com:${t.listen_port}`);
    assert.equal(answer.ca_certificate, read(t, "tls", "ca.crt"));
    const { clients } = broker(names(t).broker);
    assert.deepEqual(clients[username], { enabled: true, password: PASSWORD, roles: [username] });
    assert.deepEqual(allows(t, username), ["publishClientSend plant/1/# true", "publishClientSend plant/2/state true"]);

    // A new password and other topics replace the old ones.
    await ok(post(server, "/credential", { tenant: t, username, password: "q".repeat(40), topics: ["plant/3"] }));
    assert.equal(clients[username].password, "q".repeat(40));
    assert.deepEqual(allows(t, username), ["publishClientSend plant/3 true"]);

    assert.deepEqual(await ok(post(server, "/revoke", { tenant: t, username })), { revoked: true });
    assert.equal(clients[username].enabled, false);
  });

  test("names, passwords and topics that are not allowed are refused", async () => {
    const t = tenant();
    const ask = (change) => post(server, "/credential", { tenant: t, username, password: PASSWORD, topics: ["plant/#"], ...change });
    for (const change of [{ username: "adapter-admin" }, { username: "webhook-" + adapterId(1) }, { password: "short" }]) await refused(ask(change), /^Invalid ingress credential$/);
    for (const topic of ["#", "+/x", "$SYS/#", "spBv1.0/group/#", "iot-os/webhook/x", "a/#/b", "a#", "a\0b", "x".repeat(256), 7]) await refused(ask({ topics: [topic] }), /^Invalid or reserved MQTT topic$/);
    for (const topics of [[], "plant/#", Array(33).fill("a")]) await refused(ask({ topics }), /^Choose 1 to 32 topic filters$/);
    await refused(post(server, "/revoke", { tenant: t, username: "adapter-admin" }), /^Invalid ingress identity$/);
    assert.deepEqual(broker(names(t).broker).clients, {});
  });

  test("a change the broker rejects is an error", async () => {
    const t = tenant();
    await provision(t);
    broker(names(t).broker).refuse = (commands) => commands[0].command === "createRole";
    await refused(post(server, "/credential", { tenant: t, username, password: PASSWORD, topics: ["plant/#"] }), /^Tenant broker rejected provisioning$/);
  });
});

describe("deploying an adapter", () => {
  const revision_uuid = "40000000-0000-4000-8000-000000000001";
  const deployment = (t, n, source, change = {}) => ({
    tenant: t, adapter_uuid: adapterId(n), revision_uuid, name: "Meters", code: "function decode() {}", profile: { parameters: [] },
    source, upstream: { url: "mqtts://platform.test:8883", username: "up", password: "upstream-password", ca_certificate: "ca" }, ...change,
  });
  const flows = (t) => world.runtime(names(t).runtime).flows;
  const sourceNode = (t, n) => flows(t).find((node) => node.id === `adapter-${adapterId(n)}-source`);

  test("on the platform's broker gives the adapter and its hardware their accounts, and keeps the other flows", async () => {
    const t = tenant();
    const hardware = { username: "device-30000000-0000-4000-8000-000000000002", password: "h".repeat(40) };
    const answer = await ok(post(server, "/deploy", deployment(t, 1, { type: "platform", password: PASSWORD, topics: ["plant/#"] }, { hardware_credentials: [hardware] })));
    assert.deepEqual(answer, { applied: true, broker_url: `mqtts://mqtt.example.com:${t.listen_port}`, ca_certificate: read(t, "tls", "ca.crt") });
    const username = "adapter-" + adapterId(1);
    assert.deepEqual(allows(t, username), ["publishClientReceive plant/# true", "subscribeLiteral plant/# true"]);
    assert.deepEqual(allows(t, hardware.username), ["publishClientSend plant/# true"]);
    const node = sourceNode(t, 1);
    assert.deepEqual(node.source, { url: `mqtts://${names(t).broker}:8883`, topics: ["plant/#"], managed: true });
    assert.deepEqual(node.credentials, { username, password: PASSWORD, ca_certificate: read(t, "tls", "ca.crt") });
    assert.equal(flows(t).find((n) => n.type === "iot-adapter-reporter").callback_url, "http://api.test/events");

    await ok(post(server, "/deploy", deployment(t, 2, { type: "platform", password: PASSWORD, topics: ["other/#"] })));
    await ok(post(server, "/deploy", deployment(t, 1, { type: "platform" }, { action: "pause", source: { type: "platform", password: PASSWORD, topics: ["plant/#"] } })));
    assert.deepEqual(flows(t).filter((n) => n.type === "tab").map((n) => n.id), ["someone-else", "adapter-" + adapterId(2)]);
  });

  test("from a vendor's broker, a webhook, a poll and an OPC UA server builds each source", async () => {
    const t = tenant();
    await ok(post(server, "/deploy", deployment(t, 1, { type: "mqtt", url: "mqtts://broker.example.com:8883", username: "v", password: "vendor", topics: ["v/#"] })));
    assert.deepEqual(sourceNode(t, 1).source, { url: "mqtts://broker.example.com:8883", topics: ["v/#"], managed: false });

    await ok(post(server, "/deploy", deployment(t, 2, { type: "webhook", password: PASSWORD })));
    const topic = "iot-os/webhook/" + adapterId(2);
    assert.deepEqual(sourceNode(t, 2).source, { type: "webhook", url: `mqtts://${names(t).broker}:8883`, topics: [topic], managed: true });
    assert.deepEqual(allows(t, "adapter-" + adapterId(2)), [`publishClientReceive ${topic} true`, `publishClientSend ${topic}/status true`, `subscribeLiteral ${topic} true`]);

    const settings = contract("source-settings.v1").fixture;
    await ok(post(server, "/deploy", deployment(t, 3, { ...settings, token: "poll-token" })));
    assert.deepEqual(sourceNode(t, 3).source, { ...settings, managed: false });
    assert.deepEqual(sourceNode(t, 3).credentials, { token: "poll-token" });

    const connection = { uuid: "50000000-0000-4000-8000-000000000001", endpoint_url: "opc.tcp://plant.example.com:4840" };
    const point_map = { readings: [{ key: "t" }], equipment: [{ id: "e" }] };
    const write = { identity: "username", rate: { per_second: 1, burst: 2 } };
    await ok(post(server, "/deploy", deployment(t, 4, { type: "opcua", connection, point_map, secrets: { password: "opc" }, write })));
    assert.deepEqual(sourceNode(t, 4).source, { type: "opcua", connection, point_map, private_ranges: [], platform_ranges: [], write });
    assert.deepEqual(sourceNode(t, 4).credentials, { opcua_secrets: '{"password":"opc"}' });
    await refused(post(server, "/deploy", deployment(t, 4, { type: "opcua", connection, point_map: {} })), /^A point map is required$/);
    await refused(post(server, "/deploy", deployment(t, 4, { type: "opcua", connection, point_map, write: { identity: "anonymous" } })), /^The write sign-in is not valid$/);
  });

  test("that is incomplete, or that Node-RED does not take, is an error", async () => {
    const t = tenant();
    const source = { type: "mqtt", url: "mqtts://broker.example.com:8883", topics: ["v/#"] };
    await refused(post(server, "/deploy", deployment(t, 1, source, { revision_uuid: "x" })), /^Invalid resource identifier$/);
    await refused(post(server, "/deploy", deployment(t, 1, source, { profile: null })), /^Profile required$/);
    await refused(post(server, "/deploy", deployment(t, 1, { ...source, url: "mqtt://10.0.0.1" })), /publicly reachable/);
    world.runtime(names(t).runtime).keep = true;
    await refused(post(server, "/deploy", deployment(t, 1, source)), /^Applied revision mismatch$/);
  });

  test("removing it deletes its flow, accounts, route and state files, and can be repeated", async () => {
    const t = tenant();
    const source = { type: "platform", password: PASSWORD, topics: ["plant/#"] };
    const device = "device-30000000-0000-4000-8000-000000000003";
    for (const n of [11, 12]) await ok(post(server, "/deploy", deployment(t, n, source, n === 11 ? { hardware_credentials: [{ username: device, password: PASSWORD }] } : {})));
    for (const n of [11, 12]) await ok(post(server, "/webhook", webhook(t, n)));
    const files = (n) => ["poll-", "dedup-", "observed-", "bdseq-", "births-"].map((kind) => file(t, "runtime", kind + adapterId(n) + (kind === "dedup-" ? ".log" : ".json")));
    for (const name of [...files(11), ...files(12)]) fs.writeFileSync(name, "{}");

    const body = { tenant: t, adapter_uuid: adapterId(11), usernames: [device] };
    for (let i = 0; i < 2; i++) assert.deepEqual(await ok(post(server, "/remove", body)), { removed: true });
    assert.deepEqual(flows(t).filter((n) => n.type === "tab").map((n) => n.id), ["someone-else", "adapter-" + adapterId(12)]);
    assert.deepEqual(Object.keys(broker(names(t).broker).clients).sort(), ["adapter-" + adapterId(12), "webhook-" + adapterId(12)]);
    assert.deepEqual(Object.keys(broker(names(t).broker).roles).sort(), ["adapter-" + adapterId(12), "webhook-" + adapterId(12)]);
    assert.deepEqual(Object.keys(routes().routes).filter((key) => routes().routes[key].tenant_uuid === t.uuid), [ingest(12)]);
    assert.deepEqual(files(11).filter(fs.existsSync), []);
    assert.deepEqual(files(12).filter(fs.existsSync), files(12));
    await refused(post(server, "/remove", { ...body, usernames: ["adapter-admin"] }), /^Invalid ingress identity$/);
  });
});

const ingest = (n) => "ingest".padEnd(20, "0") + String(n).padStart(4, "0");
const webhook = (t, n, change = {}) => ({
  tenant: t, adapter_uuid: adapterId(n), ingest_id: ingest(n), state: "running",
  auth: { mode: "url" }, secrets: [{ uuid: "60000000-0000-4000-8000-000000000001", value: "secret-" + n }], ...change,
});

describe("webhook routes", () => {
  test("a route is written for the receiver, with a publish-only account", async () => {
    const t = tenant();
    assert.deepEqual(await ok(post(server, "/webhook", webhook(t, 21))), { configured: true });
    assertConforms("webhook-routes.v1", routes());
    const route = routes().routes[ingest(21)];
    const topic = "iot-os/webhook/" + adapterId(21);
    const username = "webhook-" + adapterId(21);
    assert.deepEqual([route.tenant_uuid, route.state, route.topic, route.status_topic], [t.uuid, "running", topic, topic + "/status"]);
    assert.deepEqual(route.secrets, [{ uuid: "60000000-0000-4000-8000-000000000001", sha256: hashToken("secret-21"), expires_at: null }]);
    assert.deepEqual({ ...route.broker, password: "" }, { url: `mqtts://${names(t).broker}:8883`, ca: read(t, "tls", "ca.crt"), username, password: "" });
    assert.equal(broker(names(t).broker).clients[username].password, route.broker.password);
    assert.deepEqual(allows(t, username), [`publishClientReceive ${topic}/status true`, `publishClientSend ${topic} true`, `subscribeLiteral ${topic}/status true`]);
    assert.equal((fs.statSync(routesFile).mode & 0o777).toString(8), "600");
    assert.equal(world.owners.get("webhooks"), 1000);
  });

  test("a changed secret keeps the receiver's account and connection", async () => {
    const t = tenant();
    await ok(post(server, "/webhook", webhook(t, 22)));
    const { password } = routes().routes[ingest(22)].broker;
    const commands = () => broker(names(t).broker).commands.filter((c) => c.username).length;
    const before = commands();
    await ok(post(server, "/webhook", webhook(t, 22, { state: "paused", auth: { mode: "hmac", signature_header: "x-signature" }, secrets: [{ uuid: "60000000-0000-4000-8000-000000000002", value: "key" }] })));
    const route = routes().routes[ingest(22)];
    assert.equal(route.broker.password, password);
    assert.equal(commands(), before);
    assert.deepEqual([route.state, route.auth.mode, route.secrets[0].key], ["paused", "hmac", "key"]);
  });

  test("changes for several tenants at once are all kept", async () => {
    const tenants = [tenant(), tenant(), tenant()];
    await Promise.all(tenants.map(provision));
    const kept = Object.keys(routes().routes);
    // First routes, then a changed address, a new adapter and a removal together.
    await Promise.all(tenants.map((t, i) => ok(post(server, "/webhook", webhook(t, 31 + i)))));
    assert.deepEqual(Object.keys(routes().routes).sort(), [...kept, ingest(31), ingest(32), ingest(33)].sort());
    await Promise.all([
      ok(post(server, "/webhook", webhook(tenants[0], 31, { ingest_id: ingest(41) }))),
      ok(post(server, "/webhook", webhook(tenants[1], 34))),
      ok(post(server, "/webhook", webhook(tenants[2], 33, { state: "removed", auth: undefined, secrets: [] }))),
    ]);
    assert.deepEqual(Object.keys(routes().routes).sort(), [...kept, ingest(41), ingest(32), ingest(34)].sort());
    assert.equal(routes().routes[ingest(41)].tenant_uuid, tenants[0].uuid);
    assert.equal(routes().routes[ingest(34)].tenant_uuid, tenants[1].uuid);
    assert.equal(broker(names(tenants[2]).broker).clients["webhook-" + adapterId(33)].enabled, false);
  });

  test("one tenant's failed change leaves the routes as they were and does not hold up the next", async () => {
    const [mine, other] = [tenant(), tenant()];
    await Promise.all([mine, other].map(provision));
    const before = routes().routes;
    broker(names(mine).broker).refuse = (commands) => commands[0].command === "createRole";
    const [failed, done] = await Promise.all([post(server, "/webhook", webhook(mine, 51)), post(server, "/webhook", webhook(other, 52))]);
    assert.deepEqual([failed.status, failed.body.error, done.status], [422, "Tenant broker rejected provisioning", 200]);
    assert.deepEqual(Object.keys(routes().routes).sort(), [...Object.keys(before), ingest(52)].sort());
  });

  test("a damaged file is an error to try again, and is not written over", async () => {
    const t = tenant();
    await provision(t);
    const saved = fs.readFileSync(routesFile);
    fs.writeFileSync(routesFile, '{"routes":');
    await refused(post(server, "/webhook", webhook(t, 61)), /^The webhook routes cannot be read/, 503);
    assert.equal(fs.readFileSync(routesFile, "utf8"), '{"routes":');
    fs.writeFileSync(routesFile, saved);
    await ok(post(server, "/webhook", webhook(t, 61)));
  });

  test("settings that are not valid are refused before anything is made", async () => {
    const t = tenant();
    for (const [change, message] of [
      [{ ingest_id: "short" }, /^Invalid ingest identifier$/],
      [{ state: "off" }, /^Invalid webhook state$/],
      [{ auth: { mode: "none" } }, /^Invalid webhook authentication$/],
      [{ adapter_uuid: "x" }, /^Invalid resource identifier$/],
    ]) await refused(post(server, "/webhook", webhook(t, 71, change)), message);
    assert.equal(fs.existsSync(file(t)), false);
    await refused(post(server, "/webhook", webhook(t, 71, { secrets: Array(3).fill({ uuid: adapterId(1), value: "x" }) })), /^At most two active secrets$/);
    assert.equal(routes().routes[ingest(71)], undefined);
  });
});

describe("the organization's own runtime", () => {
  test("answers an OPC UA request when it holds the connection, and never sees the tenant", async () => {
    const t = tenant();
    await provision(t);
    const asked = [];
    world.runtime(names(t).runtime).opcua = (body) => (asked.push(body), { held: true, result: { nodes: [] } });
    const connection = { uuid: "50000000-0000-4000-8000-000000000002", endpoint_url: "opc.tcp://plant.example.com:4840" };
    assert.deepEqual(await ok(post(server, "/opcua/browse", { tenant: { uuid: t.uuid }, connection })), { nodes: [] });
    assert.deepEqual(asked, [{ route: "/opcua/browse", body: { connection } }]);
    await refused(post(server, "/opcua/unknown", { connection }), /^Unknown OPC UA route$/);
  });
});

describe("requests at the same time", () => {
  test("one tenant's wait for each other, another tenant's do not", async () => {
    const [mine, other] = [tenant(), tenant()];
    const order = [];
    const done = (name) => (answer) => (order.push(name), ok(answer));
    await Promise.all([mine, other].map(provision));
    // Mine starts over a slow recreation; the other tenant's is a plain restart.
    const slow = { ...mine, listen_port: 25100 };
    const calls = world.dockerCalls().length;
    await Promise.all([
      post(server, "/provision", { tenant: slow }).then(done("mine")),
      post(server, "/revoke", { tenant: slow, username: "adapter-" + adapterId(1) }).then(done("mine again")).catch(() => order.push("mine again")),
      post(server, "/provision", { tenant: other }).then(done("other")),
    ]);
    assert.ok(order.indexOf("mine") < order.indexOf("mine again"));
    const between = world.dockerCalls().slice(calls).map((call) => (call.args.join(" ").includes(mine.uuid) ? "m" : call.args.join(" ").includes(other.uuid) ? "o" : "")).join("");
    assert.match(between, /m.*o.*m/, "the other tenant's work ran beside mine");
    // Had my two requests overlapped, both would have tried to replace the broker.
    assert.equal(world.dockerCalls().slice(calls).filter((call) => call.args[0] === "rm").length, 1);
  });
});
