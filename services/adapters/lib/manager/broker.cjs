// The accounts of a tenant's broker, through its Dynamic Security plugin, and the check
// of a vendor's broker.
const mqtt = require("mqtt");
const { brokerUrl, secureLookup } = require("../broker.cjs");
const { allowPrivate, ensure } = require("./settings.cjs");

// Topics under this prefix belong to the platform (webhook hand-off, ADR-022).
const RESERVED = "iot-os/";

// `tolerated` names broker errors that mean the change is already in place, such as
// deleting a client that is already gone.
function control(url, ca, password, commands, tolerated = []) {
  return new Promise((resolve, reject) => {
    const client = mqtt.connect(url, {
      username: "adapter-admin",
      password,
      ca,
      rejectUnauthorized: true,
      reconnectPeriod: 0,
      connectTimeout: 8000,
      protocolVersion: 5,
    });
    const timer = setTimeout(
      () => finish(Error("Tenant broker provisioning timed out")),
      15000,
    );
    let done = false;
    function finish(error) {
      if (done) return;
      done = true;
      clearTimeout(timer);
      client.end(true);
      error ? reject(error) : resolve();
    }
    client.on("error", () =>
      finish(Error("Tenant broker provisioning failed")),
    );
    client.on("connect", () =>
      client.subscribe(
        "$CONTROL/dynamic-security/v1/response",
        { qos: 1 },
        (error) => {
          if (error) return finish(Error("Broker administration unavailable"));
          client.publish(
            "$CONTROL/dynamic-security/v1",
            JSON.stringify({ commands }),
            { qos: 1 },
          );
        },
      ),
    );
    client.on("message", (_, payload) => {
      try {
        const response = JSON.parse(payload.toString());
        for (const item of response.responses || []) {
          if (
            item.error &&
            !["Client already exists", "Role already exists", ...tolerated].includes(
              item.error,
            )
          )
            return finish(Error("Tenant broker rejected provisioning"));
        }
        finish();
      } catch {
        finish(Error("Invalid broker administration response"));
      }
    });
  });
}

function topics(values) {
  ensure(
    Array.isArray(values) && values.length > 0 && values.length <= 32,
    "Choose 1 to 32 topic filters",
  );
  for (const topic of values)
    ensure(
      typeof topic === "string" &&
        topic.length <= 255 &&
        !topic.startsWith("$") &&
        !topic.startsWith("spBv1.0/") &&
        !topic.startsWith(RESERVED) &&
        !/\0/.test(topic) &&
        topic !== "#" &&
        !topic.startsWith("+") &&
        !topic.includes("#/") &&
        (!topic.includes("#") || topic.endsWith("/#")),
      "Invalid or reserved MQTT topic",
    );
  return values;
}

function clientCommands(username, password, acls) {
  ensure(password && password.length >= 32, "Invalid ingress credential");
  return [
    { command: "createRole", rolename: username },
    { command: "createClient", username },
    { command: "disableClient", username },
    { command: "modifyRole", rolename: username, acls },
    {
      command: "modifyClient",
      username,
      password,
      roles: [{ rolename: username, priority: 0 }],
      groups: [],
    },
    { command: "enableClient", username },
  ];
}

async function connectionTest(source) {
  const url = brokerUrl(
    source.url,
    process.env.IOT_ADAPTER_ALLOW_PRIVATE_BROKERS === "true",
  );
  topics(source.topics);
  return new Promise((resolve, reject) => {
    const client = mqtt.connect(url, {
      username: source.username,
      password: source.password,
      ca: source.ca_certificate || undefined,
      rejectUnauthorized: true,
      lookup:
        process.env.IOT_ADAPTER_ALLOW_PRIVATE_BROKERS === "true"
          ? undefined
          : secureLookup,
      reconnectPeriod: 0,
      connectTimeout: 8000,
    });
    let complete = false;
    const timer = setTimeout(
      () => finish(Error("Could not connect to the vendor broker")),
      10000,
    );
    function finish(error) {
      if (complete) return;
      complete = true;
      clearTimeout(timer);
      client.end(true);
      error ? reject(error) : resolve({ connected: true });
    }
    client.on("connect", () =>
      client.subscribe(source.topics, { qos: 1 }, (error, granted) =>
        finish(
          error || granted?.some((g) => g.qos === 128)
            ? Error("Broker rejected the topic subscription")
            : null,
        ),
      ),
    );
    client.on("error", () =>
      finish(Error("Broker authentication or TLS validation failed")),
    );
  });
}

module.exports = { RESERVED, clientCommands, connectionTest, control, topics };
