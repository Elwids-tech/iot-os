const { test } = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const zlib = require("node:zlib");
const poll = require("../lib/poll.cjs");
const nodes = require("./fake-red.cjs");

const base = {
  type: "poll",
  request: { method: "GET", url: "https://api.example.com/accounts/A1/streams/history", query: [{ name: "start", value: "{cursor}" }, { name: "end", value: "{now}" }] },
  credentials: { placement: "header", name: "x-api-key" },
  time_format: "iso",
  interval_seconds: 300,
  page: { size: 2, size_param: "limit", more: "full_page", max_pages: 20 },
  records: "/data",
  cursor: { kind: "timestamp", pointer: "/maxDate" },
};

function server(handler) {
  return new Promise((resolve) => {
    const s = http.createServer(handler);
    s.listen(0, "127.0.0.1", () => resolve({ s, url: `http://127.0.0.1:${s.address().port}` }));
  });
}
const local = (url, extra = {}) => ({ ...base, ...extra, request: { ...base.request, url, ...(extra.request || {}) } });

test("settings refuse placeholders in the URL, unknown placeholders, credential headers and private literals", () => {
  assert.doesNotThrow(() => poll.validateSettings(base));
  const cases = [
    { request: { ...base.request, url: "https://api.example.com/{cursor}" } },
    { request: { ...base.request, query: [{ name: "start", value: "{secret}" }] } },
    { request: { ...base.request, headers: [{ name: "Authorization", value: "Bearer x" }] } },
    { request: { ...base.request, url: "https://10.0.0.5/history" } },
    { request: { ...base.request, url: "https://user:pass@api.example.com/history" } },
    { request: { ...base.request, url: "http://api.example.com/history" } },
    { cursor: { kind: "window" }, page: { size: 10, more: "full_page" } },
    { credentials: { placement: "header" } },
  ];
  for (const change of cases) assert.throws(() => poll.validateSettings({ ...base, ...change }));
  assert.doesNotThrow(() => poll.validateSettings({ ...base, request: { ...base.request, url: "http://10.0.0.5/history" } }, { allowPrivate: true }));
});

test("credentials go only where the settings place them, and placeholders are filled", () => {
  const values = poll.cursorValues(base, "2026-10-27T09:00:00.000Z", Date.parse("2026-10-27T10:00:00Z"));
  const header = poll.buildRequest(base, { api_key: "k-123456" }, values);
  assert.equal(header.headers["x-api-key"], "k-123456");
  assert.equal(header.url.searchParams.get("start"), "2026-10-27T09:00:00.000Z");
  assert.equal(header.url.searchParams.get("end"), "2026-10-27T10:00:00.000Z");
  assert.equal(header.url.searchParams.get("limit"), "2");
  const query = poll.buildRequest({ ...base, credentials: { placement: "query", name: "apiKey" } }, { api_key: "k-123456" }, values);
  assert.equal(query.url.searchParams.get("apiKey"), "k-123456");
  assert.deepEqual(query.credentialParams, ["apiKey"]);
  const basic = poll.buildRequest({ ...base, credentials: { placement: "basic" } }, { username: "u", password: "p" }, values);
  assert.equal(basic.headers.authorization, "Basic " + Buffer.from("u:p").toString("base64"));
  const epoch = poll.cursorValues({ ...base, time_format: "epoch_ms", cursor: { kind: "window", lag_seconds: 60 } }, "1000", 120000);
  assert.deepEqual([epoch.window_start, epoch.window_end, epoch.now], ["1000", "60000", "120000"]);
});

test("a page is split into records and the cursor comes from the response", async () => {
  const { s, url } = await server((req, res) => {
    assert.equal(req.headers["x-api-key"], "k-123456");
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ data: [{ id: 1 }, { id: 2 }], maxDate: "2026-10-27T09:15:00.000Z" }));
  });
  const page = await poll.fetchPage(local(url + "/history"), { api_key: "k-123456" }, "2026-10-27T09:00:00.000Z", { allowPrivate: true });
  s.close();
  assert.equal(page.outcome, "ok");
  assert.equal(page.records.length, 2);
  assert.equal(page.nextCursor, "2026-10-27T09:15:00.000Z");
  assert.equal(page.more, true);
  const result = poll.fetchResult(page, { api_key: "k-123456" });
  assert.equal(result.record_count, 2);
  assert.equal(result.next_cursor, "2026-10-27T09:15:00.000Z");
});

