#!/usr/bin/env node
// Does the API serve its contract? (specs/041-laravel-go-api/contracts/conformance.md)
//
// It answers that for every operation of the public contract and every route the API
// serves outside it, from what the Go tests recorded.
//
//   node tooling/api-conformance.mjs --report
//       Join the contract, the routes outside it, the list of operations served and what
//       the Go tests recorded; write apps/api-go/storage/conformance/conformance-report.json
//       and print a summary. Exit 1 unless every one is correct and every route of the
//       application is in the contract or in unlisted-routes.json. Run the Go tests first.
//   node tooling/api-conformance.mjs --report --against origin/main [--allow id,id]
//       Also fail when an operation served at that commit is no longer served, unless it
//       is allowed by name.
//   node tooling/api-conformance.mjs --stack http://127.0.0.1:8001
//       Ask a running API what it serves and send it every read: none may answer the
//       not-available response.
//   node tooling/api-conformance.mjs --hash <id> [<id>...]
//       Print the hash to write in apps/api-go/conformance/ported.json.

import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import { operations as contractOperations, routeHash } from './api-go/operation-hash.mjs'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const NOT_AVAILABLE = 'not_available_in_this_build'

/**
 * Everything the report is made from, read from a checkout.
 */
export function inputs(repository = root) {
  const openapi = join(repository, 'contracts/openapi')
  const application = join(repository, 'apps/api-go')
  const recorded = join(application, 'storage/conformance')
  const json = (path) => JSON.parse(readFileSync(path, 'utf8'))

  const records = []
  let routes = null
  let guards = null
  if (existsSync(recorded)) {
    for (const name of readdirSync(recorded).sort()) {
      if (name.endsWith('.jsonl')) {
        for (const line of readFileSync(join(recorded, name), 'utf8').split('\n')) {
          if (line.trim() !== '') records.push(JSON.parse(line))
        }
      }
    }
    if (existsSync(join(recorded, 'routes.json'))) routes = json(join(recorded, 'routes.json'))
    if (existsSync(join(recorded, 'guards.json'))) guards = json(join(recorded, 'guards.json'))
  }

  return {
    document: json(join(openapi, 'openapi.json')),
    directory: openapi,
    unlisted: json(join(openapi, 'unlisted-routes.json')).routes,
    ported: json(join(application, 'conformance/ported.json')),
    records,
    routes,
    guards,
  }
}

/**
 * Routes that name nothing a client may ask for, so neither file lists them: the JSON 404
 * of every address under /api, and the links Laravel Go signs for files kept on local disk.
 */
const UNNAMED_ON_PURPOSE = ['GET /api/{fallback...}', 'GET /storage/private/local/{path...}', 'PUT /storage/private/local/{path...}']

/** `/v1/devices/{device}` and `/v1/devices/{uuid}` are the same route. */
function shape(path) {
  return path.replace(/\{[^}]*\}/g, '{}').replace(/\/$/, '') || '/'
}

/**
 * The route that serves a path: a last wildcard with an ending (`{invoice}.csv`) is
 * served by the route of the bare wildcard, which http.ServeMux can match and which
 * picks the operation by the ending (apps/api-go/routes, `suffixed`).
 */
function served(path) {
  return shape(path).replace(/\{\}\.[^/]+$/, '{}')
}

/**
 * Every operation and route with its hash: `{ id, kind, method(s), path, ... }`.
 * `path` is the request path, with the contract's `/api` prefix.
 */
export function everything({ document, directory, unlisted }) {
  const prefix = (document.servers?.[0]?.url ?? '').replace(/\/$/, '')
  const all = contractOperations(document, directory).map((operation) => {
    const described = document.paths[operation.path][operation.method.toLowerCase()]
    return {
      id: operation.id,
      kind: 'contract',
      methods: [operation.method],
      path: prefix + operation.path,
      domain: described.tags?.[0] ?? null,
      hash: operation.hash,
      described,
    }
  })
  for (const route of unlisted) {
    all.push({ id: route.id, kind: 'unlisted', methods: route.methods, path: route.path, domain: null, hash: routeHash(route), middleware: route.middleware })
  }
  return all
}

/** The success statuses an operation documents. */
function successes(described) {
  return Object.keys(described.responses ?? {}).filter((status) => /^2\d\d$/.test(status))
}

/**
 * The refusals an integration operation is written against: each must have been received
 * by a test. One that takes a body or a required query parameter refuses input as well.
 */
