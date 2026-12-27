// A tenant's broker and runtime: its state directory, certificates and containers.
// Every step can be repeated, so a request that failed halfway is completed by the next.
const crypto = require("node:crypto");
const fs = require("node:fs/promises");
const path = require("node:path");
const { clientCommands, control, topics } = require("./broker.cjs");
const { issueCertificates } = require("./certificates.cjs");
const { docker, ensureContainer } = require("./containers.cjs");
const { exists, replaceFile } = require("./files.cjs");
const { brokerImage, ensure, hostStateRoot, id, network, prefix, runtimeImage, stateRoot } = require("./settings.cjs");

async function tenantState(tenant) {
  id(tenant.uuid);
  ensure(
    Number.isInteger(tenant.listen_port) &&
      tenant.listen_port >= 1024 &&
      tenant.listen_port <= 65535,
    "Invalid tenant port",
  );
  const dir = path.join(stateRoot, tenant.uuid);
  await fs.mkdir(dir, { recursive: true, mode: 0o700 });
  const file = path.join(dir, "manager.json");
  if (await exists(file))
    return { dir, ...JSON.parse(await fs.readFile(file, "utf8")) };
  const data = {
    adminToken: crypto.randomBytes(32).toString("hex"),
    credentialSecret: crypto.randomBytes(32).toString("hex"),
  };
  await replaceFile(file, JSON.stringify(data));
  return { dir, ...data };
}

async function provisionTenant(tenant) {
  const state = await tenantState(tenant);
  const name = prefix(tenant);
  ensure(network, "Runtime Docker network is required");
  const publicHost = process.env.IOT_ADAPTER_PUBLIC_HOST || "localhost";
  await issueCertificates(state.dir, tenant, name, publicHost);
  const hostDir = path.join(hostStateRoot, tenant.uuid);
  await fs.mkdir(path.join(state.dir, "broker"), {
    recursive: true,
    mode: 0o750,
  });
  await docker(
    [
      "run",
      "--rm",
      "--network",
      "none",
      "-v",
      hostDir + "/broker:/data",
      "--env",
      "BOOTSTRAP_PASSWORD",
      brokerImage,
      "sh",
      "-c",
      'if [ ! -s /data/dynamic-security.json ]; then mosquitto_ctrl dynsec init /data/dynamic-security.json adapter-admin "$BOOTSTRAP_PASSWORD"; fi; chown -R 1883:1883 /data',
    ],
    { BOOTSTRAP_PASSWORD: tenant.ingress_admin_password },
  );
  // Persistent sessions hold webhook deliveries while the runtime restarts; the
  // receiver bounds that backlog below these limits (ADR-022).
  const brokerConfig = `listener 8883\nallow_anonymous false\ncertfile /certs/server.crt\nkeyfile /certs/server.key\nplugin /usr/lib/mosquitto_dynamic_security.so\nplugin_opt_config_file /mosquitto/data/dynamic-security.json\npersistence true\npersistence_location /mosquitto/data/\nautosave_interval 30\nmessage_size_limit 1048576\nmax_queued_messages 2000\nmax_queued_bytes 67108864\nmax_inflight_messages 20\n`;
  await fs.writeFile(path.join(state.dir, "mosquitto.conf"), brokerConfig);
  await ensureContainer(name + "-mqtt", [
    "--network",
    network,
    "--memory",
    "256m",
    "--cpus",
    "0.5",
    "--security-opt",
    "no-new-privileges",
    "-p",
    `${process.env.IOT_ADAPTER_BIND_ADDRESS || "127.0.0.1"}:${tenant.listen_port}:8883`,
    "-v",
    hostDir + "/broker:/mosquitto/data",
    "-v",
    hostDir + "/tls:/certs:ro",
    "-v",
    hostDir + "/mosquitto.conf:/mosquitto/config/mosquitto.conf:ro",
    brokerImage,
  ], undefined, brokerConfig);
  const ca = await fs.readFile(path.join(state.dir, "tls", "ca.crt"), "utf8");
  const url = `mqtts://${name}-mqtt:8883`;
  let ready = false;
  for (let attempt = 0; attempt < 15; attempt++) {
    try {
      await control(url, ca, tenant.ingress_admin_password, [
        {
          command: "setDefaultACLAccess",
          acls: [
            { acltype: "publishClientSend", allow: false },
            { acltype: "publishClientReceive", allow: false },
            { acltype: "subscribe", allow: false },
            { acltype: "unsubscribe", allow: true },
          ],
        },
      ]);
      ready = true;
      break;
    } catch {
      await new Promise((r) => setTimeout(r, 1000));
    }
  }
  ensure(ready, "Tenant broker did not become ready");
  await fs.mkdir(path.join(state.dir, "runtime"), {
    recursive: true,
    mode: 0o700,
  });
  await fs.chown(path.join(state.dir, "runtime"), 1000, 1000);
  await ensureContainer(
    name + "-runtime",
    [
      "--network",
      network,
      "--memory",
      "512m",
      "--cpus",
      "1",
      "--security-opt",
      "no-new-privileges",
      "--cap-drop",
      "ALL",
      "-v",
      hostDir + "/runtime:/data",
      "-e",
      "IOT_NODE_RED_ADMIN_TOKEN",
      "-e",
      "IOT_NODE_RED_CREDENTIAL_SECRET",
      "-e",
      `IOT_ADAPTER_ALLOW_PRIVATE_BROKERS=${process.env.IOT_ADAPTER_ALLOW_PRIVATE_BROKERS || "false"}`,
      "-e",
      `IOT_ADAPTER_POLL_REQUESTS_PER_MINUTE=${Number(process.env.IOT_ADAPTER_POLL_REQUESTS_PER_MINUTE) || 60}`,
      runtimeImage,
    ],
    {
      IOT_NODE_RED_ADMIN_TOKEN: state.adminToken,
      IOT_NODE_RED_CREDENTIAL_SECRET: state.credentialSecret,
    },
  );
  // Starting an existing container preserves its original administrator key and encryption key.
  return {
    state,
    name,
    ca,
    url,
    broker_url: `mqtts://${publicHost}:${tenant.listen_port}`,
  };
}

async function provisionClient(
  tenant,
  username,
  password,
  filters,
  subscriber,
  context,
) {
  const ctx = context || await provisionTenant(tenant);
  ensure(
    /^(adapter|device)-[a-f0-9-]{36}$/.test(username) && password.length >= 32,
    "Invalid ingress credential",
  );
  const acls = topics(filters).flatMap((topic) =>
    subscriber
      ? [
          { acltype: "subscribeLiteral", topic, allow: true, priority: 0 },
          { acltype: "publishClientReceive", topic, allow: true, priority: 0 },
        ]
      : [{ acltype: "publishClientSend", topic, allow: true, priority: 0 }],
  );
  await control(ctx.url, ctx.ca, tenant.ingress_admin_password, clientCommands(username, password, acls));
  return ctx;
}

module.exports = { provisionTenant, provisionClient };