test("answers are classified: retry with Retry-After, stop on rejected credentials, stop on unusable bodies", async () => {
  const answers = [
    [429, { "retry-after": "120" }, "{}"],
    [503, {}, "{}"],
    [401, {}, "{}"],
    [200, {}, "<html>"],
    [200, {}, JSON.stringify({ items: [] })],
  ];
  const { s, url } = await server((req, res) => {
    const [status, headers, body] = answers.shift();
    res.writeHead(status, headers);
    res.end(body);
  });
  const settings = local(url + "/history");
  const results = [];
  for (let i = 0; i < 5; i++) results.push(await poll.fetchPage(settings, {}, null, { allowPrivate: true }));
  s.close();
  assert.deepEqual(results.map((r) => r.outcome), ["retry", "retry", "stop", "stop", "stop"]);
  assert.equal(results[0].retryAfter, 120);
  assert.equal(results[2].error, "Credentials rejected");
  assert.equal(results[3].error, "The response is not JSON");
  assert.equal(results[4].error, "No records at the configured location");
});

// A vendor or its load balancer that closes the connection early leaves half an answer. The
// next attempt can get all of it, so it must not stop polling until a person acts.
test("an answer cut short is fetched again, and one that arrived whole but unreadable stops", { timeout: 10000 }, async (t) => {
  const page = JSON.stringify({ data: [{ id: 1 }], maxDate: "2026-10-27T09:15:00.000Z" });
  const packed = zlib.gzipSync(page);
  const { s, url } = await server((req, res) => {
    const kind = req.url.split("?")[0].slice(1);
    const gzip = kind.startsWith("gzip") ? { "content-encoding": "gzip" } : {};
    if (kind === "gzip-corrupt") return res.writeHead(200, gzip).end("not compressed at all");
    // Written by hand: the declared length, half of the body, then an ordinary close.
    const length = kind === "gzip-no-length" ? "" : "content-length: 1000\r\n";
    const encoding = kind.startsWith("gzip") ? "content-encoding: gzip\r\n" : "";
    res.socket.write(`HTTP/1.1 200 OK\r\nconnection: close\r\n${length}${encoding}\r\n`);
    res.socket.end(kind.startsWith("gzip") ? packed.subarray(0, 30) : page.slice(0, 30));
  });
  t.after(() => {
    s.closeAllConnections();
    s.close();
  });
  const started = Date.now();
  const answers = [];
  for (const kind of ["plain", "gzip", "gzip-no-length", "gzip-corrupt"]) {
    const { outcome, error, nextCursor } = await poll.fetchPage(local(`${url}/${kind}`), { api_key: "k-123456" }, "c", { allowPrivate: true });
    answers.push([kind, outcome, error, nextCursor]);
  }
  const cut = "The vendor API's answer was cut short";
  assert.deepEqual(answers, [
    ["plain", "retry", cut, undefined],
    ["gzip", "retry", cut, undefined],
    ["gzip-no-length", "retry", cut, undefined],
    ["gzip-corrupt", "stop", "The vendor API sent an unreadable response", undefined],
  ]);
  assert.ok(Date.now() - started < 5000, "a cut answer is not waited for until the deadline");
});