function refusals(described) {
  if (described['x-audience'] !== 'integration') return []
  const input = described.requestBody !== undefined || (described.parameters ?? []).some((parameter) => parameter.in === 'query' && parameter.required)
  return ['401', '403', '404', ...(input ? ['422'] : [])]
}

/** The same value whatever order its keys and items came in. */
function canonical(value) {
  if (Array.isArray(value)) return JSON.stringify(value.map(canonical).sort())
  if (value !== null && typeof value === 'object') {
    return JSON.stringify(Object.keys(value).sort().map((key) => [key, canonical(value[key])]))
  }
  return JSON.stringify(value ?? null)
}

// How the Go application spells a guard in its route list (`route:list --json`).
const SIGNED_IN = 'app/domain/authentication.Required'
const THROTTLE = 'app/support/api.Throttle'
const APPLICATION = 'app/domain/integrations.Token'
const PARTNER = 'app/domain/integrations.Partner'
// An operation that takes either token: an application's, or a person's (ADR-033).
const EITHER = 'app/domain/integrations.Either'
const SESSION = 'go.laravel.com/middleware.StartSession'
// A route that checks something before its session starts runs the session stack
// itself (apps/api-go/support/stateful).
const OWN_SESSION = 'app/support/stateful.Session'

/** What the contract says guards an operation, in the words of the Go application's table. */
function guardsOf(described) {
  return {
    authentication: [...new Set((described.security ?? []).flatMap((scheme) => Object.keys(scheme)))].sort(),
    abilities: described['x-abilities'] ?? null,
    rate_limits: described['x-rate-limits'] ?? [],
  }
}

