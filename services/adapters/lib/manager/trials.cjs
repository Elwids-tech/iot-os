// What is tried before a deployment: a decoder on its fixtures, and one fetch of a poll.
const { decode, inputFromMessage, validateResults } = require("../decoder.cjs");
const poll = require("../poll.cjs");
const { allowPrivate, ensure } = require("./settings.cjs");

let testsRunning = 0;
let fetchesRunning = 0;

async function decoderTest(body) {
  ensure(testsRunning < 4, "Decoder test capacity reached");
  testsRunning++;
  try {
    ensure(
      Array.isArray(body.fixtures) &&
        body.fixtures.length > 0 &&
        body.fixtures.length <= 10,
      "Provide 1 to 10 test fixtures",
    );
    const results = [];
    for (const fixture of body.fixtures) {
      try {
        const payload = fixture.payload_base64
          ? Buffer.from(fixture.payload_base64, "base64")
          : fixture.payload;
        const source = ["webhook", "poll"].includes(fixture.source) ? fixture.source : "mqtt";
        const input = inputFromMessage(payload, fixture.topic ?? (source === "mqtt" ? "sample" : ""), {
          source,
          receivedAt: fixture.received_at,
          qos: source === "webhook" ? 1 : 0,
          ...(source === "webhook" && fixture.http ? { http: fixture.http } : {}),
          ...(source === "poll" && fixture.poll ? { poll: fixture.poll } : {}),
        });
        const { results: outputs, failures } = validateResults(
          await decode(body.code, input),
          body.profile,
        );
        ensure(!failures.length, failures[0]?.error);
        const output = outputs[0];
        const expected = fixture.expected;
        ensure(
          !expected ||
            (Array.isArray(expected) &&
              expected.length === output.metrics.length &&
              expected.every((e) =>
                output.metrics.some(
                  (m) => m.name === e.name && Object.is(m.value, e.value),
                ),
              )),
          "Output does not match expected metrics",
        );
        results.push({ passed: !fixture.expect_error, output, ...(outputs.length > 1 ? { outputs } : {}) });
      } catch (error) {
        results.push({
          passed: !!fixture.expect_error,
          error: String(error.message).slice(0, 300),
        });
      }
    }
    return {
      valid:
        results.every((r) => r.passed) &&
        results.some((r) => r.output && r.passed),
      results,
    };
  } finally {
    testsRunning--;
  }
}

async function pollTest(body) {
  ensure(fetchesRunning < 4, "Fetch now capacity reached; try again shortly");
  fetchesRunning++;
  try {
    const { api_key, token, username, password, ca_certificate, ...settings } = body.source || {};
    const secrets = { api_key, token, username, password, ca_certificate };
    poll.validateSettings(settings, { allowPrivate: allowPrivate() });
    const page = await poll.fetchPage(settings, secrets, body.cursor ?? null, { allowPrivate: allowPrivate() });
    return poll.fetchResult(page, secrets);
  } finally {
    fetchesRunning--;
  }
}

module.exports = { decoderTest, pollTest };