// A long answer is read in parts, and unpacking can fail before the last one is here.
test("a long answer stops when it cannot be unpacked and is fetched again when it was cut", { timeout: 10000 }, async (t) => {
  // Numbers that do not repeat, so the compressed body is long as well.
  const page = JSON.stringify({ data: Array.from({ length: 4000 }, (_, i) => ({ id: i, note: require("node:crypto").createHash("sha512").update(String(i)).digest("hex") })), maxDate: "c1" });
  const packed = zlib.gzipSync(page);
  assert.ok(page.length > 500_000 && packed.length > 200_000);
  const { s, url } = await server(async (req, res) => {
    const [kind, framing] = req.url.split("?")[0].slice(1).split("-");
    const body = kind === "mislabelled" ? Buffer.from(page) : packed;
    const declared = { sized: `content-length: ${body.length}\r\n`, chunked: "transfer-encoding: chunked\r\n", closed: "" }[framing];
    const { socket } = res;
    socket.on("error", () => {}); // the poller hangs up on an answer it gave up on
    socket.write(`HTTP/1.1 200 OK\r\nconnection: close\r\ncontent-encoding: gzip\r\n${declared}\r\n`);
    // Half of a cut answer is all that comes.
    const sent = kind === "cut" ? body.subarray(0, body.length / 2) : body;
    for (let at = 0; at < sent.length && !socket.destroyed; at += 50_000) {
      const part = sent.subarray(at, at + 50_000);
      socket.write(framing === "chunked" ? Buffer.concat([Buffer.from(part.length.toString(16) + "\r\n"), part, Buffer.from("\r\n")]) : part);
      await new Promise((resolve) => setTimeout(resolve, 2));
    }
    socket.end(framing === "chunked" && kind !== "cut" ? "0\r\n\r\n" : undefined);
  });
  t.after(() => {
    s.closeAllConnections();
    s.close();
  });
  const outcomes = {};
  for (const kind of ["whole", "mislabelled", "cut"])
    for (const framing of ["sized", "chunked", "closed"])
      outcomes[`${kind}-${framing}`] = (await poll.fetchPage(local(`${url}/${kind}-${framing}`), {}, "c", { allowPrivate: true })).outcome;
  assert.deepEqual(outcomes, {
    "whole-sized": "ok", "whole-chunked": "ok", "whole-closed": "ok",
    "mislabelled-sized": "stop", "mislabelled-chunked": "stop", "mislabelled-closed": "stop",
    "cut-sized": "retry", "cut-chunked": "retry", "cut-closed": "retry",
  });
});

test("an oversized or compressed-bomb response fails the page without moving the cursor", async () => {
  const bomb = zlib.gzipSync(Buffer.alloc(20 * 1024 * 1024, 32));
  const { s, url } = await server((req, res) => {
    res.writeHead(200, { "content-encoding": "gzip" });
    res.end(bomb);
  });
  const page = await poll.fetchPage(local(url + "/history"), {}, "c", { allowPrivate: true });
  s.close();
  assert.equal(page.outcome, "stop");
  assert.match(page.error, /Response too large/);
  assert.equal(page.nextCursor, undefined);
});

test("redirects are re-checked and credentials stay with the original host", async () => {
  assert.throws(() => poll.redirectUrl("https://169.254.169.254/latest", new URL("https://api.example.com/"), false), /publicly reachable/);
  assert.throws(() => poll.redirectUrl("http://api.example.com/", new URL("https://api.example.com/"), false), /HTTPS/);
  const second = await server((req, res) => {
    res.end(JSON.stringify({ seen: req.headers["x-api-key"] ?? null, data: [] }));
  });
  const first = await server((req, res) => {
    res.writeHead(302, { location: second.url + "/elsewhere" });
    res.end();
  });
  const page = await poll.fetchPage(local(first.url + "/history"), { api_key: "k-123456" }, null, { allowPrivate: true });
  first.s.close();
  second.s.close();
  assert.equal(page.json.seen, null);
});

test("names that resolve to private addresses are refused before connecting", async () => {
  const request = poll.buildRequest(base, {}, poll.cursorValues(base, null, Date.now()));
  request.url = new URL("https://localhost/history");
  await assert.rejects(poll.safeRequest(request), /publicly reachable/);
  // A lookup that changes its answer cannot redirect the connection: the address it
  // returned is the one that is checked and connected.
  let calls = 0;
  const rebinding = (host, options, callback) => {
    calls++;
    require("../lib/broker.cjs").secureLookup("localhost", options, callback);
  };
  await assert.rejects(poll.safeRequest(request, { lookup: rebinding }), /publicly reachable/);
  assert.equal(calls, 1);
});

test("token cursors page until the token disappears; window cursors resume from the window end", async () => {
  const pages = [{ items: [1, 2], next: "t2" }, { items: [3], next: null }];
  const { s, url } = await server((req, res) => res.end(JSON.stringify(pages.shift())));
  const settings = local(url + "/events", { records: "/items", cursor: { kind: "token", pointer: "/next" }, page: { more: "token" } });
  const one = await poll.fetchPage(settings, {}, null, { allowPrivate: true });
  const two = await poll.fetchPage(settings, {}, one.nextCursor, { allowPrivate: true });
  s.close();
  assert.deepEqual([one.nextCursor, one.more, two.nextCursor, two.more], ["t2", true, "t2", false]);
  const window = poll.cursorValues({ ...base, cursor: { kind: "window", lag_seconds: 0 } }, "2026-10-27T09:00:00.000Z", Date.parse("2026-10-27T09:05:00Z"));
  assert.equal(window.window_start, "2026-10-27T09:00:00.000Z");
  assert.equal(window.window_end, "2026-10-27T09:05:00.000Z");
});

