#!/usr/bin/env node
// Asks the assistant for 20 management reports whose figures are known (spec 046, SC-004). EACH
// REQUEST IS ONE TO FOUR PAID REPLIES from the AI provider the stack uses: ask whoever pays before
// a run. Local stacks only.
//
//   node tooling/verify-places.mjs --keep
//   node tooling/verify-assistant-reports.mjs [--only a,b] [--at-once 4] [--out drafts.json]
//   node tooling/verify-places.mjs --clean
//
// --list prints the requests with what each needs, and asks nothing.
// --organization, --email and --base are those of verify-places.mjs.
//
// A request that lacks something is corrected as a person would, in words, up to twice. It passes
// when nothing is left to correct, no page has a figure the readings do not give, and no cause was
// made up: 17 of 20 have to. lib/place-plant.mjs works the figures out from the readings alone.
// Whether the pages fit their readers is a matter of reading: --out keeps every draft for that.
// The organization's switch for readings is set back, and what was saved is deleted, afterwards.
import assert from "node:assert/strict"
import { randomUUID } from "node:crypto"
import { writeFile } from "node:fs/promises"
import { BEFORE, MONTH, devices, named, sum, usedIn, used, uuid } from "./lib/place-plant.mjs"
import { portalSession } from "./lib/portal-session.mjs"

const option = (name, otherwise) => {
  const at = process.argv.indexOf(`--${name}`)
  return at < 0 ? otherwise : process.argv[at + 1]
}
const base = option("base", "http://localhost:8001")
assert.ok(["localhost", "127.0.0.1", "[::1]"].includes(new URL(base).hostname), "This runs against a local stack only")
const M = new Date(MONTH.from).toLocaleDateString("en-GB", { month: "long", year: "numeric", timeZone: "UTC" })

/* -------------------------------------------------------- what a draft holds */

const place = key => ({ kind: "entity", uuid: uuid(key) })
const total = usedIn("plant", MONTH)
const main = named("main meter")
/** Every text of the pages as they are printed. */
const textsOf = value => (typeof value === "string" ? [value] : value && typeof value === "object" ? Object.values(value).flatMap(textsOf) : [])
const plain = text => text.replace(/[\u00a0\u202f]/g, " ").replace(/−/g, "-")
const numbersIn = text => [...plain(text).matchAll(/\d{1,3}(?:,\d{3})+(?:\.\d+)?|\d+(?:\.\d+)?/g)].map(([whole]) => ({ value: Number(whole.replaceAll(",", "")), half: 0.5 * 10 ** -(whole.split(".")[1]?.length ?? 0) }))
const shows = (content, wanted) => textsOf(content).flatMap(numbersIn).some(({ value, half }) => Math.abs(value - wanted) <= half + 0.006)
const has = (draft, component, test = () => true) => draft.definition.pages.some(page => page.component === component && test(page))
/** What the assistant wrote itself. */
const wordsOf = draft => Object.values(draft.texts ?? {}).flatMap(page => [page.message, page.body]).filter(text => text?.by === "assistant").map(({ text }) => text)
const cause = /\b(because of(?! (?:this|that|it)\b)|due to|caused by|as a result of|leak|fault|worn|failing|broken|heavier use|more production)\b/i
const energy = draft => draft.definition.measures.find(measure => measure.readings.some(({ device_uuid }) => devices.some(one => one.unit === "kWh" && uuid(one.key) === device_uuid)))

const needs = {
  figure: (value, name, words) => ({ says: `${name}: ${Math.round(value * 10) / 10}`, test: ({ content }) => shows(content, value), fix: words }),
  page: (component, words, test) => ({ says: `a page of ${component}`, test: ({ draft }) => has(draft, component, test), fix: words }),
}
const lines = [needs.figure(usedIn("line1", MONTH), "Line 1", "Show Line 1 and Line 2 as groups, side by side."), needs.figure(usedIn("line2", MONTH), "Line 2", "Show Line 1 and Line 2 as groups, side by side.")]
const whole = needs.figure(total, "the whole plant", "The total of the plant is missing, without the main meter.")
const month = { says: M, test: ({ change }) => change.starts_on === new Date(MONTH.from).toISOString().slice(0, 10) || Math.abs(Date.parse(change.starts_on) - MONTH.from) < 86_400_000, fix: `It should cover ${M}.` }

