// The simulated plant of verify-places.mjs, and what is right about it. verify-places.mjs --keep
// makes it on a local stack, and verify-assistant-places.mjs asks a model about it.
//
// The plant has three levels: two lines with cells, and a store. Its meters are of two makes that
// name energy differently, one counts in another unit, one was silent for four days, one moved
// between the lines, and a main meter stands above them all. A small annex beside it has a Line 1
// too. Nothing here uses the platform to say what is right.
import { createHash } from "node:crypto"

export const CODE = "PLCCHK"
export const uuid = name => {
  const hash = createHash("sha256").update(`${CODE} ${name}`).digest("hex")
  return `${hash.slice(0, 8)}-${hash.slice(8, 12)}-4${hash.slice(13, 16)}-8${hash.slice(17, 20)}-${hash.slice(20, 32)}`
}

export const HOUR = 3_600_000, DAY = 24 * HOUR, STEP = 600_000
const now = new Date()
const month = back => Date.UTC(now.getUTCFullYear(), now.getUTCMonth() - back, 1)
export const MONTH = { from: month(1), to: month(0) }, BEFORE = { from: month(2), to: month(1) }
export const START = BEFORE.from - DAY
export const at = moment => new Date(moment).toISOString()
const day = n => MONTH.from + n * DAY

// The makes: what each calls its readings.
const reading = (make, key, label, unit, more) => ({ uuid: uuid(`${make} ${key}`), key, label, unit, data_type: "number", ...more })
export const makes = {
  one: { name: "Place check meter, make one", parameters: [reading("one", "energy", "Energy", "kWh", { kind: "counter" })] },
  two: { name: "Place check meter, make two", parameters: [reading("two", "import", "Energy import", "kWh", { kind: "counter" }), reading("two", "export", "Energy export", "kWh", { kind: "counter" })] },
  big: { name: "Place check meter, in MWh", parameters: [reading("big", "energy", "Energy", "MWh", { kind: "counter" })] },
  air: { name: "Place check sensor", parameters: [reading("air", "temperature", "Air temperature", "°C")] },
}
export const energyOf = make => makes[make].parameters[0].uuid

export const types = { line: "Place check line", cell: "Place check cell" }
export const places = [
  ["plant", "Place check plant", "site", null], ["line1", "Line 1", "line", "plant"], ["line2", "Line 2", "line", "plant"], ["store", "Store", "line", "plant"],
  ["cell1", "Cell 1", "cell", "line1"], ["cell2", "Cell 2", "cell", "line1"], ["cell3", "Cell 3", "cell", "line2"],
  ["annex", "Place check annex", "site", null], ["annexline1", "Line 1", "line", "annex"],
].map(([key, name, type, parent]) => ({ key, name, type, parent }))
export const under = (key, top) => key === top || (key !== null && under(places.find(place => place.key === key).parent, top))

const wave = (moment, hours) => Math.sin((moment / HOUR / hours) * 2 * Math.PI)
/** A meter uses `rate` in ten minutes: more by day, and `grown` times as much in the last month. */
const meter = (key, make, place, rate, grown = 1, more = {}) => ({ key, make, place, unit: makes[make].parameters[0].unit, reading: energyOf(make),
  use: moment => rate * (moment >= MONTH.from ? grown : 1) * (1 + 0.5 * wave(moment, 24)), first: 1000 * rate, ...more })
const sensor = (key, place, middle, more = {}) => ({ key, make: "air", place, unit: "°C", reading: energyOf("air"), value: moment => middle + 2 * wave(moment, 24), ...more })
const hundred = Array.from({ length: 100 }, (_, i) => ({ key: `load ${i + 1}`, make: "one", place: ["cell1", "cell2", "cell3", "store"][i % 4], reading: energyOf("one"), unit: "kWh" }))
export const devices = process.argv.includes("--measure")
  ? hundred
  : [
      meter("oven 1", "one", "cell1", 3), meter("oven 2", "one", "cell1", 2, 1.1), meter("press", "two", "cell2", 4, 0.9),
      meter("saw", "one", "line1", 1, 1, { silent: [day(9), day(13)] }),
      meter("mixer", "two", "cell3", 5, 1.6), meter("compressor", "one", "cell3", 2.5, 1.1, { moved: { from: "line1", at: day(16) + 9 * HOUR } }),
      meter("furnace", "big", "cell3", 0.006), meter("main meter", "one", "plant", 19, 1.15),
      sensor("cold store north", "store", 4), sensor("cold store south", "store", 6), sensor("line air", "line1", 21),
      meter("annex pump", "one", "annexline1", 0.7),
    ]
export const named = key => devices.find(device => device.key === key)
export const nameOf = ({ key }) => `Place check ${key}`

export function readingsOf(device) {
  const points = []
  let register = device.first
  for (let moment = START; moment < MONTH.to; moment += STEP) {
    if (device.use) register += device.use(moment)
    if (device.silent && moment >= device.silent[0] && moment < device.silent[1]) continue
    points.push([moment, Math.round((device.use ? register : device.value(moment)) * 1000) / 1000])
  }
  return points
}

// What is right, from the readings alone.
const known = new Map()
export const pointsOf = device => known.get(device.key) ?? known.set(device.key, readingsOf(device)).get(device.key)
export const sum = list => list.reduce((a, b) => a + b, 0)
export const used = (device, { from, to }) => {
  const last = moment => pointsOf(device).findLast(([at]) => at < moment)[1]
  return last(to) - last(from)
}
export const averageOf = (device, { from, to }) => {
  const inside = pointsOf(device).filter(([moment]) => moment >= from && moment < to)
  return sum(inside.map(([, value]) => value)) / inside.length
}
const inside = top => devices.filter(device => device.unit === "kWh" && device.key !== "main meter" && under(device.place, top))
export const usedIn = (top, period) => sum(inside(top).map(device => used(device, period)))
