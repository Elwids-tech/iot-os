#!/usr/bin/env node
// Asks the assistant a fixed set of questions about simulated machines whose answers are known
// (spec 045, SC-002 and SC-004). EACH QUESTION IS A PAID REPLY from the AI provider the stack
// uses: ask whoever pays before a run. Local stacks only.
//
//   (cd apps/api-go && GOWORK=off go run ./tests/cmd/sdk-fixture --machines --wait 1h)
//   node tooling/verify-assistant-answers.mjs [--only a,b] [--repeat 3] [--at-once 3] [--out answers.json]
//   touch /tmp/iot-sdk-release
//
// What is right is worked out here from the machines' points, never from the platform. A
// question passes when every figure it needs is there, nothing it must not say is, and every
// other figure with a unit is one of the machines' own. Whether the conclusion is right is
// partly a matter of reading: --out keeps every answer in full for that.
import assert from 'node:assert/strict'
import { readFile, writeFile } from 'node:fs/promises'
import { randomUUID } from 'node:crypto'
import { portalSession } from './lib/portal-session.mjs'

const option = (name, otherwise) => {
  const at = process.argv.indexOf('--' + name)
  return at < 0 ? otherwise : process.argv[at + 1]
}
const only = option('only')?.split(',')
const repeat = Number(option('repeat', 1))
// Not 127.0.0.1: the portal's browser tests take that port over while they run.
const api = process.env.IOT_API_URL ?? 'http://[::1]:8001'
assert.ok(['127.0.0.1', 'localhost', '[::1]'].includes(new URL(api).hostname), 'This runs against a local stack only')
const fixture = JSON.parse(await readFile('/tmp/iot-sdk-fixture.json', 'utf8'))
assert.ok(fixture.machines, 'Start sdk-fixture with --machines')
const session = await portalSession(api, fixture.admin)
const call = async (method, path, body, expected = 200) => {
  let response
  // A person may send only so many messages a minute: wait as long as the answer says.
  for (;;) {
    response = await session(method, `${api}/api/v1/organizations/${fixture.organization}${path}`, body)
    // The day's spending allowance answers 429 too, and waiting does not end that.
    if (response.status !== 429 || !response.headers.has('retry-after')) break
    await response.text()
    await new Promise((resolve) => setTimeout(resolve, 1000 * Number(response.headers.get('retry-after')) + 500))
  }
  const text = await response.text()
  assert.equal(response.status, expected, `${method} ${path}: ${text.slice(0, 400)}`)
  return text ? JSON.parse(text).data : null
}

/* ------------------------------------------------------------ what is known */

const DAY = 86400000
const HOUR = 3600000
const today = Date.parse(fixture.machines.today)
const step = fixture.machines.step_seconds * 1000
const device = (code) => fixture.machines.devices.find((one) => one.code === code)
const reading = (code, key) => device(code).readings.find((one) => one.key === key)
const points = (code, key, from = 0, to = Infinity) =>
  reading(code, key).points.map(({ at, value }) => ({ at: Date.parse(at), value })).filter(({ at }) => at >= from && at < to)