test("Fetch now results never show credentials", () => {
  const result = poll.fetchResult(
    { status: 200, durationMs: 5, headers: { "x-echo": "k-123456", "set-cookie": "s" }, body: Buffer.from('{"key":"k-123456","data":[{"k":"k-123456"}]}'), records: [{ k: "k-123456" }] },
    { api_key: "k-123456" },
  );
  assert.equal(JSON.stringify(result).includes("k-123456"), false);
  assert.equal(result.headers["set-cookie"], undefined);
});

test("Fetch now shows the records whatever a credential looks like", () => {
  const shown = (record, secrets) => poll.fetchResult({ status: 200, records: [record] }, secrets).records[0];
  // A credential of digits, or a word JSON uses, is no reason for the answer to break.
  assert.deepEqual(shown({ id: 4711, count: 12, open: true, note: "pin 4711", "4711": 1 }, { password: "4711" }), { id: "[redacted]", count: 12, open: true, note: "pin [redacted]", "[redacted]": 1 });
  assert.deepEqual(shown({ open: true, items: [null, "x"] }, { password: "null", username: "true" }), { open: "[redacted]", items: ["[redacted]", "x"] });
  // One that JSON writes with an escape is still found, and one repeated as it was sent.
  const secrets = { username: "plant", password: "p&ss word" };
  const page = { status: 200, body: Buffer.from(JSON.stringify({ url: "/history?key=p%26ss+word", authorization: "Basic " + Buffer.from("plant:p&ss word").toString("base64") })) };
  assert.equal(poll.fetchResult(page, secrets).excerpt, '{"url":"/history?key=[redacted]","authorization":"Basic [redacted]"}');
  assert.deepEqual(shown({ echo: 'is pa"ss\\word' }, { password: 'pa"ss\\word' }), { echo: "is [redacted]" });
  // An address may write a space as %20, and PHP escapes slashes and accents in JSON.
  const excerpt = (body, password) => poll.fetchResult({ status: 200, body: Buffer.from(body) }, { password }).excerpt;
  assert.equal(excerpt("/history?key=p%26ss%20word", "p&ss word"), "/history?key=[redacted]");
  assert.equal(excerpt('{"key":"ab\\/cd\\/efgh=="}', "ab/cd/efgh=="), '{"key":"[redacted]"}');
  assert.equal(excerpt('{"key":"caf\\u00e9\\/1"}', "café/1"), '{"key":"[redacted]"}');
  assert.equal(excerpt("a.c+(x)$ abc", "a.c+(x)$"), "[redacted] abc", "a credential is not read as a pattern");
});

// The manager answers Fetch now in the one process every tenant shares.
test("Fetch now works out how a credential may look once, however long the answer", (t) => {
  const Original = globalThis.URLSearchParams;
  let made = 0;
  globalThis.URLSearchParams = class extends Original {
    constructor(...given) {
      super(...given);
      made++;
    }
  };
  t.after(() => (globalThis.URLSearchParams = Original));
  const record = { values: Array.from({ length: 5000 }, (_, index) => index) };
  poll.fetchResult({ status: 200, records: [record] }, { api_key: "k-123456", password: "p&ss word" });
  assert.equal(made, 2);
});

test("JSON body templates are not mistaken for placeholders", () => {
  const post = { ...base, request: { ...base.request, method: "POST", body: '{"limit": 100, "since": "{cursor}"}' } };
  assert.doesNotThrow(() => poll.validateSettings(post));
  const request = poll.buildRequest(post, {}, poll.cursorValues(post, "c1", Date.now()));
  assert.deepEqual(JSON.parse(request.body.toString()), { limit: 100, since: "c1" });
  assert.throws(() => poll.validateSettings({ ...post, request: { ...post.request, body: '{"key": "{password}"}' } }), /Unknown placeholder/);
});

