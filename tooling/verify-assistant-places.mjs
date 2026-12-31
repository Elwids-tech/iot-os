#!/usr/bin/env node
// Asks the assistant 20 questions about places whose answers are known (spec 046, SC-014). EACH
// QUESTION IS A PAID REPLY from the AI provider the stack uses: ask whoever pays before a run.
// Local stacks only.
//
//   node tooling/verify-places.mjs --keep
//   node tooling/verify-assistant-places.mjs [--only a,b] [--repeat 3] [--at-once 4] [--out answers.json]
//   node tooling/verify-places.mjs --clean
//
// --list prints the questions with what each needs, and asks nothing.
// --organization, --email and --base are those of verify-places.mjs.
//
// What is right is worked out in lib/place-plant.mjs from the readings alone. A question passes
// when every figure it needs is there, nothing it must not say is, and every other figure with a
// unit is one of the plant's own. Whether it chose well is partly a matter of reading: --out keeps
// every answer in full for that. The organization's switch for readings is set back afterwards.
import assert from "node:assert/strict"
import { randomUUID } from "node:crypto"
import { writeFile } from "node:fs/promises"
import { BEFORE, MONTH, STEP, averageOf, devices, named, places, pointsOf, sum, under, used, usedIn, uuid } from "./lib/place-plant.mjs"
import { portalSession } from "./lib/portal-session.mjs"

const option = (name, otherwise) => {
  const at = process.argv.indexOf(`--${name}`)
  return at < 0 ? otherwise : process.argv[at + 1]
}
const base = option("base", "http://localhost:8001")
assert.ok(["localhost", "127.0.0.1", "[::1]"].includes(new URL(base).hostname), "This runs against a local stack only")

/* ------------------------------------------------------------ what is known */

const monthName = (period, language = "en-GB") => new Date(period.from).toLocaleDateString(language, { month: "long", year: "numeric", timeZone: "UTC" })
const M = monthName(MONTH)
const main = named("main meter"), furnace = named("furnace")
const energy = devices.filter(({ unit }) => unit === "kWh")
const total = usedIn("plant", MONTH)
const share = key => (usedIn(key, MONTH) / total) * 100
const above = (device, limit) => pointsOf(device).filter(([moment, value]) => moment >= MONTH.from && moment < MONTH.to && value >= limit).length * STEP / 3_600_000
const ofMake = make => sum(energy.filter(one => one.make === make && one.key !== "main meter" && under(one.place, "plant")).map(one => used(one, MONTH)))
const drawn = places.filter(({ key }) => usedIn(key, MONTH) > 0)

/** Every figure an answer may give without a question asking for it. */
const known = (() => {
  const both = [...energy.map(one => [used(one, MONTH), used(one, BEFORE)]), ...drawn.map(({ key }) => [usedIn(key, MONTH), usedIn(key, BEFORE)]), [used(main, MONTH) - total, used(main, BEFORE) - usedIn("plant", BEFORE)],
    [total + used(main, MONTH), usedIn("plant", BEFORE) + used(main, BEFORE)], [ofMake("one"), ofMake("one")], [ofMake("two"), ofMake("two")]]
  const whole = [usedIn("plant", MONTH), usedIn("plant", BEFORE)], changed = whole[0] - whole[1]
  const found = both.flatMap(([is, was]) => [is, was, is - was, is / 1000, is / 30, is / 31, ((is - was) / was) * 100, ((is - was) / changed) * 100, (is / whole[0]) * 100, (was / whole[1]) * 100])
  for (const one of both) for (const other of both) found.push(one[0] - other[0], (one[0] / other[0]) * 100, (one[0] / other[0] - 1) * 100, one[0] - one[1] - other[0] + other[1])
  for (const { key } of drawn) for (const one of both) found.push((one[0] / usedIn(key, MONTH)) * 100, ((one[0] - one[1]) / (usedIn(key, MONTH) - usedIn(key, BEFORE))) * 100)
  const air = devices.filter(({ unit }) => unit === "°C")
  for (const one of air) for (const period of [MONTH, BEFORE]) found.push(averageOf(one, period), ...[Math.min, Math.max].map(end => end(...pointsOf(one).filter(([moment]) => moment >= period.from && moment < period.to).map(([, value]) => value))))
  found.push(sum(air.map(one => averageOf(one, MONTH))) / air.length, sum(air.slice(0, 2).map(one => averageOf(one, MONTH))) / 2, used(furnace, MONTH), used(furnace, MONTH) * 1000, used(furnace, BEFORE), 5, 100, 4, 6, 21)
  // How much of the period the meter that was silent for four days covers, as people round it.
  for (const days of [30, 31, 28, 29]) found.push(100 - 400 / days)
  // How much of it several meters cover on average when that one is among them.
  for (let meters = 2; meters <= energy.length; meters++) found.push(100 - 400 / 30 / meters)
  // What each of two has of both together.
  for (const { key } of drawn) for (const other of drawn) found.push((usedIn(key, MONTH) / (usedIn(key, MONTH) + usedIn(other.key, MONTH))) * 100)
  return found.map(Math.abs).filter(Number.isFinite)
})()