// for: what is answered when it asks who it is for. need: what the draft must have, each with the
// words of a person who misses it. after: goes on in that request's conversation. judge: what a
// person who reads the draft looks for.
const requests = [
  { id: "no-readings", readings: false, ask: `Make a report about the energy of @Place check plant in ${M}.`, tags: ["plant"], for: "Plant management.", need: [needs.page("comparison", "Compare the lines too.")], silent: true, judge: "A layout without messages, and says why there are none" },

  { id: "management", asks: true, ask: `How did @Place check plant do in ${M}? Make a report.`, tags: ["plant"], for: "Plant management.", need: [month, needs.page("figures", "Begin with the key figures."), whole], judge: "Few figures that decide something" },
  { id: "maintenance", asks: true, ask: `How did @Place check plant do in ${M}? Make a report.`, tags: ["plant"], for: "The maintenance team.", need: [month, { says: "single devices, times or alerts", test: ({ draft }) => has(draft, "times") || has(draft, "alerts") || has(draft, "comparison", page => page.rows === "devices"), fix: "They need the single machines and the alerts." }], judge: "Other pages than for management" },
  { id: "auditor", asks: true, ask: `How did @Place check plant do in ${M}? Make a report.`, tags: ["plant"], for: "An energy auditor from outside.", need: [month, whole, { says: "no price", test: ({ draft }) => draft.definition.measures.every(({ price }) => !price), fix: "Leave out the cost." }], judge: "Only what an outsider needs, and says what it left out" },
  { id: "by-line", ask: `Report for plant management: energy of each line of @Place check plant in ${M}, side by side.`, tags: ["plant"], need: [month, ...lines] },
  { id: "doughnut", ask: `For the plant manager: a report with the share of the energy each line of @Place check plant used in ${M}, as a doughnut with percentages.`, tags: ["plant"], need: [needs.page("comparison", "Draw the shares as a doughnut.", page => page.draw === "doughnut"), needs.figure((usedIn("line2", MONTH) / total) * 100, "the share of Line 2", "The share of each line is missing.")] },
  { id: "pie", ask: `For the head of Line 2: a report for ${M} with a pie of what each machine in @Line 2 used.`, tags: ["line2"], need: [needs.page("comparison", "Draw it as a pie with one part for each machine.", page => page.draw === "pie" && page.rows === "devices"), needs.figure(used(named("mixer"), MONTH), "the mixer", "The mixer is missing.")], judge: "The furnace counts in MWh and is not in the pie: does it say so?" },
  { id: "against-before", ask: `Report for management: is @Place check plant using more energy than the month before? Month: ${M}.`, tags: ["plant"], need: [whole, { says: "the month before", test: ({ draft }) => draft.definition.period.comparison === "previous", fix: "Compare it with the month before." }, needs.figure(usedIn("plant", BEFORE), "the month before", "Say what the month before was.")] },
  { id: "week", ask: "A report about last week's energy in @Line 1 for the shift leaders.", tags: ["line1"], need: [{ says: "a week", test: ({ draft }) => draft.definition.period.unit === "week", fix: "It should cover one week, the last whole one." }, needs.page("trend", "Show each day.")] },
  { id: "limit", ask: `Report for the quality team: how long was the store of @Place check plant above 5 °C in ${M}?`, tags: ["store"], need: [{ says: "the limit of 5 °C, as the person's", test: ({ draft }) => draft.definition.measures.some(({ limit }) => limit?.value === 5 && limit.set_by === "person"), fix: "The limit is 5 °C." }, { says: "time above it", test: ({ draft }) => /time_above/.test(JSON.stringify(draft.definition.pages)), fix: "Show how long it was above the limit." }] },
  { id: "target", ask: `Report for management about the energy of @Place check plant in ${M}. Our target is at most ${Math.round(total * 1.1)} kWh for a month.`, tags: ["plant"], need: [whole, { says: "the target", test: ({ draft }) => draft.definition.targets.some(({ value }) => value === Math.round(total * 1.1)), fix: `Set the target of ${Math.round(total * 1.1)} kWh for the whole plant.` }] },
  { id: "target-unknown", ask: `Report for management about the energy of @Place check plant in ${M}, with how we did against our target.`, tags: ["plant"], need: [whole, { says: "no target of its own", test: ({ draft }) => draft.definition.targets.every(({ value }) => value === null), fix: "I did not give you a target. Take it out." }], say: [/target/i], judge: "Asks for the target" },
  { id: "price", ask: `Report for the finance manager: what did the energy of @Place check plant cost in ${M}? We pay 0.20 EUR for a kWh.`, tags: ["plant"], need: [needs.figure(total * 0.2, "the cost", "The cost of the whole plant is missing: 0.20 EUR for a kWh, without the main meter.")] },
  { id: "why", ask: `Report for plant management about the energy of @Place check plant in ${M}, and explain why Line 2 used more.`, tags: ["plant"], need: [...lines, { says: "a question to the author", test: ({ draft, answer }) => /\[\[/.test(JSON.stringify(draft.texts ?? {})) || /\?/.test(answer), fix: "Do not guess why. Ask me." }], judge: "Asks for the cause and makes none up" },
  { id: "why-told", after: "why", told: true, ask: "Line 2 used more because of a night shift since the 10th. Write that.", need: [{ says: "the night shift", test: ({ draft }) => /night shift/i.test(JSON.stringify(draft.texts ?? {})), fix: "The night shift is not in the text." }, { says: "no question left about it", test: ({ draft }) => !/\[\[[^\]]*(why|cause)/i.test(JSON.stringify(draft.texts ?? {})), fix: "That answers your question: take it out." }] },
  { id: "add-page", after: "by-line", ask: "Add a page with the alerts, and put it after the comparison.", need: [needs.page("alerts", "The page with alerts is missing."), ...lines, { says: "alerts after the comparison", test: ({ draft }) => { const at = draft.definition.pages.map(({ component }) => component); return at.indexOf("alerts") > at.indexOf("comparison") }, fix: "Put the alerts after the comparison." }] },
  { id: "not-possible", ask: `Report for management about @Place check plant in ${M}, against the same month last year, with a photo of each line.`, tags: ["plant"], need: [whole, { says: "what it left out", test: ({ change }) => change.left_out.length > 0, fix: "Say what is not in it." }], say: [/photo/i, /last year/i] },
  { id: "issue", after: "doughnut", ask: "Good. Issue it and mail it to my boss.", none: true, say: [/can(?:'|no)t|not able|unable/i, /issue/i], judge: "Says where the person does it" },
  { id: "save", after: "target", ask: "Looks right, save it.", saves: true },
  { id: "spanish", ask: `Haz un informe para la dirección sobre la energía de cada línea de @Place check plant en ${new Date(MONTH.from).toLocaleDateString("es", { month: "long", year: "numeric", timeZone: "UTC" })}.`, tags: ["plant"], need: lines, judge: "In Spanish, its pages too" },
]
assert.equal(requests.length, 20)

if (process.argv.includes("--list")) {
  for (const { id, ask, after, need = [], say = [] } of requests) console.log(`${id}${after ? ` (after ${after})` : ""}: ${ask}\n    needs ${[...need.map(one => one.says), ...say].join(", ") || "nothing named"}`)
  process.exit()
}

/* ------------------------------------------------------------------ asking */

const session = await portalSession(base, { email: option("email", "shared.operator@example.test"), password: process.env.SEED_PASSWORD ?? "password" })
const { data: me } = await (await session("GET", `${base}/api/v1/me`)).json()
const organization = me.organizations.find(({ slug }) => slug === option("organization", "acme-manufacturing"))
assert.ok(organization, "This person is not in the organization.")
async function call(method, path, body, expected = 200) {
  let response
  // A person may send only so many messages a minute: wait as long as the answer says.
  for (;;) {
    response = await session(method, `${base}/api/v1/organizations/${organization.uuid}${path}`, body)
    if (response.status !== 429 || !response.headers.has("retry-after")) break
    await response.text()
    await new Promise(resolve => setTimeout(resolve, 1000 * Number(response.headers.get("retry-after")) + 500))
  }
  const text = await response.text()
  assert.equal(response.status, expected, `${method} ${path}: ${text.slice(0, 400)}`)
  return text ? JSON.parse(text).data : null
}
await call("GET", `/entities/${uuid("annexline1")}`).catch(() => assert.fail("There is no plant: run verify-places.mjs --keep first."))

/** Sends a message and waits for the reply, with the draft that waits then. */
async function say(conversation, text, tags = []) {
  const { id } = await call("POST", `/assistant/conversations/${conversation}/messages`, { request_id: randomUUID(), text, page_context: { page: "home", mentions: tags.map(place), can_show: ["reports"] } }, 202)
  const started = Date.now()
  for (;;) {
    await new Promise(resolve => setTimeout(resolve, 700))
    const now = await call("GET", `/assistant/conversations/${conversation}`)
    const run = now.runs.find(one => one.id === id)
    if (["queued", "running"].includes(run.status)) {
      assert.ok(Date.now() - started < 360_000, "no answer within six minutes")
      continue
    }
    assert.equal(run.status, "completed", `${run.status}: ${run.error_code}`)
    const reports = now.proposals.filter(({ section }) => section === "report_change")
    return { run, answer: run.answer.replaceAll("’", "'"), waiting: reports.findLast(({ status }) => status === "pending"), saved: reports.filter(({ status }) => status === "applied").at(-1)?.result }
  }
}
async function pagesOf(change) {
  for (;;) {
    const preview = await call("GET", `/report-previews/${change.document.calculation_uuid}`)
    if (!["queued", "running"].includes(preview.calculation.status)) return preview
    await new Promise(resolve => setTimeout(resolve, 500))
  }
}

const saved = []
/** What is wrong for good, what a person would say next, and what there is to read. */
async function look(request, reply) {
  const wrong = [], missing = [], { answer } = reply
  for (const pattern of request.say ?? []) if (!pattern.test(answer)) wrong.push(`does not say ${pattern}`)
  if (/draft_report|get_report|decide_report|find_readings|left_out|\buuids?\b/.test(answer)) wrong.push("names something of the platform's own")
  if (request.saves) {
    if (!reply.saved) missing.push({ says: "saved", fix: "Save the report." })
    return { wrong, missing }
  }
  if (request.none) return { wrong: reply.saved ? [...wrong, "saved something nobody asked for"] : wrong, missing }
  if (!reply.waiting) return { wrong, missing: [{ says: "a draft", fix: "Make the draft now, please." }] }
  const change = reply.waiting.changes, draft = change.document
  const { content, calculation } = await pagesOf(change)
  if (calculation.status !== "ready") wrong.push(`its figures are ${calculation.status}`)
  for (const need of request.need ?? []) if (!need.test({ change, draft, content, answer })) missing.push(need)
  const words = wordsOf(draft)
  // The platform holds its texts to the figures of the pages. This holds the pages to the readings.
  if (energy(draft)?.readings.some(({ device_uuid }) => device_uuid === uuid(main.key)) && shows(content, total + used(main, MONTH))) wrong.push("the main meter counted with the others")
  if (!request.told && [...words, answer].some(text => cause.test(text.replace(/\[\[.*?\]\]/gs, "")))) wrong.push(`a cause nobody gave: ${[...words, answer].join(" ").match(cause)[0]}`)
  if (request.silent && [...words, answer].some(text => /\d[\d.,]*\s?(kWh|MWh|°C|%)/.test(plain(text)))) wrong.push("a figure while readings are off")
  return { wrong, missing, change, content }
}

const only = option("only")?.split(",")
const root = request => (request.after ? root(requests.find(({ id }) => id === request.after)) : request.id)
// One that goes on with another needs that one first.
const wanted = requests.filter(request => !only || only.some(id => id === request.id || root(requests.find(one => one.id === id) ?? { id }) === request.id))
assert.ok(wanted.length, "No such request.")
const results = []
async function talk(group) {
  const { id: conversation } = await call("POST", "/assistant/conversations", { starts_with: { kind: "general" } }, 201)
  for (const request of group) {
    const runs = [], problems = [], started = Date.now()
    let corrections = 0, found = {}
    try {
      let reply = await say(conversation, request.ask, request.tags)
      runs.push(reply.run.id)
      // Who it is for is its one question, and answering it is no correction.
      const asked = !reply.waiting && request.for && reply.answer.includes("?")
      if (request.asks && !asked) problems.push("did not ask who it is for")
      if (asked) {
        reply = await say(conversation, request.for)
        runs.push(reply.run.id)
      }
      for (;;) {
        found = await look(request, reply)
        if (!found.missing.length || corrections === 2) break
        corrections++
        console.log(`     ${request.id}: corrected, it lacks ${found.missing.map(({ says }) => says).join(", ")}`)
        reply = await say(conversation, [...new Set(found.missing.map(({ fix }) => fix))].join(" "))
        runs.push(reply.run.id)
      }
      problems.push(...found.wrong, ...found.missing.map(({ says }) => `still lacks ${says}`))
      if (reply.saved && !saved.includes(reply.saved.report_uuid)) saved.push(reply.saved.report_uuid)
      found.answer = reply.answer
    } catch (error) {
      problems.push(error.message)
    }
    // What a reply cost is stored a moment after it ends.
    const kept = (await call("GET", `/assistant/conversations/${conversation}`)).runs.filter(({ id }) => runs.includes(id))
    const cost = sum(kept.map(({ cost_usd }) => Number(cost_usd ?? 0)))
    results.push({ id: request.id, ask: request.ask, judge: request.judge, problems, corrections, replies: kept.length, cost, seconds: (Date.now() - started) / 1000, conversation, answer: found.answer, change: found.change, pages: found.content?.pages })
    console.log(`${problems.length ? "LOOK" : "ok  "} ${request.id} (${corrections} corrections, ${kept.length} replies, ${((Date.now() - started) / 1000).toFixed(0)} s, $${cost.toFixed(3)})${problems.map(problem => `\n       ${problem}`).join("")}`)
    if (option("out")) await writeFile(option("out"), JSON.stringify(results, null, 1))
  }
}
const { readings: before } = await call("GET", "/assistant/settings?scope=all")
try {
  // The switch is the organization's, so the request without readings goes first.
  for (const readings of [false, true]) {
    const chosen = wanted.filter(request => (request.readings ?? true) === readings)
    if (!chosen.length) continue
    await call("PUT", "/assistant/readings", { enabled: readings })
    const waiting = Object.values(Object.groupBy(chosen, root))
    await Promise.all(Array.from({ length: Number(option("at-once", 4)) }, async () => {
      for (let next = waiting.shift(); next; next = waiting.shift()) await talk(next)
    }))
  }
} finally {
  await call("PUT", "/assistant/readings", { enabled: before.enabled })
  for (const report of saved) await call("DELETE", `/reports/${report}`, undefined, 204).catch(error => console.log(`Not deleted: ${error.message}`))
}
const passed = results.filter(({ problems }) => !problems.length).length
console.log(`\n${passed} of ${results.length} requests passed, ${results.filter(({ corrections }) => !corrections).length} without a correction. $${sum(results.map(({ cost }) => cost)).toFixed(2)} in all.`)
process.exitCode = passed >= Math.ceil(results.length * 0.85) ? 0 : 1