function judge(entry, { ported, records, routes, guards }) {
  const listed = ported.operations?.[entry.id]
  if (listed === undefined) return { state: 'not_ported' }
  if (listed.contract !== entry.hash) return { state: 'behind' }

  const evidence = { route: 'match', statuses: {} }
  const problems = []
  const mismatch = (problem) => {
    evidence.route = evidence.route === 'match' ? 'mismatch' : evidence.route
    problems.push(problem)
  }
  const routesFor = (method) =>
    (routes ?? []).filter(
      (route) => shape(route.uri) === served(entry.path) && (route.methods.length === 0 || route.methods.includes(method)),
    )

  // 2. The Go application has a route for it, with the same method and path.
  if (routes === null) {
    evidence.route = 'unknown'
    problems.push('the Go route list was not recorded: run the Go tests first')
  } else {
    const missing = entry.methods.filter((method) => routesFor(method).length === 0)
    if (missing.length > 0) {
      evidence.route = 'missing'
      problems.push(`the Go application has no route for ${missing.join(', ')} ${entry.path}`)
    }
  }
  if (entry.kind === 'contract' && evidence.route === 'match') {
    // And the same authentication, abilities and rate limits. The Go application
    // declares them in the table its routes are registered from (routes.Declared),
    // and the built application's route list must show the middleware that table
    // stands for.
    const method = entry.methods[0]
    const want = guardsOf(entry.described)
    const declared = (guards ?? []).find((row) => row.method === method && shape(row.path) === shape(entry.path))
    if (guards === null) {
      evidence.route = 'unknown'
      problems.push("the Go routes' guards were not recorded: run the Go tests first")
    } else if (declared === undefined) {
      mismatch(`the Go application declares no guards for ${method} ${entry.path}`)
    } else {
      for (const [key, what] of [
        ['authentication', 'authentication'],
        ['abilities', 'abilities'],
        ['rate_limits', 'rate limits'],
      ]) {
        const got = key === 'abilities' ? (declared[key] ?? null) : (declared[key] ?? [])
        if (canonical(got) !== canonical(want[key])) {
          mismatch(`its ${what} are ${JSON.stringify(got)} in the Go application and ${JSON.stringify(want[key])} in the contract`)
        }
      }
      const middleware = routesFor(method)[0]?.middleware ?? []
      const application = want.authentication.includes('applicationToken')
      const person = want.authentication.includes('partnerToken')
      const applicationOnly = application && !person
      const partnerOnly = person && !application
      for (const [name, wanted, what] of [
        [SIGNED_IN, want.authentication.includes('session'), 'sign-in'],
        [THROTTLE, want.rate_limits.length > 0, 'rate limit'],
        [APPLICATION, applicationOnly, 'application token'],
        [PARTNER, partnerOnly, "person's token"],
        [EITHER, applicationOnly === false && partnerOnly === false && want.authentication.includes('applicationToken'), "application's or person's token"],
      ]) {
        if (middleware.includes(name) !== wanted) {
          mismatch(`the built application's route ${wanted ? 'lacks' : 'has'} the ${what} middleware (${name})`)
        }
      }
      const other = want.authentication.filter((scheme) => !['session', 'applicationToken', 'partnerToken'].includes(scheme))
      if (other.length > 0) {
        mismatch(`this check does not know how the Go application spells ${other.join(', ')} yet`)
      }
    }
  }
  if (entry.kind === 'unlisted' && evidence.route === 'match') {
    // A route outside the contract is compared by the one thing its entry says about
    // its middleware that a client can tell: whether it has a session (`web`).
    const wanted = (entry.middleware ?? []).includes('web')
    for (const method of entry.methods) {
      const middleware = routesFor(method)[0]?.middleware ?? []
      const has = middleware.includes(SESSION) || middleware.includes(OWN_SESSION)
      if (has !== wanted) mismatch(`${method} ${entry.path} ${wanted ? 'has no session in the application and unlisted-routes.json gives it one' : 'has a session in the application and unlisted-routes.json gives it none'}`)
    }
  }

  // 3 and 4. What the tests received, and how they ended.
  const mine = records.filter((record) => record.operation === entry.id)
  const tests = new Set(mine.map((record) => record.test))
  const failed = records.filter((record) => record.operation === undefined && record.failed === true && tests.has(record.test))
  for (const test of failed) problems.push(`the test ${test.test} failed`)

  if (entry.kind === 'contract') {
    for (const record of mine) {
      const status = String(record.status)
      if (record.result === 'violation') {
        evidence.statuses[status] = 'violation'
        problems.push(`${record.test} received ${status} against the contract: ${record.detail}`)
      } else if (record.result === 'validated' && evidence.statuses[status] !== 'violation') {
        evidence.statuses[status] = 'validated'
      }
      // `refused` (a part not ported yet), `server_error` (a failure the test expected),
      // `address` (a portal address's own answer) and `matched` (below) are no statuses
      // of the contract's.
    }
    // A part of an open operation this build does not serve yet is named on the gate
    // list (`not_yet`: status, and the part). It is refused with the not-available
    // response, a test must have received that refusal, and the report says so.
    const notYet = listed.not_yet ?? {}
    const refused = mine.filter((record) => record.result === 'refused').length
    for (const status of successes(entry.described)) {
      if (notYet[status] !== undefined && evidence.statuses[status] !== undefined) {
        problems.push(`the gate list says ${status} (${notYet[status]}) is not served yet, and a test received it: remove it from not_yet`)
      } else if (notYet[status] !== undefined) {
        evidence.statuses[status] = 'not_yet'
        if (refused === 0) problems.push(`no test received the refusal of ${notYet[status]} (${status})`)
      } else if (evidence.statuses[status] === undefined) {
        evidence.statuses[status] = 'untested'
        problems.push(`no test received the documented status ${status}`)
      }
    }
    for (const status of refusals(entry.described)) {
      if (evidence.statuses[status] === undefined) problems.push(`no test received the refusal ${status}, which other software is written against`)
    }
    for (const status of Object.keys(notYet).filter((status) => !successes(entry.described).includes(status))) {
      problems.push(`the gate list's not_yet names ${status}, which is no success status of the contract's`)
    }
    if (Object.keys(notYet).length > 0) evidence.not_yet = notYet
    if (entry.described['x-schema-status'] === 'pending') {
      // Its body is not described yet, so a recorded answer stands in for
      // the schema: for each success status a test must have received an answer equal
      // to a recorded example (apps/api-go/tests/examples.go).
      const matched = new Set(mine.filter((record) => record.result === 'matched').map((record) => String(record.status)))
      const unmatched = successes(entry.described).filter((status) => evidence.statuses[status] === 'validated' && !matched.has(status))
      evidence.example = unmatched.length === 0 ? 'matched' : 'missing'
      for (const status of unmatched) {
        problems.push(`its response is not described yet and no test matched a ${status} with a recorded example`)
      }
    }
  } else {
    for (const record of mine) evidence.statuses[String(record.status)] = 'received'
    if (mine.length === 0) problems.push('no test requested it')
  }

  return problems.length === 0 ? { state: 'correct', evidence } : { state: 'wrong', evidence, problems }
}

