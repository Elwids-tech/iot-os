// The manager's settings, and what each of its parts checks and names things by.
const crypto = require("node:crypto");

const uuid = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/i;
const stateRoot = process.env.IOT_ADAPTER_STATE_DIR || "/state";
const hostStateRoot = process.env.IOT_ADAPTER_HOST_STATE_DIR || stateRoot;
const network = process.env.IOT_ADAPTER_DOCKER_NETWORK;
const runtimeImage =
  process.env.IOT_ADAPTER_RUNTIME_IMAGE || "iot-device-adapter-runtime:local";
const brokerImage =
  process.env.IOT_ADAPTER_BROKER_IMAGE ||
  "eclipse-mosquitto:2.0.22@sha256:199ea8ef2e35ec2b1b37e59cfd1dbae538ed4dfa4a2251a121a52215a6248a21";
const token = process.env.IOT_ADAPTER_MANAGER_TOKEN;
const project = process.env.IOT_ADAPTER_PROJECT || "development";
const scope = crypto
  .createHash("sha256")
  .update(project)
  .digest("hex")
  .slice(0, 8);
const allowPrivate = () => process.env.IOT_ADAPTER_ALLOW_PRIVATE_BROKERS === "true";

function ensure(condition, message) {
  if (!condition) throw Error(message);
}

function id(value) {
  ensure(uuid.test(value || ""), "Invalid resource identifier");
  return value;
}

function prefix(tenant) {
  return "adapter-" + scope + "-" + id(tenant.uuid);
}

module.exports = { uuid, stateRoot, hostStateRoot, network, runtimeImage, brokerImage, token, project, allowPrivate, ensure, id, prefix };
