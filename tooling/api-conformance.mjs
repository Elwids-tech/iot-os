#!/usr/bin/env node
// The progress check of the Go build of the API (spec 041, FR-018, SC-002;
// specs/041-laravel-go-api/contracts/conformance.md).
//
// It answers one question for every operation of the public contract and every route
// the PHP application serves outside it: does the Go build serve it correctly?
//
//   node tooling/api-conformance.mjs --report
//       Join the contract, the routes outside it, the gate list and what the Go tests
//       recorded; write apps/api-go/storage/conformance/conformance-report.json and
//       print a summary. Exit 1 when any operation is wrong. Run the Go tests first.
//   node tooling/api-conformance.mjs --report --against origin/main [--allow id,id] [--allow-behind]
//       Also fail when an operation on the gate list at that commit is no longer
//       correct, unless it is allowed by name. --allow-behind lets through the ones
//       whose contract moved: they are closed, not wrong, and CI uses it so that a
//       change to the PHP application never fails the next change to this one.
//   node tooling/api-conformance.mjs --stack http://127.0.0.1:8001
//       Ask a running build what it serves and probe it: a closed operation must
//       answer the not-available response, an open one anything else.
//   node tooling/api-conformance.mjs --skip-filter
//       Print the `go test -skip` pattern for the tests of operations that are behind.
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
  if (existsSync(recorded)) {
    for (const name of readdirSync(recorded).sort()) {
      if (name.endsWith('.jsonl')) {
        for (const line of readFileSync(join(recorded, name), 'utf8').split('\n')) {
          if (line.trim() !== '') records.push(JSON.parse(line))
        }
      }
    }
    if (existsSync(join(recorded, 'routes.json'))) routes = json(join(recorded, 'routes.json'))
  }

  const examples = join(application, 'tests/testdata/php')
  return {
    document: json(join(openapi, 'openapi.json')),
    directory: openapi,
    unlisted: json(join(openapi, 'unlisted-routes.json')).routes,
    ported: json(join(application, 'conformance/ported.json')),
    records,
    routes,
    examples: existsSync(examples) ? readdirSync(examples) : [],
  }
}

/** `/v1/devices/{device}` and `/v1/devices/{uuid}` are the same route. */
function shape(path) {
  return path.replace(/\{[^}]*\}/g, '{}').replace(/\/$/, '') || '/'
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
    all.push({ id: route.id, kind: 'unlisted', methods: route.methods, path: route.path, domain: null, hash: routeHash(route) })
  }
  return all
}

/** The success statuses an operation documents. */
function successes(described) {
  return Object.keys(described.responses ?? {}).filter((status) => /^2\d\d$/.test(status))
}