// The socket's timeout counts idle time only, so a server that keeps sending would hold
// the connection and its buffer long after the run gave up.
test("a response that keeps dripping is cut off at the deadline", { timeout: 5000 }, async (t) => {
  let closed;
  const connectionClosed = new Promise((resolve) => (closed = resolve));
  const { s, url } = await server((req, res) => {
    res.writeHead(200);
    const drip = setInterval(() => res.write(" "), 20);
    res.on("close", () => {
      clearInterval(drip);
      closed(true);
    });
  });
  t.after(() => {
    s.closeAllConnections();
    s.close();
  });
  const request = poll.buildRequest(local(url + "/history"), {}, {}, { allowPrivate: true });
  await assert.rejects(poll.safeRequest(request, { allowPrivate: true, limits: { ...poll.LIMITS, timeoutMs: 200 } }), /did not answer in time/);
  const open = new Promise((resolve) => setTimeout(resolve, 1000, false).unref());
  assert.equal(await Promise.race([connectionClosed, open]), true, "the connection is still open");
});

test("a redirect answer whose body never ends does not stay open", { timeout: 5000 }, async (t) => {
  let closed;
  const connectionClosed = new Promise((resolve) => (closed = resolve));
  const { s, url } = await server((req, res) => {
    if (!req.url.startsWith("/history")) return res.end("{}");
    res.writeHead(302, { location: "/elsewhere" });
    const drip = setInterval(() => res.write(" "), 20);
    res.on("close", () => {
      clearInterval(drip);
      closed(true);
    });
  });
  t.after(() => {
    s.closeAllConnections();
    s.close();
  });
  const request = poll.buildRequest(local(url + "/history"), {}, {}, { allowPrivate: true });
  assert.equal((await poll.safeRequest(request, { allowPrivate: true })).status, 200);
  const open = new Promise((resolve) => setTimeout(resolve, 1000, false).unref());
  assert.equal(await Promise.race([connectionClosed, open]), true, "the connection is still open");
});

// A deployed source with what an earlier revision left in its cursor file: the cursor of
// the first request it sends, and the file then.
async function resumed(stored, { kind = "timestamp", time_format = "iso", cursor = {} } = {}) {
  const ADAPTER = "30000000-0000-4000-8000-000000000081";
  const environment = { IOT_ADAPTER_DATA_DIR: fs.mkdtempSync(path.join(os.tmpdir(), "poll-")), IOT_ADAPTER_ALLOW_PRIVATE_BROKERS: "true" };
  const saved = Object.fromEntries(Object.keys(environment).map((name) => [name, process.env[name]]));
  Object.assign(process.env, environment);
  const file = path.join(environment.IOT_ADAPTER_DATA_DIR, `poll-${ADAPTER}.json`);
  if (stored) fs.writeFileSync(file, JSON.stringify(stored));
  let asked;
  const first = new Promise((resolve) => (asked = resolve));
  const { s, url } = await server((req, res) => {
    asked({ sent: new URL(req.url, "http://vendor.test").searchParams.get("start"), state: JSON.parse(fs.readFileSync(file, "utf8")) });
    res.writeHead(503).end();
  });
  const source = new (nodes()["iot-adapter-source"])({
    adapter_uuid: ADAPTER,
    revision_uuid: "30000000-0000-4000-8000-000000000082",
    source: { ...local(url + "/history", { page: undefined, cursor: { kind, pointer: "/next" } }), interval_seconds: 0.05, time_format },
    cursor: { generation: 1, start_at: null, fallback: null, ...cursor },
  });
  try {
    return await first;
  } finally {
    source.handlers.close();
    s.closeAllConnections();
    s.close();
    fs.rmSync(environment.IOT_ADAPTER_DATA_DIR, { recursive: true, force: true });
    for (const [name, value] of Object.entries(saved)) value === undefined ? delete process.env[name] : (process.env[name] = value);
  }
}
const daysAgo = (days) => new Date(Date.now() - days * 86400000).toISOString();

