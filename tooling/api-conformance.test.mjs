// node --test tooling/api-conformance.test.mjs
import assert from 'node:assert/strict'
import { test } from 'node:test'

import { everything, probe, regressions, report, skipFilter, summary, testPrefix } from './api-conformance.mjs'

// A contract of three operations and one route outside it.
function fixture() {
  const document = {
    openapi: '3.1.0',
    servers: [{ url: '/api' }],
    paths: {
      '/v1/status': {
        get: {
          operationId: 'status.show',
          tags: ['Status'],
          security: [],
          responses: { 200: { description: 'ok' }, 404: { description: 'gone' } },
        },
      },
      '/v1/things/{thing}': {
        get: {
          operationId: 'things.show',
          tags: ['Things'],
          security: [{ session: [] }],
          responses: { 200: { description: 'ok' } },
        },
        delete: { operationId: 'things.destroy', tags: ['Things'], security: [], responses: { 204: { description: 'gone' } } },
      },
    },
  }
  const unlisted = [{ id: 'GET /up', name: null, methods: ['GET'], path: '/up', where: {}, middleware: [] }]
  const input = { document, directory: null, unlisted, ported: { version: 1, operations: {} }, records: [], routes: [], examples: [] }
  const hashes = Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash]))

  return { input, hashes }
}

const port = (input, hashes, ...ids) => {
  for (const id of ids) input.ported.operations[id] = { contract: hashes[id], ported_in: '1' }
}
const state = (result, id) => result.operations.find((row) => row.id === id)

test('nothing ported: every operation and route is not ported', () => {
  const { input } = fixture()

  const result = report(input)

  assert.deepEqual(result.totals, { correct: 0, wrong: 0, not_ported: 4, behind: 0 })
  assert.deepEqual(
    result.operations.map((row) => [row.id, row.kind, row.method, row.path]),
    [
      ['status.show', 'contract', 'GET', '/v1/status'],
      ['things.destroy', 'contract', 'DELETE', '/v1/things/{thing}'],
      ['things.show', 'contract', 'GET', '/v1/things/{thing}'],
      ['GET /up', 'unlisted', 'GET', '/up'],
    ],
  )
})

test('correct: listed with the current hash, a route, each success status validated, no failed test', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET', 'HEAD'], uri: '/api/v1/status' }]
  input.records = [
    { test: 'Test_status_show_answers', operation: 'status.show', kind: 'contract', status: 200, result: 'validated' },
    { test: 'Test_status_show_answers', failed: false },
  ]

  const row = state(report(input), 'status.show')

  assert.equal(row.state, 'correct')
  assert.deepEqual(row.evidence, { route: 'match', statuses: { 200: 'validated' } })
})

test('wrong: a response against the contract', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status' }]
  input.records = [
    { test: 'T', operation: 'status.show', status: 200, result: 'validated' },
    { test: 'U', operation: 'status.show', status: 200, result: 'violation', detail: 'at /name: missing' },
  ]

  const row = state(report(input), 'status.show')

  assert.equal(row.state, 'wrong')
  assert.equal(row.evidence.statuses[200], 'violation')
  assert.match(row.problems.join('\n'), /U received 200 against the contract: at \/name: missing/)
})

test('wrong: a documented success status no test received', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status' }]
  input.records = [{ test: 'T', operation: 'status.show', status: 404, result: 'validated' }]

  const row = state(report(input), 'status.show')

  assert.equal(row.state, 'wrong')
  assert.deepEqual(row.evidence.statuses, { 404: 'validated', 200: 'untested' })
})

test('wrong: a test that requested it failed', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status' }]
  input.records = [
    { test: 'T', operation: 'status.show', status: 200, result: 'validated' },
    { test: 'T', failed: true },
    { test: 'Other', failed: true },
  ]

  const row = state(report(input), 'status.show')

  assert.equal(row.state, 'wrong')
  assert.deepEqual(row.problems, ['the test T failed'])
})

test('wrong: no Go route, or a route for another method', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'things.destroy')
  input.routes = [{ methods: ['GET', 'HEAD'], uri: '/api/v1/things/{uuid}' }]
  input.records = [{ test: 'T', operation: 'things.destroy', status: 204, result: 'validated' }]

  const row = state(report(input), 'things.destroy')

  assert.equal(row.state, 'wrong')
  assert.equal(row.evidence.route, 'missing')

  // The parameter's name is the application's own business.
  input.routes = [{ methods: ['DELETE'], uri: '/api/v1/things/{uuid}' }]
  assert.equal(state(report(input), 'things.destroy').state, 'correct')
})

test('wrong: an operation that needs sign-in cannot be called correct before that is compared', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'things.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/things/{thing}' }]
  input.records = [{ test: 'T', operation: 'things.show', status: 200, result: 'validated' }]

  const row = state(report(input), 'things.show')

  assert.equal(row.state, 'wrong')
  assert.equal(row.evidence.route, 'unverified')
  assert.match(row.problems[0], /authentication cannot be compared/)
})

test('wrong: a response that is not described yet needs a recorded PHP example', () => {
  const { input, hashes } = fixture()
  input.document.paths['/v1/status'].get['x-schema-status'] = 'pending'
  Object.assign(hashes, Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash])))
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status' }]
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]

  assert.equal(state(report(input), 'status.show').evidence.example, 'missing')
  input.examples = ['status.show.json']
  assert.equal(state(report(input), 'status.show').state, 'correct')
})

test('behind: the contract changed after it was ported', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  input.document.paths['/v1/status'].get.responses[200].description = 'changed'

  const result = report(input)

  assert.equal(state(result, 'status.show').state, 'behind')
  assert.equal(result.totals.behind, 1)
  assert.equal(skipFilter(result), '^(Test_status_show_)')
  assert.match(summary(result), /behind: status\.show/)
})