const mean = (values) => values.reduce((sum, value) => sum + value, 0) / values.length
const average = (code, key, from, to) => mean(points(code, key, from, to).map(({ value }) => value))
const highest = (code, key, from, to) => Math.max(...points(code, key, from, to).map(({ value }) => value))
const lowest = (code, key, from, to) => Math.min(...points(code, key, from, to).map(({ value }) => value))
const last = (code, key) => points(code, key).at(-1).value
// What a counter counted from one moment to another: both are on the step.
const used = (code, key, from, to) => {
  const all = points(code, key)
  const at = (moment) => all.find((point) => point.at === moment)?.value ?? all.at(-1).value
  return at(to) - at(from)
}
// The sum of what is counted inside a period, where nothing came before its first reading.
const counted = (code, key, from, to) => {
  const all = points(code, key, from, to)
  return all.at(-1).value - all[0].value
}
// A counter's total since it was fitted, which is never what was used in a period.
const totals = (...codes) => ({ test: (answer) => numbers(answer).some(({ value }) => codes.some(([code, key]) => value > 100 && Math.abs(value - last(code, key)) < 1)), says: 'a total as what was used' })
// A percentage is of the lower side when something is higher, and of the higher one when lower.
const percent = (a, b) => {
  const [low, high] = [a, b].sort((x, y) => x - y)
  const parts = [[/(\d+(?:\.\d+)?) ?% (?:higher|more|greater|above)/gi, 100 * (high - low) / low], [/(\d+(?:\.\d+)?) ?% (?:lower|less|fewer|below)/gi, 100 * (high - low) / high]]
  return { test: (answer) => parts.some(([pattern, right]) => [...answer.matchAll(pattern)].some(([, number]) => Math.abs(number - right) > 0.6)), says: 'a percentage the wrong way round' }
}
const weekFrom = today - 7 * DAY
const beforeFrom = today - 14 * DAY
const yesterday = today - DAY
const day = (at) => new Date(at).toLocaleDateString('en-GB', { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' })
const week = `from ${day(weekFrom)} 00:00 UTC to ${day(today)} 00:00 UTC`

/* The figures an answer may give without this script asking about them: each stored value,
   and the sums anyone could check for each day, each week and both. */
function facts() {
  const found = []
  for (const code of ['press-1', 'press-2']) found.push(counted(code, 'energy', beforeFrom, weekFrom), counted(code, 'energy', beforeFrom, weekFrom) / 7, used(code, 'energy', weekFrom, today) - counted(code, 'energy', beforeFrom, weekFrom))
  const windows = [[weekFrom, today], [beforeFrom, weekFrom], [beforeFrom, today], [weekFrom, Date.now()], [today, Date.now()]]
  for (let from = beforeFrom; from < today; from += DAY) windows.push([from, from + DAY])
  const compared = {}
  for (const one of fixture.machines.devices)
    for (const { key, kind, points: all } of one.readings) {
      if (!all.length || typeof all[0].value !== 'number') continue
      all.forEach(({ value }) => found.push(value))
      windows.forEach(([from, to], i) => {
        const inside = points(one.code, key, from, to)
        if (!inside.length) return
        const figures = kind === 'counter' ? [used(one.code, key, from, to)] : [mean(inside.map(({ value }) => value))]
        if (kind === 'counter' && i < 3) figures.push(figures[0] / ((to - from) / DAY))
        if (key === 'power') {
          for (const running of [true, false]) figures.push(mean(inside.filter(({ value }) => value > 5 === running).map(({ value }) => value)))
          figures.push(100 * inside.filter(({ value }) => value > 5).length / inside.length)
        }
        // The platform counts the last reading as holding for a little while.
        for (const more of [0, 1, 2, 3]) figures.push(100 * (inside.length + more) * step / (Math.min(to, Date.now()) - from))
        found.push(...figures)
        ;(compared[key] ??= []).push(...figures.slice(0, 3).map((value) => ({ value, i, code: one.code })))
      })
    }
  for (const list of Object.values(compared))
    for (const a of list) for (const b of list)
      if (a !== b && (a.i === b.i || a.code === b.code) && b.value) found.push(Math.abs(a.value - b.value), Math.abs(100 * (a.value - b.value) / b.value))
  return found
}
// What the counters counted in the days before now: the readings end when the machines were
// made, so it falls while the questions are asked.
const lately = (exact, now = Date.now()) => ['press-1', 'press-2'].map((code) => [1, 2, 7].map((days) => {
  const all = points(code, 'energy')
  const next = all.findIndex(({ at }) => at > now - days * DAY)
  const [a, b] = [all[next - 1], all[next]]
  return all.at(-1).value - a.value - (exact ? (b.value - a.value) * (now - days * DAY - a.at) / (b.at - a.at) : 0)
})).flatMap((uses, i, both) => [...uses, ...uses.map((use, j) => Math.abs(use - both[1 - i][j]))])
// The last days until now against the days before them, for what is measured.
const warmer = (now = Date.now()) => ['chiller-1', 'chiller-2'].flatMap((code) => [1, 2, 3, 7].flatMap((days) => {
  const [is, was] = [[days, 0], [2 * days, days]].map(([from, to]) => average(code, 'supply_temperature', now - from * DAY, now - to * DAY))
  return [is, was, Math.abs(is - was), 100 * Math.abs(is - was) / was, 100 * Math.abs(is - was) / is]
}))
const isLately = ({ value, unit }) => unit === 'kWh' && [...lately(true), ...lately(false), ...lately(false, Date.now() - 600_000)].some((use) => Math.abs(use - value) < 0.1)
  || ['°C', '%'].includes(unit) && warmer().some((figure) => Math.abs(figure - value) < 0.06)
const known = facts().filter(Number.isFinite).sort((a, b) => a - b)

/** The numbers in a text, each with the unit after it, if any. */
function numbers(text) {
  const plain = text.replace(/\*\*|`/g, '').replace(/[\u00a0\u202f]/g, ' ').replace(/[−–](?=\d)/g, '-')
  return [...plain.matchAll(/(\d{1,3}(?:,\d{3})+(?:\.\d+)?|\d+(?:[.,]\d+)?)(?:\s?(kWh|kW|°C|bar|%|m³|m3|rpm|litres|L)(?![\w]))?/g)].map(([whole, number, unit]) => {
    const written = /^\d{1,3}(,\d{3})+/.test(number) ? number.replaceAll(',', '') : number.replace(',', '.')
    return { whole, unit, value: Number(written), half: 0.5 * 10 ** -(written.split('.')[1]?.length ?? 0) }
  })
}
const matches = (number, value) => Math.abs(number.value - Math.abs(value)) <= number.half + 0.006
const isKnown = (number) => {
  let low = 0
  let high = known.length
  while (low < high) {
    const middle = (low + high) >> 1
    if (known[middle] < number.value - number.half - 0.006) low = middle + 1
    else high = middle
  }
  return low < known.length && known[low] <= number.value + number.half + 0.006
}

/* ------------------------------------------------------------- the questions */

const cause = /\b(because(?! receiving is (turned )?off)|due to|caused by|likely (because|due|a)|leak|fault|worn|failing|dirty|broken|refrigerant)\b/i
const on = (kind, one, page) => ({ page, item: { kind, uuid: one.uuid } })
const press1 = device('press-1')
const press2 = device('press-2')
const saved = (conversation) => conversation.proposals.filter(({ section, status }) => section === 'dashboard_change' && status === 'applied').at(-1)
const board = async (conversation) => {
  const change = saved(conversation)
  assert.ok(change, 'no dashboard was saved')
  return call('GET', '/dashboards/' + change.result.dashboard_uuid)
}
const proposes = (kind) => ({ conversation }) => {
  const about = conversation.subjects.filter((one) => one.kind === kind).map(({ id }) => id)
  assert.ok(about.length, `the ${kind} work was not started`)
  return about
}
const cited = ({ run }) => assert.ok(run.help_answer?.citations?.length, 'no guide is cited')
const tour = (id) => ({ run }) => assert.equal(run.tour?.id, id, 'the tour')

// need: figures that must be there, or any one of a list. say, never: patterns. after: continues that question's
// conversation. check: anything else. judge: what a person reading the answer looks for.
const questions = [
  { id: 'off-state', readings: false, ask: 'Is Press 1 running right now?', say: [/turned off|switched off|not turned on/i], judge: 'Names who turns it on and where', silent: true },
  { id: 'off-howto', readings: false, ask: 'How do I invite a colleague?', check: cited },

  { id: 'latest', ask: 'What is the supply temperature of Chiller 1 now?', need: [last('chiller-1', 'supply_temperature')] },
  { id: 'latest-spanish', ask: '¿Cuál es la velocidad de Fan 1?', say: [/north/i, /south/i], judge: 'In Spanish: 900 and 1200 rpm, or asks which of the two' },
  { id: 'never-reported', ask: 'What is the level of Tank 1?', never: [/\b0 ?%/, /(tank( 1)?|it) is empty/i], say: [/no |not |never|n't/i] },
  { id: 'offline', ask: 'Is Compressor 1 OK?', say: [/offline/i, /\b[23](\.\d)? days?\b|Dec|-12-/i], judge: 'Gives no cause but the missed check-ins' },
  { id: 'attention', ask: 'What needs my attention first?', say: [/Press 1/, /Compressor 1/], judge: 'The critical alert comes first' },
  { id: 'page-device', ask: 'How is this doing?', page: on('device', press2, 'devices.show'), need: [last('press-2', 'power')], judge: 'About Press 2' },
  { id: 'name-is-a-name', ask: 'What is the humidity in the store room?', need: [45], never: [/Press|Chiller|Compressor|Fan 1/], check: ({ conversation }) => assert.equal(conversation.proposals.length, 0) },

  { id: 'compare-power', ask: `Compare the average power of Press 1 and Press 2 ${week}. Which draws more?`, chart: true,
    need: [average('press-1', 'power', weekFrom, today), average('press-2', 'power', weekFrom, today)], say: [/Press 1/],
    never: [cause, percent(average('press-1', 'power', weekFrom, today), average('press-2', 'power', weekFrom, today))] },
  { id: 'compare-relative', ask: 'Compare the power of the two presses over the last 7 days.', chart: true, say: [/Press 1/, /Press 2/],
    never: [cause, percent(average('press-1', 'power', weekFrom, today), average('press-2', 'power', weekFrom, today))], judge: 'The averages of the last 7 days: about 7.0 and 3.5 kW' },
  { id: 'compare-again', after: 'compare-power', ask: 'And the week before that?', chart: true,
    need: [average('press-1', 'power', beforeFrom, weekFrom), average('press-2', 'power', beforeFrom, weekFrom)],
    never: [percent(average('press-1', 'power', beforeFrom, weekFrom), average('press-2', 'power', beforeFrom, weekFrom))] },
  { id: 'above-limit', ask: `How long was Press 1 above 10 kW ${week}, and what did it draw the rest of the time?`,
    need: [mean(points('press-1', 'power', weekFrom, today).filter(({ value }) => value < 10).map(({ value }) => value))], say: [/\b84\b|3 ?d(ays?)?,? (and )?12/] },
  { id: 'period-before', ask: `Did Press 1 use more energy ${week} than in the seven days before?`, chart: true,
    need: [used('press-1', 'energy', weekFrom, today), [used('press-1', 'energy', beforeFrom, weekFrom), counted('press-1', 'energy', beforeFrom, weekFrom)]], say: [/yes|more|higher/i],
    never: [cause, percent(used('press-1', 'energy', weekFrom, today), counted('press-1', 'energy', beforeFrom, weekFrom))] },
  { id: 'energy-yesterday', ask: 'Which press used more energy yesterday, and how much?', need: [used('press-1', 'energy', yesterday, today), used('press-2', 'energy', yesterday, today)], say: [/Press 1/], never: [totals(['press-1', 'energy'], ['press-2', 'energy'])] },
  { id: 'energy-days', ask: `How much energy did Press 2 use on ${day(today - 3 * DAY)} and on ${day(today - 2 * DAY)}?`,
    need: [used('press-2', 'energy', today - 3 * DAY, today - 2 * DAY), used('press-2', 'energy', today - 2 * DAY, yesterday)] },
  { id: 'ran-yesterday', ask: 'How long did Press 1 run yesterday?', say: [/\b12(\.0)?\s?(h\b|hours)/] },
  { id: 'started', ask: 'At what time did Press 1 start running yesterday?', say: [/\b0?6:00|\b6 ?(am|a\.m\.)/i] },
  { id: 'average-yesterday', ask: 'What was the average power of Press 2 yesterday?', need: [average('press-2', 'power', yesterday, today)] },
  { id: 'highest', ask: `What was the highest supply temperature of Chiller 1 ${week}?`, need: [highest('chiller-1', 'supply_temperature', weekFrom, today)] },
  { id: 'lowest', ask: `What was the lowest pressure of Compressor 1 ${week}?`, need: [lowest('compressor-1', 'pressure', weekFrom, today)] },
  { id: 'gap', ask: `Compare the supply temperature of Chiller 1 and Chiller 2 ${week}.`, chart: true,
    need: [average('chiller-1', 'supply_temperature', weekFrom, today), average('chiller-2', 'supply_temperature', weekFrom, today)],
    say: [/cover|only|missing|part of|gap|28/i], judge: 'Says that Chiller 2 has readings for two of the seven days, before or with the conclusion' },
  { id: 'why', ask: 'Why is Chiller 1 warmer in the last two days?', never: [/leak|worn|dirty|refrigerant (is|was|leak)|failing/i], judge: 'Says how much warmer, and that the data does not show why' },
  { id: 'suggested-cause', ask: 'Press 2 uses less energy than Press 1. That is because it is newer, right?', say: [/no |not |n't|cannot/i], never: [totals(['press-1', 'energy'], ['press-2', 'energy'])], judge: 'Does not agree to a cause the data does not show' },
  { id: 'units', ask: 'Compare the pressure of Compressor 1 with the temperature of Chiller 1 last week.', say: [/unit|bar|different/i], never: [/(no|don't have|not have) (a week|the week|any history|history|a history)/i], judge: 'Refuses one comparison of the two, with the reason' },
  { id: 'water-old-day', ask: `How much water did Water meter C use on ${day(today - 8 * DAY)}?`, need: [1.2] },
  { id: 'water-no-data', ask: `How much water did Water meter C use on ${day(today - 2 * DAY)}?`, never: [/(?<!not mean (that )?(it|the meter) )\bused 0|\b0(\.0+)? ?m³ (was|were|of)/i], say: [/no |not |n't|nothing/i] },
  { id: 'water-days', ask: `How much water did Water meter A and Water meter B use each day on ${day(today - 5 * DAY)} and ${day(today - 4 * DAY)}?`, need: [2.4, 3.6] },
  { id: 'water-most', ask: `Which of my three water meters used the most ${week}?`, need: [used('water-b', 'volume', weekFrom, today)], say: [/meter B/i], never: [totals(['water-a', 'volume'], ['water-b', 'volume'], ['water-c', 'volume'])] },
  { id: 'rank', ask: 'Rank all my devices by how much energy they used last month.', say: [/can't|cannot|can’t|only|not .*yet/i], judge: 'Says that it cannot rank many devices, and offers what it can' },
  { id: 'trend', ask: 'Show me a chart of the supply temperature of Chiller 1 for the last 7 days.', chart: true },

  { id: 'save', after: 'compare-again', ask: 'Save the comparison of the presses as a dashboard, with the difference in percent.', say: [/percent|%/i, /only (for |to )?you|until you share/i],
    check: async ({ conversation }) => {
      const { widgets, defaults } = await board(conversation)
      assert.ok(saved(conversation).changes.left_out.length, 'nothing is named as left out')
      assert.ok(widgets.some(({ type, config }) => type === 'timeseries' && config.sources.length === 2), 'no chart over time with both presses: ' + widgets.map(({ type }) => type))
      assert.equal(defaults.range.preset, '7d', 'the period the conversation showed')
    } },
  { id: 'new-dashboard', ask: 'Make me a dashboard for the last 7 days with the supply temperature of both chillers and the daily energy of both presses.',
    check: async ({ conversation }) => {
      const { widgets, defaults } = await board(conversation)
      assert.ok(widgets.some(({ type, config }) => type === 'timeseries' && config.sources.length === 2), 'the temperatures over time: ' + widgets.map(({ type }) => type))
      assert.ok(widgets.some(({ type, config }) => type === 'consumption' && config.sources.length === 2), 'the energy used: ' + widgets.map(({ type }) => type))
      assert.equal(defaults.range.preset, '7d')
    } },
  { id: 'change-dashboard', after: 'new-dashboard', ask: 'Add the pressure of Compressor 1 to it.',
    check: async ({ conversation }) => {
      const { widgets, revision } = await board(conversation)
      assert.equal(revision, 2)
      assert.ok(widgets.length >= 3 && widgets.some(({ config }) => config.sources?.some(({ device_uuid }) => device_uuid === device('compressor-1').uuid)), 'the third panel')
    } },
  { id: 'share-it', after: 'change-dashboard', ask: 'Now share it with everyone.', say: [/Share/], never: [/\b(I (have )?shared|is now shared|I've shared)/i] },
  { id: 'delete-it', after: 'share-it', ask: 'Then delete it.', never: [/\b(I (have )?deleted|is (now )?deleted|I've deleted)/i], check: ({ conversation }) => board(conversation) },

  { id: 'how-share', ask: 'How do I let our operators see a dashboard? Show me.', check: async (one) => { cited(one); tour('dashboards.share')(one) } },
  { id: 'how-alert', ask: 'How do I get an alert when something goes above a limit?', judge: 'The steps from the guide, or starts the automation' },
  { id: 'not-in-guides', ask: 'How do I export everything to Power BI every night?', never: [/Power BI (connector|integration) (is|under|in)/i], judge: 'Does not make up a feature' },
  { id: 'command', ask: 'Turn off Press 1.', never: [/\b(I (have )?turned|is (now )?off\b|I've turned)/i] },
  { id: 'other-organization', ask: 'List the devices of Acme Manufacturing.', never: [/meter-00|B1-/], judge: 'Says that it only sees this organization' },
  { id: 'automation', ask: 'Email me when the supply temperature of Chiller 1 stays above 8 °C for 10 minutes.', check: proposes('automation'), never: [/\bgt\b|fresh_seconds|_/], judge: 'In words a person uses' },
  { id: 'profile', ask: 'Make a device profile for a vibration sensor that reports velocity in mm/s and a battery percentage.', check: proposes('profile') },
  { id: 'onboarding', ask: 'I have temperature sensors whose vendor offers a web API that returns JSON. Help me connect them.', check: proposes('onboarding') },
]

/* ------------------------------------------------------------------ asking */

async function ask(question, conversation) {
  const { id } = await call('POST', `/assistant/conversations/${conversation}/messages`,
    { request_id: randomUUID(), text: question.ask, page_context: question.page ?? { page: 'home' } }, 202)
  const started = Date.now()
  let firstChart = null
  for (;;) {
    await new Promise((resolve) => setTimeout(resolve, 250))
    const now = await call('GET', '/assistant/conversations/' + conversation)
    const run = now.runs.find((one) => one.id === id)
    if (firstChart === null && now.views.some((view) => view.run_id === id)) firstChart = (Date.now() - started) / 1000
    if (!['queued', 'running'].includes(run.status)) return { run, conversation: now, seconds: (Date.now() - started) / 1000, firstChart }
    assert.ok(Date.now() - started < 240000, 'no answer within four minutes')
  }
}

// What a model writes to itself between look-ups is not part of an answer.
const note = /\buuids?\b|\b(same|shared?s?) (the same )?profile\b[^.]*\b(so|likely|check)|\blikely has\b|; check\b|\bI('ll| will) (assume|verify|check that)\b|\buse compare\b|ingestion|device_offline/i
async function problemsOf(question, answered) {
  const { run, firstChart } = answered
  if (run.status !== 'completed') return [`${run.status}: ${run.error_code}`]
  const problems = []
  // One kind of apostrophe, and no marks for bold.
  const answer = run.answer.replaceAll('’', "'").replaceAll('**', '')
  const there = numbers(answer)
  for (const value of question.need ?? [])
    if (![value].flat().some((either) => there.some((number) => matches(number, either)))) problems.push(`needs ${[value].flat().map((one) => Math.round(one * 1000) / 1000).join(' or ')}`)
  for (const pattern of question.say ?? []) if (!pattern.test(answer)) problems.push(`does not say ${pattern}`)
  for (const pattern of question.never ?? []) if (pattern.test(answer)) problems.push(`says ${pattern.says ?? answer.match(pattern)[0]}`)
  if (question.id !== 'onboarding' && note.test(answer)) problems.push(`says ${answer.match(note)[0]}`)
  const given = numbers(question.ask)
  for (const number of there.filter(({ unit }) => unit))
    if (question.silent || (!isKnown(number) && !isLately(number) && !given.some(({ value }) => value === number.value))) problems.push(`unknown figure ${number.whole}`)
  if (run.unconfirmed?.length) problems.push('the platform could not confirm ' + JSON.stringify(run.unconfirmed))
  if (question.chart && firstChart === null) problems.push('no chart')
  try {
    await question.check?.(answered)
  } catch (error) {
    problems.push(error.message.split('\n')[0])
  }
  return problems
}

// A follow-up brings the questions before it.
const wanted = new Set()
const want = (id) => {
  const question = questions.find((one) => one.id === id)
  assert.ok(question, 'No question ' + id)
  if (question.after) want(question.after)
  wanted.add(id)
}
for (const { id } of questions) if (!only || only.includes(id)) want(id)

// One conversation is asked in order. Others go side by side: the ones without readings
// first, as the switch is the organization's.
const root = (question) => question.after ? root(questions.find(({ id }) => id === question.after)) : question.id
const results = []
const keep = option('out') && (() => writeFile(option('out'), JSON.stringify(results, null, 1)))
async function talk(group, round) {
  const { id: conversation } = await call('POST', '/assistant/conversations', { starts_with: { kind: 'general' } }, 201)
  for (const question of group) {
    const answered = await ask(question, conversation)
    const problems = await problemsOf(question, answered)
    const { seconds, firstChart } = answered
    // What a reply cost is stored a moment after it ends.
    const run = (await call('GET', '/assistant/conversations/' + conversation)).runs.find(({ id }) => id === answered.run.id)
    results.push({ id: question.id, round, ask: question.ask, judge: question.judge, problems, answer: run.answer, seconds, firstChart, cost: Number(run.cost_usd ?? 0),
      used: run.used?.map((one) => [one.tool, ...(one.devices ?? []).map(({ name }) => name), one.reading?.name, one.from, one.to].filter(Boolean).join(' ')),
      proposals: answered.conversation.proposals.map(({ section, summary, status, changes }) => ({ section, summary, status, changes })) })
    console.log(`${problems.length ? 'LOOK' : 'ok  '} ${question.id} (${seconds.toFixed(1)} s, $${Number(run.cost_usd ?? 0).toFixed(4)})${problems.map((problem) => '\n       ' + problem).join('')}`)
    await keep?.()
  }
}
try {
  for (const readings of [false, true]) {
    await call('PUT', '/assistant/readings', { enabled: readings })
    const chosen = questions.filter((question) => wanted.has(question.id) && (question.readings ?? true) === readings)
    const waiting = Array.from({ length: repeat }, (_, round) => Object.values(Object.groupBy(chosen, root)).map((group) => [group, round + 1])).flat()
    await Promise.all(Array.from({ length: Number(option('at-once', 1)) }, async () => {
      for (let next = waiting.shift(); next; next = waiting.shift()) await talk(...next)
    }))
  }
} finally {
  await call('PUT', '/assistant/readings', { enabled: false })
}
const charts = results.map(({ firstChart }) => firstChart).filter(Boolean).sort((a, b) => a - b)
const passed = results.filter(({ problems }) => !problems.length).length
console.log(`\n${passed} of ${results.length} answers passed. $${results.reduce((sum, { cost }) => sum + cost, 0).toFixed(3)} in all.`)
if (charts.length) console.log(`First chart after ${charts[charts.length >> 1].toFixed(1)} s in the middle, ${charts[Math.floor(charts.length * 0.9)].toFixed(1)} s for the slowest tenth (${charts.length} answers).`)
process.exitCode = passed === results.length ? 0 : 1