test("a source whose cursor changed kind starts again, never with a cursor of the other kind", async () => {
  const fetched = daysAgo(1);
  const chosen = daysAgo(10);
  const time = { generation: 1, cursor: fetched, kind: "timestamp", committed_at: fetched, run_id: "r" };
  // The platform's own copy of the last cursor is of the old kind too.
  const token = await resumed(time, { kind: "token", cursor: { start_at: chosen, fallback: fetched } });
  assert.equal(token.sent, "");
  assert.deepEqual(token.state, { generation: 1, cursor: null, kind: "token", committed_at: null, run_id: null, aside: { timestamp: time } });
  const page = { ...time, cursor: "eyJwYWdlIjo3fQ", kind: "token" };
  assert.equal((await resumed(page, { cursor: { start_at: chosen, fallback: page.cursor } })).sent, chosen);
  assert.equal((await resumed(page, { kind: "window", time_format: "epoch_ms", cursor: { start_at: chosen } })).state.cursor, String(Date.parse(chosen)));
  // A start chosen long ago is not fetched from again: 30 days, as far back as one may be chosen.
  const old = Date.parse((await resumed(page, { cursor: { start_at: daysAgo(400) } })).sent);
  assert.ok(Math.abs(old - Date.parse(daysAgo(30))) < 60000);
});

test("a source rolled back to the kind of cursor it had goes on where it was", async () => {
  const page = { generation: 1, cursor: "eyJwYWdlIjo3fQ", kind: "token", committed_at: daysAgo(1), run_id: "r" };
  const chosen = { start_at: daysAgo(10), fallback: page.cursor };
  // Two wrong revisions, which the vendor refuses, and one of them started twice.
  let wrong = await resumed(page, { cursor: chosen });
  wrong = await resumed(wrong.state, { cursor: chosen });
  wrong = await resumed(wrong.state, { kind: "window", cursor: chosen });
  assert.equal(wrong.sent.includes(page.cursor), false);
  const back = await resumed(wrong.state, { kind: "token", cursor: chosen });
  assert.equal(back.sent, page.cursor);
  const { aside: _, ...state } = back.state;
  assert.deepEqual(state, page);
  // A reset between them means what it says.
  assert.equal((await resumed(wrong.state, { kind: "token", cursor: { ...chosen, generation: 2 } })).sent, "");
  const reset = await resumed(wrong.state, { cursor: { ...chosen, generation: 2 } });
  assert.equal((await resumed(reset.state, { kind: "token", cursor: { ...chosen, generation: 2 } })).sent, "");
});

test("a source of the same kind keeps its cursor when it is redeployed or restarted", async () => {
  const stored = { generation: 1, cursor: "eyJwYWdlIjo3fQ", kind: "token", committed_at: daysAgo(1), run_id: "r" };
  assert.deepEqual(await resumed(stored, { kind: "token", cursor: { start_at: daysAgo(10), fallback: "older" } }), { sent: stored.cursor, state: stored });
  // A file that names no kind is not one of another kind.
  const { kind: _, ...unnamed } = stored;
  assert.equal((await resumed(unnamed, { kind: "token" })).sent, stored.cursor);
  // A lost file is stood in for by the platform's copy.
  assert.equal((await resumed(null, { kind: "token", cursor: { start_at: daysAgo(10), fallback: "last" } })).sent, "last");
});

test("a reset token source starts again though a run reported its old cursor meanwhile", async () => {
  const stored = { generation: 1, cursor: "eyJwYWdlIjo3fQ", kind: "token", committed_at: daysAgo(1), run_id: "r" };
  assert.equal((await resumed(stored, { kind: "token", cursor: { generation: 2, start_at: daysAgo(2), fallback: stored.cursor } })).sent, "");
});

test("a time the platform wrote follows a changed time format, and a vendor's stays as it came", async () => {
  const at = "2026-10-27T09:00:00.000Z";
  const stored = { generation: 1, cursor: at, kind: "window", committed_at: at, run_id: "r" };
  const seconds = String(Date.parse(at) / 1000);
  assert.equal((await resumed(stored, { kind: "window", time_format: "epoch_s" })).state.cursor, seconds);
  assert.equal((await resumed({ ...stored, cursor: seconds }, { kind: "window", time_format: "epoch_ms" })).state.cursor, seconds + "000");
  assert.equal((await resumed({ ...stored, cursor: seconds + "000" }, { kind: "window" })).state.cursor, at);
  // The start of a source whose first request the vendor refused for its format.
  assert.equal((await resumed({ ...stored, kind: "timestamp", committed_at: null, run_id: null }, { time_format: "epoch_s" })).sent, seconds);
  assert.equal((await resumed({ ...stored, kind: "timestamp", cursor: "2026-10-27 09:00" }, { time_format: "epoch_s" })).sent, "2026-10-27 09:00");
});