/** The report of contracts/conformance.md. */
export function report(input, now = new Date()) {
  const rows = everything(input).map((entry) => {
    const { described, hash, methods, ...row } = entry
    const verdict = judge(entry, input)
    return {
      id: row.id,
      kind: row.kind,
      method: methods.join('|'),
      // As the contract writes it, relative to its server.
      path: entry.kind === 'contract' ? entry.path.replace(/^\/api(?=\/)/, '') : entry.path,
      domain: row.domain,
      ...verdict,
    }
  })
  const known = new Set(rows.map((row) => row.id))
  // An entry for something that no longer exists opens nothing; say so rather than hide it.
  const stale = Object.keys(input.ported.operations ?? {}).filter((id) => !known.has(id))

  // A route the application serves that neither file names is one nobody reviewed.
  const listed = new Set(everything(input).flatMap((entry) => entry.methods.map((method) => `${method} ${served(entry.path)}`)))
  const unnamed = (input.routes ?? [])
    .flatMap((route) => route.methods.filter((method) => method !== 'HEAD').map((method) => `${method} ${route.uri}`))
    .filter((route) => !UNNAMED_ON_PURPOSE.includes(route) && !listed.has(`${route.split(' ')[0]} ${shape(route.slice(route.indexOf(' ') + 1))}`))

  const totals = { correct: 0, wrong: 0, not_ported: 0, behind: 0 }
  for (const row of rows) totals[row.state]++

  return {
    generated_at: now.toISOString().replace(/\.\d+Z$/, 'Z'),
    implementation: 'go',
    totals,
    stale,
    unnamed,
    // Correct in what they serve, with a part still refused (the gate list's `not_yet`).
    partial: rows.filter((row) => row.state === 'correct' && row.evidence.not_yet !== undefined).map((row) => row.id),
    operations: rows,
  }
}

/**
 * Operations served at an earlier commit that are not correct now.
 */
export function regressions(current, earlierPorted, allowed = []) {
  const now = new Map(current.operations.map((row) => [row.id, row.state]))
  return Object.keys(earlierPorted.operations ?? {})
    .filter((id) => now.get(id) !== 'correct' && !allowed.includes(id))
    .map((id) => ({ id, state: now.get(id) ?? 'removed' }))
}

export function summary(result) {
  const lines = []
  const byDomain = new Map()
  for (const row of result.operations) {
    const domain = row.kind === 'unlisted' ? '(outside the contract)' : (row.domain ?? '(no domain)')
    const counts = byDomain.get(domain) ?? { correct: 0, wrong: 0, not_ported: 0, behind: 0 }
    counts[row.state]++
    byDomain.set(domain, counts)
  }
  const width = Math.max(...[...byDomain.keys()].map((name) => name.length), 'Total'.length)
  const line = (name, c) =>
    `${name.padEnd(width)}  ${String(c.correct).padStart(7)}  ${String(c.wrong).padStart(5)}  ${String(c.behind).padStart(6)}  ${String(c.not_ported).padStart(10)}`
  lines.push(`${''.padEnd(width)}  correct  wrong  behind  not ported`)
  for (const name of [...byDomain.keys()].sort()) lines.push(line(name, byDomain.get(name)))
  lines.push(line('Total', result.totals))
  for (const row of result.operations.filter((row) => row.state === 'wrong')) {
    lines.push('', `wrong: ${row.id} (${row.method} ${row.path})`)
    for (const problem of row.problems) lines.push(`  ${problem}`)
  }
  for (const row of result.operations.filter((row) => row.state === 'behind')) {
    lines.push('', `behind: ${row.id}: its contract changed after the API was: write its new hash in ported.json once the API follows it`)
  }
  for (const row of result.operations.filter((row) => (result.partial ?? []).includes(row.id))) {
    const parts = Object.entries(row.evidence.not_yet).map(([status, part]) => `${part} (${status})`)
    lines.push('', `partly served: ${row.id} refuses ${parts.join(', ')} until that is ported`)
  }
  for (const route of result.unnamed ?? []) {
    lines.push('', `${route} is neither in the contract nor in contracts/openapi/unlisted-routes.json`)
  }
  for (const id of result.stale) {
    lines.push('', `apps/api-go/conformance/ported.json lists ${id}, which no longer exists: remove the entry`)
  }
  return lines.join('\n')
}

/** A path a client could request: `{device}` becomes a value. */
function example(path) {
  return path.replace(/\{[^}]*\}/g, 'x1')
}

/**
 * Probes a running build. `request(method, url)` returns `{ status, body }`.
 */