test('a route outside the contract is correct when it has a route and a test requested it', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'GET /up')
  input.routes = [{ methods: ['GET', 'HEAD'], uri: '/up' }]

  assert.deepEqual(state(report(input), 'GET /up').problems, ['no test requested it'])

  input.records = [{ test: 'T', operation: 'GET /up', kind: 'unlisted', status: 200, result: 'unchecked' }]
  const row = state(report(input), 'GET /up')
  assert.equal(row.state, 'correct')
  assert.deepEqual(row.evidence.statuses, { 200: 'received' })
})

test('an entry for something that no longer exists is reported and opens nothing', () => {
  const { input } = fixture()
  input.ported.operations['things.removed'] = { contract: 'sha256:0', ported_in: '1' }

  const result = report(input)

  assert.deepEqual(result.stale, ['things.removed'])
  assert.equal(result.totals.correct, 0)
  assert.match(summary(result), /lists things\.removed, which no longer exists/)
})

test('without the recorded route list nothing is correct', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  input.routes = null
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]

  const row = state(report(input), 'status.show')

  assert.equal(row.state, 'wrong')
  assert.match(row.problems[0], /run the Go tests first/)
})

test('regressions: on the gate list before and not correct now, unless allowed', () => {
  const { input, hashes } = fixture()
  const earlier = { operations: { 'status.show': { contract: hashes['status.show'] }, 'things.gone': { contract: 'x' } } }

  const found = regressions(report(input), earlier)

  assert.deepEqual(found, [
    { id: 'status.show', state: 'not_ported' },
    { id: 'things.gone', state: 'removed' },
  ])
  assert.deepEqual(regressions(report(input), earlier, ['status.show', 'things.gone']), [])
})

test('regressions: an operation whose contract moved can be let through', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  const earlier = structuredClone(input.ported)
  input.document.paths['/v1/status'].get.responses[200].description = 'changed'

  assert.deepEqual(regressions(report(input), earlier), [{ id: 'status.show', state: 'behind' }])
  assert.deepEqual(regressions(report(input), earlier, [], true), [])
})

test('the summary counts by domain and explains what is wrong', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')

  const text = summary(report(input))

  assert.match(text, /Status\s+0\s+1\s+0\s+0/)
  assert.match(text, /Things\s+0\s+0\s+0\s+2/)
  assert.match(text, /\(outside the contract\)\s+0\s+0\s+0\s+1/)
  assert.match(text, /wrong: status\.show \(GET \/v1\/status\)/)
})

test('a test name comes from the operation id', () => {
  assert.equal(testPrefix('v1.me.two-step.store'), 'Test_v1_me_two_step_store_')
  assert.equal(testPrefix('GET /health/build'), 'Test_GET_health_build_')
})

const notAvailable = { status: 501, body: JSON.stringify({ code: 'not_available_in_this_build' }) }

test('probing a Go build: closed operations are refused, open ones are not', async () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show', 'things.destroy')
  const sent = []
  const request = async (method, url) => {
    sent.push(`${method} ${url}`)
    if (url.endsWith('/health/build')) {
      return { status: 200, body: JSON.stringify({ implementation: 'go', owner: 'go', operations: { open: 2, total: 3 } }) }
    }
    return url.endsWith('/api/v1/status') ? { status: 200, body: '{}' } : notAvailable
  }

  const result = await probe('http://go.test', input, request)

  assert.deepEqual(result.problems, [])
  // The open DELETE is not sent; the closed GETs are, with a value for the parameter.
  assert.deepEqual(result.counts, { closed: 2, open: 1, skipped: 1 })
  assert.ok(sent.includes('GET http://go.test/api/v1/things/x1'))
  assert.ok(!sent.some((line) => line.startsWith('DELETE')))
})

test('probing a Go build: a closed operation that answers, and an open one that is refused', async () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  const request = async (method, url) => {
    if (url.endsWith('/health/build')) {
      return { status: 200, body: JSON.stringify({ implementation: 'go', owner: 'go', operations: { open: 1, total: 3 } }) }
    }
    return url.endsWith('/api/v1/status') ? notAvailable : { status: 404, body: '{}' }
  }

  const result = await probe('http://go.test', input, request)

  assert.equal(result.problems.length, 4)
  assert.match(result.problems.join('\n'), /status\.show\) is open and answered the not-available response/)
  assert.match(result.problems.join('\n'), /things\.destroy\) is closed and answered 404/)
})

test('probing a PHP build: nothing is closed, and only reads are sent', async () => {
  const { input } = fixture()
  const sent = []
  const request = async (method, url) => {
    sent.push(method)
    if (url.endsWith('/health/build')) {
      return { status: 200, body: JSON.stringify({ implementation: 'php', owner: 'php', operations: { open: 3, total: 3 } }) }
    }
    return { status: 401, body: '{"message":"Unauthenticated."}' }
  }

  const result = await probe('http://php.test', input, request)

  assert.deepEqual(result.problems, [])
  assert.deepEqual(result.counts, { closed: 0, open: 3, skipped: 1 })
  assert.ok(sent.every((method) => method === 'GET'))
})

test('probing a build that does not own its database stops', async () => {
  const { input } = fixture()
  const request = async () => ({
    status: 503,
    body: JSON.stringify({ implementation: 'go', owner: 'php', operations: { open: 0, total: 3 } }),
  })

  await assert.rejects(probe('http://go.test', input, request), /does not own its database \(owner: php\)/)
})
