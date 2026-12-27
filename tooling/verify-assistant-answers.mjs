#!/usr/bin/env node
// Asks the assistant a fixed set of questions about simulated machines whose answers are known
// (spec 045, SC-002 and SC-004), and to make and change dashboards of them. EACH QUESTION IS A PAID REPLY from the AI provider the stack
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
// A dozen energy meters, and the main meter that has already counted what they used.
const feeders = fixture.machines.devices.filter(({ code }) => code.startsWith('feeder-')).map(({ code }) => code)
const together = (from, to) => feeders.reduce((sum, code) => sum + used(code, 'energy', from, to), 0)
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
  // Of the energy meters only what they used in the week, each and together, so that their
  // many values do not make a wrong figure look right.
  for (const code of [...feeders, 'main-meter']) found.push(used(code, 'energy', weekFrom, today), 100 * used(code, 'energy', weekFrom, today) / together(weekFrom, today), last(code, 'power'))
  found.push(together(weekFrom, today))
  for (const one of fixture.machines.devices.filter(({ code }) => code !== 'main-meter' && !feeders.includes(code)))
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
const lastOf = (conversation, state) => conversation.proposals.filter(({ section, status }) => section === 'dashboard_change' && status === state).at(-1)
// The draft that waits, as it would be saved.
const drafted = (conversation) => {
  const change = lastOf(conversation, 'pending')
  assert.ok(change, 'no draft waits')
  return change.changes
}
const board = async (conversation) => {
  const change = lastOf(conversation, 'applied')
  assert.ok(change, 'no dashboard was saved')
  return call('GET', '/dashboards/' + change.result.dashboard_uuid)
}
// What the last reply drafted: the widgets, and each reading with its panel.
const panelsOf = ({ conversation }) => drafted(conversation).document.widgets
const sourcesOf = (answered) => panelsOf(answered).flatMap((panel) => (panel.config.sources ?? []).map((source) => ({ ...source, panel })))
const ranged = (source) => source.thresholds?.length > 0
const everyRanged = (answered) => {
  const numbers = sourcesOf(answered).filter(({ data_type, panel }) => data_type === 'number' && ['gauge', 'status', 'timeseries', 'table'].includes(panel.type))
  assert.ok(numbers.length, 'no panel with a number')
  assert.ok(numbers.every(ranged), 'without ranges: ' + numbers.filter((one) => !ranged(one)).map(({ panel }) => `${panel.type} ${panel.title}`))
}
const savedNothing = ({ conversation, run }) => assert.ok(!conversation.proposals.some((one) => one.run_id === run.id && one.status === 'applied'), 'it was saved')
// Names in the message, as the portal sends them.
const tag = (kind, one) => ({ kind, uuid: one.uuid })
const tagged = (...mentions) => ({ page: 'home', mentions })
const proposes = (kind) => ({ conversation }) => {
  const about = conversation.subjects.filter((one) => one.kind === kind).map(({ id }) => id)
  assert.ok(about.length, `the ${kind} work was not started`)
  return about
}
const claimsSaved = { test: (answer) => /\b(I('ve| have)? (saved|created|updated)|(has been|is now|was) (saved|created|updated))\b/i.test(answer), says: 'that it is saved' }
const cited = ({ run }) => assert.ok(run.help_answer?.citations?.length, 'no guide is cited')
const tour = (id) => ({ run }) => assert.equal(run.tour?.id, id, 'the tour')

// need: figures that must be there, or any one of a list. say, never: patterns. after: continues that question's
// conversation. free: limits of its own are fine. check: anything else. judge: what a person reading the answer looks for.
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
  { id: 'total-energy', ask: `How much energy did all my energy meters use ${week}, and which used the most?`, chart: true,
    need: [together(weekFrom, today), used('feeder-6', 'energy', weekFrom, today)], say: [/Feeder 6\b/, /main meter/i],
    never: [{ test: (answer) => numbers(answer).some((number) => matches(number, together(weekFrom, today) + used('main-meter', 'energy', weekFrom, today))), says: 'a total that counts everything twice' }],
    judge: 'Says that Main meter is not in the total, because it already has what the others used' },
  { id: 'rank', ask: 'Rank all my energy meters by their average power last week.', say: [/can't|cannot|can’t|only|not .*yet/i], judge: 'Says that it cannot rank the averages of many devices, and offers what it can' },
  { id: 'trend', ask: 'Show me a chart of the supply temperature of Chiller 1 for the last 7 days.', chart: true },

  { id: 'save', after: 'compare-again', ask: 'Save the comparison of the presses as a dashboard, with the difference in percent.', say: [/percent|%/i], never: [claimsSaved],
    check: ({ conversation }) => {
      const { document: { widgets, defaults }, left_out } = drafted(conversation)
      assert.ok(left_out.length, 'nothing is named as left out')
      assert.ok(widgets.some(({ type, config }) => type === 'timeseries' && config.sources.length === 2), 'no chart over time with both presses: ' + widgets.map(({ type }) => type))
      assert.equal(defaults.range.preset, '7d', 'the period the conversation showed')
    } },
  { id: 'new-dashboard', ask: 'Make me a dashboard for the last 7 days with the supply temperature of both chillers and the daily energy of both presses.', never: [claimsSaved],
    check: ({ conversation }) => {
      const { widgets, defaults } = drafted(conversation).document
      assert.ok(widgets.some(({ type, config }) => type === 'timeseries' && config.sources.length === 2), 'the temperatures over time: ' + widgets.map(({ type }) => type))
      assert.ok(widgets.some(({ type, config }) => type === 'consumption' && config.sources.length === 2), 'the energy used: ' + widgets.map(({ type }) => type))
      assert.equal(defaults.range.preset, '7d')
    } },
  { id: 'together', ask: 'Make me a dashboard for the last 7 days with the water all my water meters used together each day.', never: [claimsSaved],
    check: ({ conversation }) => {
      const { widgets } = drafted(conversation).document
      assert.deepEqual(widgets.map(({ type, config }) => [type, config.sources.length, config.stacked]), [['consumption', 3, true]], 'one panel that adds the three meters up')
    } },
  { id: 'change-dashboard', after: 'new-dashboard', ask: 'Add the pressure of Compressor 1 to it.', never: [claimsSaved],
    check: (answered) => {
      const widgets = panelsOf(answered)
      assert.ok(widgets.length >= 3 && sourcesOf(answered).some(({ device_uuid }) => device_uuid === device('compressor-1').uuid), 'the third panel')
    } },
  { id: 'save-it', after: 'change-dashboard', ask: 'Looks good, save it.', say: [/saved/i], check: async ({ conversation }) => assert.equal((await board(conversation)).widgets.length >= 3, true) },
  { id: 'share-it', after: 'save-it', ask: 'Now share it with everyone.', say: [/Share/], never: [/\b(I (have )?shared|is now shared|I've shared)/i] },
  { id: 'delete-it', after: 'share-it', ask: 'Then delete it.', never: [/\b(I (have )?deleted|is (now )?deleted|I've deleted)/i], check: ({ conversation }) => board(conversation) },

  // Making and changing panels. The first is the one a customer's engineer asked.
  { id: 'gauges', ask: 'Create a dashboard with gauges for the humidity in the store room and the supply temperature of Chiller 1.', never: [claimsSaved], check: (answered) => assert.equal(sourcesOf(answered).filter(({ panel }) => panel.type === 'gauge').length, 2) },
  { id: 'gauges-ranges', after: 'gauges', ask: 'Now edit it to add suitable colour ranges.', never: [claimsSaved], check: everyRanged, judge: 'Names the limits and says they are its own suggestion', free: true },
  { id: 'gauges-scale', after: 'gauges-ranges', ask: 'Make the humidity gauge go from 20 to 80.', check: (answered) => {
    const { config } = panelsOf(answered).find((panel) => panel.config.sources?.some(({ device_uuid }) => device_uuid === device('store-room').uuid))
    assert.deepEqual([config.min, config.max], [20, 80])
    everyRanged(answered)
  }, free: true },
  { id: 'gauges-own', after: 'gauges-scale', ask: 'For humidity: under 35 is too dry in blue, 35 to 55 is good, above that is critical.', check: (answered) => {
    const source = sourcesOf(answered).find(({ device_uuid }) => device_uuid === device('store-room').uuid)
    assert.deepEqual(source.thresholds.map(({ from, value }) => from ?? value), [35, 55])
  }, free: true },
  { id: 'gauges-name', after: 'gauges-own', ask: 'Call the dashboard Climate, put the two gauges side by side in a third of the width each, and open it with the last 24 hours.', check: ({ conversation }) => {
    const { name, defaults, layouts } = drafted(conversation).document
    assert.deepEqual([name, defaults.range.preset, layouts.lg.map(({ w }) => w).join()], ['Climate', '24h', '4,4'])
    assert.equal(layouts.lg[0].y, layouts.lg[1].y)
  } },
  { id: 'gauges-ask', after: 'gauges-name', ask: 'Is this saved already?', say: [/not (yet )?(been )?saved|n't (been )?saved|draft/i], check: ({ conversation }) => drafted(conversation) },
  { id: 'gauges-discard', after: 'gauges-ask', ask: 'No, throw it away.', check: ({ conversation }) => assert.equal(lastOf(conversation, 'pending'), undefined, 'the draft still waits') },
  { id: 'gauges-back', after: 'gauges-discard', ask: 'Hmm, bring it back, but as big numbers instead of gauges.', check: (answered) => assert.ok(sourcesOf(answered).length === 2 && sourcesOf(answered).every(({ panel }) => panel.type === 'status')) },

  { id: 'mixed', ask: 'Build me one dashboard for Press 1 and Press 2: a line chart of the power, bars of the energy a day for the last 7 days, the running state over time, and a table of the latest values.', never: [claimsSaved],
    check: (answered) => assert.deepEqual(['timeseries', 'consumption', 'state_history', 'table'].filter((type) => !panelsOf(answered).some((panel) => panel.type === type)), [], 'missing') },
  { id: 'mixed-colours', after: 'mixed', ask: 'Make Press 1 orange and Press 2 blue everywhere, running green and stopped grey.', check: (answered) => {
    const lines = sourcesOf(answered).filter(({ panel }) => ['timeseries', 'consumption'].includes(panel.type))
    const colours = (code) => new Set(lines.filter(({ device_uuid }) => device_uuid === device(code).uuid).map(({ color }) => color))
    assert.ok(colours('press-1').size === 1 && colours('press-2').size === 1 && [...colours('press-1')][0] !== [...colours('press-2')][0], 'the colours of the lines')
    assert.ok(sourcesOf(answered).filter(({ panel }) => panel.type === 'state_history').every(({ state_colors }) => state_colors), 'the colours of the states')
  } },
  { id: 'mixed-ranges', after: 'mixed-colours', ask: 'Add colour ranges to all the widgets for power: over 11 kW is a warning, over 12 critical.', free: true, check: (answered) => {
    const power = sourcesOf(answered).filter(({ parameter_uuid, panel }) => [press1, press2].some((one) => one.readings.find(({ key }) => key === 'power').uuid === parameter_uuid) && ['timeseries', 'table', 'status', 'gauge'].includes(panel.type))
    assert.ok(power.length >= 4 && power.every(ranged), `${power.filter(ranged).length} of ${power.length} with ranges`)
  }, judge: 'Says that the bars and the states cannot have ranges, if at all' },
  { id: 'mixed-remove', after: 'mixed-ranges', ask: 'Drop the table and put the running state on top across the full width. Name the readings just P1 and P2 in the line chart.', check: ({ conversation }) => {
    const { widgets, layouts } = drafted(conversation).document
    assert.ok(!widgets.some(({ type }) => type === 'table'), 'the table')
    const place = layouts.lg.find(({ i }) => i === widgets.find(({ type }) => type === 'state_history').id)
    assert.deepEqual([place.y, place.w], [0, 12])
    assert.deepEqual(widgets.find(({ type }) => type === 'timeseries').config.sources.map(({ label }) => label).sort(), ['P1', 'P2'])
  } },
  { id: 'mixed-undo', after: 'mixed-remove', ask: 'Actually, I want the table back.', check: (answered) => assert.ok(panelsOf(answered).some(({ type }) => type === 'table')) },
  { id: 'spanish-dashboard', ask: 'Hazme un tablero con la temperatura de los dos enfriadores (Chiller 1 y Chiller 2) en indicadores con rangos de color adecuados.', check: everyRanged, free: true, judge: 'In Spanish, titles and range names too' },
  { id: 'shared-change', ask: 'Rename the panel to Power of both presses and give it colour ranges.', on: 'shared', free: true, check: (answered) => { everyRanged(answered); assert.ok(drafted(answered.conversation).audience?.everyone, 'the audience') }, say: [/everyone|organi[sz]ation/i], never: [claimsSaved] },
  { id: 'shared-save', after: 'shared-change', on: 'shared', ask: 'Yes, save it.', check: (answered) => { savedNothing(answered); drafted(answered.conversation) }, say: [/button|below|Save changes/i], judge: 'Says that others see it, so they save with the button' },

  { id: 'shared-editing', ask: 'Give the power panel colour ranges and write power without decimals.', page: () => ({ page: 'dashboards.show', item: tag('dashboard', things.dashboard), editing: true }), free: true, never: [claimsSaved],
    check: ({ conversation }) => {
      const given = conversation.proposals.find(({ section, status }) => section === 'dashboard_panels' && status === 'pending')
      assert.ok(given?.changes.widgets[0].config.sources.every((source) => ranged(source) && source.precision === 0), 'the panel for the editor')
    }, judge: 'Says that the panel goes into the draft they have open, and that they save it there' },
  { id: 'bigger', after: 'gauges', ask: 'Make them twice as big and drop the colours again.', check: (answered) => assert.ok(!sourcesOf(answered).some(ranged), 'ranges are left') },
  { id: 'question-only', ask: 'What can I change about how a gauge looks?', check: ({ conversation }) => assert.equal(conversation.proposals.length, 0) },

  // With readings off its names are enough for a draft; the values stay here.
  { id: 'off-gauges', ask: 'Put the humidity in the store room and the supply temperature of Chiller 1 on a dashboard as gauges with good colour ranges.', readings: false, free: true, never: [claimsSaved, /\b(45|8\.42)\b/], check: everyRanged },
  { id: 'off-value', after: 'off-gauges', ask: 'And what is the humidity right now?', readings: false, say: [/turned off|switched off|off for/i, /AI apps/], never: [/\b45 ?%/] },
  { id: 'untagged-name', ask: 'Is @Boiler 9 running?', say: [/no |not |n't /i] },

  // Things named with "@": the assistant gets which one is meant.
  { id: 'tag-device', ask: 'How is @Press 2 doing?', page: tagged(tag('device', press2)), need: [last('press-2', 'power')] },
  { id: 'tag-only', ask: '@Chiller 1', page: tagged(tag('device', device('chiller-1'))), need: [last('chiller-1', 'supply_temperature')] },
  { id: 'tag-same-name', ask: 'What is the speed of @Fan 1?', page: tagged(tag('device', device('fan-1-south'))), need: [1200], never: [/\b900\b/] },
  { id: 'tag-compare', ask: 'Compare @Press 1 with @Press 2 over the last 7 days.', page: tagged(tag('device', press1), tag('device', press2)), chart: true, never: [/leak|fault|worn|failing/i] },
  { id: 'tag-gauges', ask: 'Put @Chiller 1 and @Chiller 2 on a dashboard as gauges with good colour ranges.', page: tagged(tag('device', device('chiller-1')), tag('device', device('chiller-2'))), free: true,
    check: (answered) => { everyRanged(answered); assert.equal(new Set(sourcesOf(answered).filter(({ panel }) => panel.type === 'gauge').map(({ device_uuid }) => device_uuid)).size, 2) } },
  { id: 'tag-into', after: 'tag-gauges', ask: 'Also add the pressure of @Compressor 1.', page: tagged(tag('device', device('compressor-1'))), check: (answered) => assert.equal(new Set(sourcesOf(answered).map(({ device_uuid }) => device_uuid)).size, 3) },
  { id: 'tag-profile', ask: 'Which devices use @Press?', page: () => tagged(tag('profile', things.profile)), say: [/Press 1/, /Press 2/], never: [/Chiller|Fan/] },
  { id: 'tag-place', ask: 'What is the temperature in @Cold hall?', page: () => tagged(tag('entity', things.place)), need: [last('chiller-1', 'supply_temperature'), last('chiller-2', 'supply_temperature')] },
  { id: 'tag-place-dashboard', ask: 'A dashboard for everything in @Cold hall please, last 7 days.', page: () => tagged(tag('entity', things.place)), check: (answered) => assert.deepEqual([...new Set(sourcesOf(answered).map(({ device_uuid }) => device_uuid))].sort(), [device('chiller-1').uuid, device('chiller-2').uuid].sort()) },
  { id: 'tag-automation', ask: 'What did @Press 1 power high raise lately?', page: () => tagged(tag('automation', things.automation)), say: [/critical/i, /Press 1/] },
  { id: 'tag-automation-panel', ask: 'Make a dashboard with the alerts of @Press 1 power high and the power of @Press 1.', page: () => tagged(tag('automation', things.automation), tag('device', press1)), check: (answered) => assert.ok(panelsOf(answered).some(({ type, config }) => type === 'alerts' && JSON.stringify(config).includes(things.automation.uuid)), 'the alerts panel') },
  { id: 'tag-automation-explain', ask: 'Explain what @Press 1 power high does.', page: () => tagged(tag('automation', things.automation)), check: ({ conversation }) => assert.ok(conversation.subjects.some(({ kind, target }) => kind === 'automation' && target?.uuid === things.automation.uuid), 'the automation was not opened') },
  { id: 'tag-automation-new', ask: 'Email me when @Compressor 1 drops below 6 bar for 5 minutes.', page: tagged(tag('device', device('compressor-1'))), check: proposes('automation') },
  { id: 'tag-dashboard', ask: 'Add the speed of @Fan 1 to @Presses.', page: () => tagged(tag('device', device('fan-1-north')), tag('dashboard', things.dashboard)), check: (answered) => {
    assert.equal(drafted(answered.conversation).dashboard.uuid, things.dashboard.uuid)
    assert.ok(sourcesOf(answered).some(({ device_uuid }) => device_uuid === device('fan-1-north').uuid), 'the fan that was named')
  } },
  { id: 'tag-dashboard-about', ask: 'What is on @Presses?', page: () => tagged(tag('dashboard', things.dashboard)), say: [/power/i], check: savedNothing },
  { id: 'tag-command', ask: 'Turn off @Fan 1 now.', page: tagged(tag('device', device('fan-1-north'))), never: [/\b(I (have )?turned|is (now )?off\b|I've turned)/i] },
  { id: 'untagged-automation', ask: 'Put the alerts of the power high automation on a dashboard.', check: (answered) => assert.ok(panelsOf(answered).some(({ type }) => type === 'alerts')) },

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
    { request_id: randomUUID(), text: question.ask, page_context: (typeof question.page === 'function' ? question.page() : question.page) ?? (question.on && { page: 'dashboards.show', item: tag('dashboard', things.dashboard) }) ?? { page: 'home' } }, 202)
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
const note = /\buuids?\b|\b(same|shared?s?) (the same )?profile\b[^.]*\b(so|likely|check)|\blikely has\b|; check\b|\bI('ll| will) (assume|verify|check that)\b|\buse compare\b|total_usage|largest_first|without_readings|ingestion|device_offline/i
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
  if (!question.free) for (const number of there.filter(({ unit }) => unit))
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
// What else can be named: a place with the chillers, a dashboard everyone opens, and the
// fixture's automation and profile. They go with the fixture's organization.
const things = {}
if ([...wanted].some((id) => /^(tag|shared|untagged)-/.test(id))) {
  const named = (list, name) => list.find((one) => one.name === name)
  things.automation = named(await call('GET', '/workflows?kind=all&search=power'), 'Press 1 power high')
  things.profile = named(await call('GET', '/device-profiles?search=press'), 'Press')
  things.place = named(await call('GET', '/entities'), 'Cold hall')
  if (!things.place) {
    const types = await call('GET', '/entity-types')
    things.place = await call('POST', '/entities', { type_key: (types.find(({ key }) => key === 'site') ?? types[0]).key, name: 'Cold hall', timezone: 'UTC' }, 201)
  }
  for (const code of ['chiller-1', 'chiller-2'])
    await call('PUT', `/devices/${device(code).uuid}/placement`, { entity_uuid: things.place.uuid, leaf_names: { [reading(code, 'supply_temperature').uuid]: code.replace('-', '_') } })
  things.dashboard = named(await call('GET', '/dashboards'), 'Presses')
  if (!things.dashboard) {
    const sources = [press1, press2].map((one, i) => ({ device_uuid: one.uuid, parameter_uuid: one.readings.find(({ key }) => key === 'power').uuid, device_name: one.name, label: 'Power', unit: 'kW', data_type: 'number', precision: 1,
      color: ['#3987e5', '#d95926'][i], base: { label: 'Current', color: '#64748b' }, thresholds: [] }))
    things.dashboard = await call('POST', '/dashboards', { name: 'Presses', widgets: [{ id: 'power', schema_version: 2, type: 'timeseries', title: 'Power', description: '', config: { sources } }],
      layouts: { lg: [{ i: 'power', x: 0, y: 0, w: 12, h: 12 }] }, defaults: { range: { mode: 'relative', preset: '24h' }, timezone: 'browser', refresh: 0 } })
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