export async function probe(base, input, request) {
  const health = await request('GET', base + '/health/build')
  let build
  try {
    build = JSON.parse(health.body)
  } catch {
    throw new Error(`${base}/health/build did not answer JSON (status ${health.status})`)
  }
  if (build.owner !== build.implementation) {
    throw new Error(`the ${build.implementation} build at ${base} does not own its database (owner: ${build.owner})`)
  }

  const refused = (response) => {
    if (response.status !== 501) return false
    try {
      return JSON.parse(response.body).code === NOT_AVAILABLE
    } catch {
      return false
    }
  }

  const open = new Set(
    everything(input)
      .filter((entry) => input.ported.operations?.[entry.id]?.contract === entry.hash)
      .map((entry) => entry.id),
  )
  const problems = []
  const counts = { closed: 0, open: 0, skipped: 0 }
  for (const entry of everything(input)) {
    for (const method of entry.methods) {
      const isOpen = open.has(entry.id)
      // A closed operation is refused before anything runs, so any method is safe to
      // send. An open one runs: only a read is sent without being asked for.
      if (isOpen && method !== 'GET') {
        counts.skipped++
        continue
      }
      const response = await request(method, base + example(entry.path))
      if (isOpen) {
        counts.open++
        if (refused(response)) problems.push(`${method} ${entry.path} (${entry.id}) is open and answered the not-available response`)
      } else {
        counts.closed++
        if (!refused(response)) {
          problems.push(`${method} ${entry.path} (${entry.id}) is closed and answered ${response.status} instead of the not-available response`)
        }
      }
    }
  }
  return { build, counts, problems }
}

function option(name) {
  const at = process.argv.indexOf(name)
  return at < 0 ? null : (process.argv[at + 1] ?? '')
}

async function main() {
  const argv = process.argv.slice(2)
  if (argv.includes('--hash')) {
    const ids = argv.slice(argv.indexOf('--hash') + 1).filter((id) => !id.startsWith('--'))
    const all = new Map(everything(inputs()).map((entry) => [entry.id, entry.hash]))
    for (const id of ids) {
      if (!all.has(id)) {
        console.error(`${id} is neither an operation of the contract nor a route outside it`)
        process.exitCode = 1
        continue
      }
      console.log(`${id}  ${all.get(id)}`)
    }
    return
  }

  if (argv.includes('--stack')) {
    const base = option('--stack').replace(/\/$/, '')
    const result = await probe(base, inputs(), async (method, url) => {
      const response = await fetch(url, {
        method,
        headers: { Accept: 'application/json' },
        redirect: 'manual',
      })
      return { status: response.status, body: await response.text() }
    })
    const { build, counts, problems } = result
    console.log(
      `${base}: the ${build.implementation} build, ${build.operations.open} of ${build.operations.total} operations open. ` +
        `Probed ${counts.closed} closed and ${counts.open} open; ${counts.skipped} open writes were not sent.`,
    )
    for (const problem of problems) console.error(problem)
    if (problems.length > 0) process.exitCode = 1
    return
  }

  if (argv.includes('--report')) {
    const input = inputs()
    const result = report(input)
    const target = join(root, 'apps/api-go/storage/conformance/conformance-report.json')
    mkdirSync(dirname(target), { recursive: true })
    writeFileSync(target, JSON.stringify(result, null, 2) + '\n')
    console.log(summary(result))
    console.log(`\nwrote ${target.slice(root.length + 1)}`)
    if (result.totals.correct !== result.operations.length || result.unnamed.length > 0) process.exitCode = 1

    const against = option('--against')
    if (against !== null) {
      let earlier = { operations: {} }
      try {
        earlier = JSON.parse(
          execFileSync('git', ['show', `${against}:apps/api-go/conformance/ported.json`], {
            cwd: root,
            encoding: 'utf8',
            stdio: ['ignore', 'pipe', 'ignore'],
          }),
        )
      } catch {
        // The gate list did not exist at that commit: nothing can have regressed.
      }
      const allowed = (option('--allow') ?? '').split(',').filter(Boolean)
      for (const regression of regressions(result, earlier, allowed)) {
        console.error(
          `${regression.id} was served at ${against} and is now ${regression.state}: serve it, or name it in --allow`,
        )
        process.exitCode = 1
      }
    }
    return
  }

  console.error('usage: node tooling/api-conformance.mjs --report [--against <ref> [--allow id,id]] | --stack <url> | --hash <id>...')
  process.exitCode = 2
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  await main()
}
