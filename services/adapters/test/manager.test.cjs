const { test } = require("node:test");
const assert = require("node:assert/strict");
const http = require("node:http");

const TOKEN = "manager-token-".padEnd(40, "x");
process.env.IOT_ADAPTER_MANAGER_TOKEN = TOKEN;
const { server } = require("../manager.cjs");

// Sends a body in the given pieces, each one read by the manager before the next goes.
function send(port, path, pieces) {
  return new Promise((resolve, reject) => {
    const req = http.request({ host: "127.0.0.1", port, path, method: "POST", headers: { authorization: "Bearer " + TOKEN } }, (res) => {
      let text = "";
      res.setEncoding("utf8");
      res.on("data", (d) => (text += d));
      res.on("end", () => resolve({ status: res.statusCode, body: JSON.parse(text) }));
    });
    req.on("error", reject);
    req.setNoDelay(true);
    const next = (i) => {
      if (i === pieces.length - 1) return req.end(pieces[i]);
      req.write(pieces[i]);
      setTimeout(next, 50, i + 1);
    };
    next(0);
  });
}

test("a character split between two chunks of a request arrives whole", async (t) => {
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => server.close());
  const body = Buffer.from(
    JSON.stringify({
      code: "function decode(input) { return { sourceDeviceId: input.payload.serial, metrics: [{ name: 'temperature', value: 1 }] }; }",
      profile: { parameters: [{ key: "temperature", data_type: "number", uuid: "p1" }] },
      fixtures: [{ payload: { serial: "Kühlraum °C" } }],
    }),
  );
  // Both cuts fall inside a two-byte character.
  const first = body.indexOf("ü") + 1;
  const second = body.indexOf("°") + 1;
  const answer = await send(server.address().port, "/test", [body.subarray(0, first), body.subarray(first, second), body.subarray(second)]);
  assert.equal(answer.status, 200);
  assert.equal(answer.body.results[0].output?.sourceDeviceId, "Kühlraum °C", JSON.stringify(answer.body));
});

test("a request over 8 MiB is refused", async (t) => {
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  t.after(() => server.close());
  const answer = await send(server.address().port, "/test", [Buffer.alloc(8 * 1024 * 1024 + 1, 32)]);
  assert.equal(answer.status, 422);
  assert.equal(answer.body.error, "Request too large");
});