function judge(entry, { ported, records, routes, examples }) {
  const listed = ported.operations?.[entry.id]
  if (listed === undefined) return { state: 'not_ported' }
  if (listed.contract !== entry.hash) return { state: 'behind' }

  const evidence = { route: 'match', statuses: {} }
  const problems = []

  // 2. The Go application has a route for it, with the same method and path.
  if (routes === null) {
    evidence.route = 'unknown'
    problems.push('the Go route list was not recorded: run the Go tests first')
  } else {
    const missing = entry.methods.filter(
      (method) =>
        !routes.some(
          (route) => shape(route.uri) === shape(entry.path) && (route.methods.length === 0 || route.methods.includes(method)),
        ),
    )
    if (missing.length > 0) {
      evidence.route = 'missing'
      problems.push(`the Go application has no route for ${missing.join(', ')} ${entry.path}`)
    }
  }
  if (entry.kind === 'contract') {
    // Authentication, abilities and rate limits are compared from the phase that ports
    // the first operation needing them; until this table knows how the Go application
    // spells one, an operation that needs it cannot be called correct.
    const security = entry.described.security ?? []
    const needs = [
      security.length > 0 ? 'authentication' : null,
      entry.described['x-abilities'] ? 'abilities' : null,
      entry.described['x-rate-limits'] ? 'rate limits' : null,
    ].filter(Boolean)
    if (needs.length > 0) {
      evidence.route = evidence.route === 'match' ? 'unverified' : evidence.route
      problems.push(`the route's ${needs.join(', ')} cannot be compared with the contract yet`)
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
      } else if (evidence.statuses[status] !== 'violation') {
        evidence.statuses[status] = 'validated'
      }
    }
    for (const status of successes(entry.described)) {
      if (evidence.statuses[status] === undefined) {
        evidence.statuses[status] = 'untested'
        problems.push(`no test received the documented status ${status}`)
      }
    }
    if (entry.described['x-schema-status'] === 'pending') {
      // Its body is not described yet, so a recorded PHP example stands in for the schema.
      evidence.example = examples.includes(`${entry.id}.json`) ? 'present' : 'missing'
      if (evidence.example === 'missing') {
        problems.push(`its response is not described yet and apps/api-go/tests/testdata/php/${entry.id}.json is missing`)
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

  const totals = { correct: 0, wrong: 0, not_ported: 0, behind: 0 }
  for (const row of rows) totals[row.state]++

  return {
    generated_at: now.toISOString().replace(/\.\d+Z$/, 'Z'),
    implementation: 'go',
    totals,
    stale,
    operations: rows,
  }
}

/**
 * Operations on the gate list at an earlier commit that are not correct now.
 */
export function regressions(current, earlierPorted, allowed = [], allowBehind = false) {
  const now = new Map(current.operations.map((row) => [row.id, row.state]))
  return Object.keys(earlierPorted.operations ?? {})
    .filter((id) => now.get(id) !== 'correct' && !allowed.includes(id))
    .filter((id) => !(allowBehind && now.get(id) === 'behind'))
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
    lines.push('', `behind: ${row.id}: its contract changed after it was ported; it is closed until it is caught up`)
  }
  for (const id of result.stale) {
    lines.push('', `apps/api-go/conformance/ported.json lists ${id}, which no longer exists: remove the entry`)
  }
  return lines.join('\n')
}

/** `Test_v1_me_` for `v1.me`: how a ported operation's tests are named. */
export function testPrefix(id) {
  return 'Test_' + id.replace(/[^A-Za-z0-9]+/g, '_').replace(/^_+|_+$/g, '') + '_'
}

/** The `go test -skip` pattern for operations that are behind, or '' for none. */
export function skipFilter(result) {
  const behind = result.operations.filter((row) => row.state === 'behind').map((row) => testPrefix(row.id))
  return behind.length === 0 ? '' : `^(${behind.join('|')})`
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
    build.implementation === 'go'
      ? everything(input)
          .filter((entry) => input.ported.operations?.[entry.id]?.contract === entry.hash)
          .map((entry) => entry.id)
      : everything(input).map((entry) => entry.id),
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
  if (build.implementation !== 'go' && build.operations.open !== build.operations.total) {
    problems.push(`the ${build.implementation} build reports ${build.operations.open} of ${build.operations.total} operations open`)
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

  if (argv.includes('--report') || argv.includes('--skip-filter')) {
    const input = inputs()
    const result = report(input)
    if (argv.includes('--skip-filter')) {
      console.log(skipFilter(result))
      return
    }
    const target = join(root, 'apps/api-go/storage/conformance/conformance-report.json')
    mkdirSync(dirname(target), { recursive: true })
    writeFileSync(target, JSON.stringify(result, null, 2) + '\n')
    console.log(summary(result))
    console.log(`\nwrote ${target.slice(root.length + 1)}`)
    if (result.totals.wrong > 0) process.exitCode = 1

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
      for (const regression of regressions(result, earlier, allowed, argv.includes('--allow-behind'))) {
        console.error(
          `${regression.id} was on the gate list at ${against} and is now ${regression.state}: catch it up, or name it in --allow`,
        )
        process.exitCode = 1
      }
    }
    return
  }

  console.error('usage: node tooling/api-conformance.mjs --report [--against <ref> [--allow id,id] [--allow-behind]] | --stack <url> | --skip-filter | --hash <id>...')
  process.exitCode = 2
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  await main()
}