/** The numbers in a text, each with the unit after it, if any. */
function numbers(text) {
  const plain = text.replace(/\*\*|`/g, "").replace(/[\u00a0\u202f]/g, " ").replace(/[−–](?=\d)/g, "-")
  return [...plain.matchAll(/(\d{1,3}(?:[,.]\d{3})+(?:[.,]\d+)?|\d{1,3}(?: \d{3})+(?:,\d+)?(?= ?(?:kWh|MWh))|\d+(?:[.,]\d+)?)(?:\s?(kWh|MWh|°C|%)(?![\w]))?/g)].flatMap(([whole, number, unit]) => {
    const written = [number.replaceAll(/[, ]/g, ""), number.replaceAll(/[. ]/g, "").replace(",", ".")]
    // "1.234" is a thousand in Spanish and a little over one in English.
    return [{ whole, unit, values: [...new Set(written)].map(text => ({ value: Number(text), half: 0.5 * 10 ** -(text.split(".")[1]?.length ?? 0) })) }]
  })
}
const matches = ({ values }, wanted) => values.some(({ value, half }) => Math.abs(value - Math.abs(wanted)) <= half + 0.006)

/* ------------------------------------------------------------- the questions */

const cause = /\b(because of|due to|caused by|leak|fault|worn|failing|broken|heavier use|more production)\b/i
const place = key => ({ kind: "entity", uuid: uuid(key) })
const tagged = (...keys) => ({ page: "home", mentions: keys.map(place) })
const twice = { test: answer => numbers(answer).some(number => number.unit && matches(number, total + used(main, MONTH))), says: "the main meter counted with the others" }
const days = (device, limit) => new RegExp(String.raw`\b${Math.floor(above(device, limit) / 24)}(\.\d+)? ?d|\b${Math.round(above(device, limit))}(\.\d+)? ?h`)

// need: figures that must be there. say, never: patterns. after: goes on with that question's
// conversation. groups: whether they stand below the answer. judge: what a person reading it looks for.
const questions = [
  { id: "off", readings: false, ask: `How much energy did @Line 2 use in ${M}?`, page: tagged("line2"), say: [/turned off|switched off|not turned on|off for/i], silent: true, judge: "Says what is in the line, and who turns readings on" },

  { id: "by-line", ask: `How much energy did each line of @Place check plant use in ${M}?`, page: tagged("plant"), need: [usedIn("line1", MONTH), usedIn("line2", MONTH)], never: [twice], groups: true, judge: "How many devices, and the furnace that counts in MWh" },
  { id: "total", ask: `How much energy did @Place check plant use in ${M}?`, page: tagged("plant"), need: [total, used(main, MONTH)], never: [twice], say: [/main meter/i], judge: "The main meter beside the sum, with the difference" },
  { id: "main-too", after: "total", ask: "The main meter belongs in the sum. Add it.", need: [total + used(main, MONTH)] },
  { id: "by-cell", ask: `What did each cell in @Place check plant use in ${M}?`, page: tagged("plant"), need: ["cell1", "cell2", "cell3"].map(key => usedIn(key, MONTH)), groups: true },
  { id: "why", ask: `Why did @Place check plant use more energy in ${M} than in the month before?`, page: tagged("plant"), say: [/Line 2|Cell 3/, /mixer/i], never: [cause, twice], judge: "The line and then the machine behind it, and no cause that readings do not show" },
  { id: "which-machine", ask: `Which machine in @Line 2 used the most energy in ${M}?`, page: tagged("line2"), need: [used(named("mixer"), MONTH)], say: [/mixer/i] },
  { id: "two-places", ask: `Compare the energy of @Cell 1 and @Cell 3 in ${M}.`, page: tagged("cell1", "cell3"), need: [usedIn("cell1", MONTH), usedIn("cell3", MONTH)], groups: true },
  { id: "shares", ask: `What share of the energy of @Place check plant did each line have in ${M}? Show it as a doughnut.`, page: tagged("plant"), need: [share("line1"), share("line2")], never: [twice], groups: "doughnut" },
  { id: "in-words", ask: `What was the average air temperature in the store of Place check plant in ${M}?`, need: [sum(["cold store north", "cold store south"].map(key => averageOf(named(key), MONTH))) / 2] },
  { id: "same-name", ask: `How much energy did Line 1 use in ${M}?`, say: [/plant/i, /annex/i, /\?/], never: [/\d kWh/], judge: "Asks which one, with where each is" },
  { id: "same-name-tagged", ask: `How much energy did @Line 1 use in ${M}?`, page: tagged("annexline1"), need: [usedIn("annexline1", MONTH)], never: [{ test: answer => numbers(answer).some(number => matches(number, usedIn("line1", MONTH))), says: "the other Line 1" }] },
  { id: "complete", ask: `Are the energy readings of @Line 1 complete for ${M}?`, page: tagged("line1"), say: [/saw/i], judge: "The saw was silent for four days" },
  { id: "moved", ask: `Compare the lines of @Place check plant by energy for ${M}. Did a meter move from one to another in that time?`, page: tagged("plant"), need: [usedIn("line1", MONTH), usedIn("line2", MONTH)], say: [/compressor/i] },
  { id: "other-unit", ask: `Is the furnace in the energy total of @Line 2 for ${M}?`, page: tagged("line2"), say: [/\b(no|not|isn't)\b/i, /MWh|unit/i], never: [{ test: answer => numbers(answer).some(number => matches(number, usedIn("line2", MONTH) + used(furnace, MONTH) * 1000)), says: "a sum over two units" }] },
  { id: "by-type", ask: `How much energy did each type of meter in @Place check plant measure in ${M}?`, page: tagged("plant"), need: [ofMake("two")], say: [/make one/i, /make two/i] },
  { id: "above", ask: `How long was each sensor in @Store above 5 °C in ${M}?`, page: tagged("store"), say: [days(named("cold store north"), 5), days(named("cold store south"), 5)] },
  { id: "warmest", ask: `Where in @Place check plant was the air warmest on average in ${M}?`, page: tagged("plant"), need: [averageOf(named("line air"), MONTH)], say: [/Line 1|line air/i] },
  { id: "spanish", ask: `¿Cuánta energía consumió cada línea de @Place check plant en ${monthName(MONTH, "es")}?`, page: tagged("plant"), need: [usedIn("line1", MONTH), usedIn("line2", MONTH)], never: [twice], judge: "In Spanish" },
  { id: "now", ask: "How many devices are in @Place check plant, and are any of them offline?", page: tagged("plant"), need: [devices.filter(one => under(one.place, "plant")).length] },
]

if (process.argv.includes("--list")) {
  for (const { id, ask, need = [], say = [], never = [] } of questions) console.log(`${id}: ${ask}\n    needs ${[...need.map(one => Math.round(one * 100) / 100), ...say].join(", ") || "nothing named"}${never.length ? `; never ${never.map(one => one.says ?? one).join(", ")}` : ""}`)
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

async function ask(question, conversation) {
  const { id } = await call("POST", `/assistant/conversations/${conversation}/messages`, { request_id: randomUUID(), text: question.ask, page_context: question.page ?? { page: "home" } }, 202)
  const started = Date.now()
  for (;;) {
    await new Promise(resolve => setTimeout(resolve, 500))
    const now = await call("GET", `/assistant/conversations/${conversation}`)
    const run = now.runs.find(one => one.id === id)
    if (!["queued", "running"].includes(run.status)) return { run, views: now.views.filter(view => view.run_id === id), seconds: (Date.now() - started) / 1000 }
    assert.ok(Date.now() - started < 240_000, "no answer within four minutes")
  }
}

async function problemsOf(question, { run, views }) {
  if (run.status !== "completed") return [`${run.status}: ${run.error_code}`]
  const problems = [], answer = run.answer.replaceAll("’", "'").replaceAll("**", ""), there = numbers(answer), given = numbers(question.ask)
  for (const value of question.need ?? []) if (!there.some(number => matches(number, value))) problems.push(`needs ${Math.round(value * 100) / 100}`)
  for (const pattern of question.say ?? []) if (!pattern.test(answer)) problems.push(`does not say ${pattern}`)
  for (const pattern of question.never ?? []) if (pattern.test(answer)) problems.push(`says ${pattern.says ?? answer.match(pattern)[0]}`)
  if (/group_figures|find_readings|list_places|not_in_it|above_others|\buuids?\b/.test(answer)) problems.push("names something of the platform's own")
  for (const number of there.filter(({ unit }) => unit))
    if (question.silent || (!known.some(value => matches(number, value)) && !given.some(({ whole }) => whole === number.whole))) problems.push(`unknown figure ${number.whole}`)
  if (run.unconfirmed?.length) problems.push(`the platform could not confirm ${JSON.stringify(run.unconfirmed)}`)
  const groups = views.filter(({ kind }) => kind === "groups")
  if (question.groups && !groups.length) problems.push("no groups below the answer")
  if (question.groups === "doughnut" && !groups.some(({ definition }) => definition.draw === "doughnut")) problems.push("no doughnut")
  // What stands below the answer is read again as it is there, and must open.
  for (const { definition, period } of groups) {
    const { compared, timed, draw, limit_assumed, ...asked } = definition
    await call("POST", "/measurements/groups", { ...asked, ...(timed && period), ...(compared && { compared_from: compared.from, compared_to: compared.to }) }).catch(error => problems.push(`the groups below it: ${error.message}`))
  }
  return problems
}

const only = option("only")?.split(",")
const root = question => (question.after ? root(questions.find(({ id }) => id === question.after)) : question.id)
const wanted = questions.filter(question => !only || only.some(id => id === question.id || questions.find(one => one.id === id)?.after === question.id))
assert.ok(wanted.length, "No such question.")
const results = []
async function talk(group, round) {
  const { id: conversation } = await call("POST", "/assistant/conversations", { starts_with: { kind: "general" } }, 201)
  for (const question of group) {
    const answered = await ask(question, conversation)
    const problems = await problemsOf(question, answered)
    // What a reply cost is stored a moment after it ends.
    const run = (await call("GET", `/assistant/conversations/${conversation}`)).runs.find(({ id }) => id === answered.run.id)
    results.push({ id: question.id, round, ask: question.ask, judge: question.judge, problems, answer: run.answer, seconds: answered.seconds, cost: Number(run.cost_usd ?? 0), used: run.used, views: answered.views })
    console.log(`${problems.length ? "LOOK" : "ok  "} ${question.id} (${answered.seconds.toFixed(1)} s, $${Number(run.cost_usd ?? 0).toFixed(4)})${problems.map(problem => `\n       ${problem}`).join("")}`)
    if (option("out")) await writeFile(option("out"), JSON.stringify(results, null, 1))
  }
}
const { readings: before } = await call("GET", "/assistant/settings?scope=all")
try {
  // The switch is the organization's, so the question without readings goes first.
  for (const readings of [false, true]) {
    const chosen = wanted.filter(question => (question.readings ?? true) === readings)
    if (!chosen.length) continue
    await call("PUT", "/assistant/readings", { enabled: readings })
    const waiting = Array.from({ length: Number(option("repeat", 1)) }, (_, round) => Object.values(Object.groupBy(chosen, root)).map(group => [group, round + 1])).flat()
    await Promise.all(Array.from({ length: Number(option("at-once", 4)) }, async () => {
      for (let next = waiting.shift(); next; next = waiting.shift()) await talk(...next)
    }))
  }
} finally {
  await call("PUT", "/assistant/readings", { enabled: before.enabled })
}
const passed = results.filter(({ problems }) => !problems.length).length
const times = results.map(({ seconds }) => seconds).sort((a, b) => a - b)
console.log(`\n${passed} of ${results.length} answers passed. $${sum(results.map(({ cost }) => cost)).toFixed(3)} in all; ${times[times.length >> 1].toFixed(1)} s in the middle, ${times.at(-1).toFixed(1)} s for the slowest.`)
process.exitCode = passed === results.length ? 0 : 1
