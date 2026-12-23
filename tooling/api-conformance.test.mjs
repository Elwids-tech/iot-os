// node --test tooling/api-conformance.test.mjs
import assert from 'node:assert/strict'
import { test } from 'node:test'

import { everything, probe, regressions, report, summary } from './api-conformance.mjs'

// What the Go application declares for the fixture's routes: nothing guards them.
const OPEN = [
  { method: 'GET', path: '/api/v1/status', authentication: [], abilities: null, rate_limits: [] },
  { method: 'GET', path: '/api/v1/things/{uuid}', authentication: [], abilities: null, rate_limits: [] },
  { method: 'DELETE', path: '/api/v1/things/{uuid}', authentication: [], abilities: null, rate_limits: [] },
]
const SIGNED_IN = 'app/domain/authentication.Required'
const THROTTLE = 'app/support/api.Throttle'
const APPLICATION = 'app/domain/integrations.Token'
const PARTNER = 'app/domain/integrations.Partner'
const EITHER = 'app/domain/integrations.Either'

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
  const input = { document, directory: null, unlisted, ported: { version: 1, operations: {} }, records: [], routes: [], guards: OPEN }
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

test('sign-in: the Go application must declare it and its route must carry it', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'things.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/things/{thing}', middleware: [] }]
  input.records = [{ test: 'T', operation: 'things.show', status: 200, result: 'validated' }]

  let row = state(report(input), 'things.show')
  assert.equal(row.state, 'wrong')
  assert.equal(row.evidence.route, 'mismatch')
  assert.match(row.problems[0], /its authentication are \[\] in the Go application and \["session"\] in the contract/)

  // Declared, and not on the route the application was built with.
  input.guards = OPEN.map((guard) => (guard.method === 'GET' && guard.path.includes('things') ? { ...guard, authentication: ['session'] } : guard))
  row = state(report(input), 'things.show')
  assert.deepEqual(row.problems, [`the built application's route lacks the sign-in middleware (${SIGNED_IN})`])

  input.routes[0].middleware = [SIGNED_IN]
  assert.equal(state(report(input), 'things.show').state, 'correct')
})

test('sign-in: a route that asks for it where the contract does not is wrong', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status', middleware: [SIGNED_IN] }]
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]

  assert.deepEqual(state(report(input), 'status.show').problems, [
    `the built application's route has the sign-in middleware (${SIGNED_IN})`,
  ])
})

test('rate limits: compared whatever their order, and the route must carry the limiter', () => {
  const { input, hashes } = fixture()
  const limits = [
    { limit: 5, per: 'minute', key: 'email+ip', name: 'login' },
    { limit: 30, per: 'minute', key: 'ip', name: 'login' },
  ]
  input.document.paths['/v1/status'].get['x-rate-limits'] = limits
  Object.assign(hashes, Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash])))
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status', middleware: [THROTTLE] }]
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]

  assert.match(state(report(input), 'status.show').problems[0], /its rate limits are \[\] in the Go application/)

  const declare = (rate_limits) => (input.guards = OPEN.map((guard) => (guard.path.endsWith('/status') ? { ...guard, rate_limits } : guard)))
  declare([{ ...limits[0], limit: 6 }, limits[1]])
  assert.equal(state(report(input), 'status.show').state, 'wrong')

  declare([{ name: 'login', key: 'ip', per: 'minute', limit: 30 }, limits[0]])
  assert.equal(state(report(input), 'status.show').state, 'correct')

  input.routes[0].middleware = []
  assert.deepEqual(state(report(input), 'status.show').problems, [
    `the built application's route lacks the rate limit middleware (${THROTTLE})`,
  ])
})

test('a token this check cannot compare yet keeps an operation from being correct', () => {
  const { input, hashes } = fixture()
  input.document.paths['/v1/status'].get.security = [{ token: [] }]
  input.document.paths['/v1/status'].get['x-abilities'] = { token: ['read'] }
  Object.assign(hashes, Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash])))
  port(input, hashes, 'status.show')
  input.guards = OPEN.map((guard) => (guard.path.endsWith('/status') ? { ...guard, authentication: ['token'], abilities: { token: ['read'] } } : guard))
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status', middleware: [] }]
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]

  assert.deepEqual(state(report(input), 'status.show').problems, [
    'this check does not know how the Go application spells token yet',
  ])
})

test('an application token: its abilities are compared and the route must carry the guard', () => {
  const { input, hashes } = fixture()
  input.document.paths['/v1/status'].get.security = [{ applicationToken: [] }]
  input.document.paths['/v1/status'].get['x-abilities'] = { all: ['devices:read'] }
  Object.assign(hashes, Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash])))
  port(input, hashes, 'status.show')
  const declare = (abilities) =>
    (input.guards = OPEN.map((guard) => (guard.path.endsWith('/status') ? { ...guard, authentication: ['applicationToken'], abilities } : guard)))
  declare({ all: ['devices:read'] })
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status', middleware: [APPLICATION] }]
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]
  assert.equal(state(report(input), 'status.show').state, 'correct')

  declare({ all: ['alerts:read'] })
  assert.match(state(report(input), 'status.show').problems[0], /its abilities are/)

  declare({ all: ['devices:read'] })
  input.routes[0].middleware = []
  assert.deepEqual(state(report(input), 'status.show').problems, [
    `the built application's route lacks the application token middleware (${APPLICATION})`,
  ])
})

test("a person's token: the route must carry the partner guard, and only a route the contract gives one", () => {
  const { input, hashes } = fixture()
  input.document.paths['/v1/status'].get.security = [{ partnerToken: [] }]
  Object.assign(hashes, Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash])))
  port(input, hashes, 'status.show')
  input.guards = OPEN.map((guard) => (guard.path.endsWith('/status') ? { ...guard, authentication: ['partnerToken'] } : guard))
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status', middleware: [PARTNER] }]
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]
  assert.equal(state(report(input), 'status.show').state, 'correct')

  input.routes[0].middleware = []
  assert.deepEqual(state(report(input), 'status.show').problems, [
    `the built application's route lacks the person's token middleware (${PARTNER})`,
  ])

  input.document.paths['/v1/status'].get.security = []
  Object.assign(hashes, Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash])))
  port(input, hashes, 'status.show')
  input.guards = OPEN
  input.routes[0].middleware = [PARTNER]
  assert.deepEqual(state(report(input), 'status.show').problems, [
    `the built application's route has the person's token middleware (${PARTNER})`,
  ])
})

test("either token: an operation that takes an application's or a person's carries the one guard that takes both", () => {
  const { input, hashes } = fixture()
  input.document.paths['/v1/status'].get.security = [{ applicationToken: [] }, { partnerToken: [] }]
  Object.assign(hashes, Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash])))
  port(input, hashes, 'status.show')
  input.guards = OPEN.map((guard) => (guard.path.endsWith('/status') ? { ...guard, authentication: ['applicationToken', 'partnerToken'] } : guard))
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status', middleware: [EITHER] }]
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]
  assert.equal(state(report(input), 'status.show').state, 'correct')

  input.routes[0].middleware = [APPLICATION, PARTNER]
  assert.deepEqual(state(report(input), 'status.show').problems, [
    `the built application's route has the application token middleware (${APPLICATION})`,
    `the built application's route has the person's token middleware (${PARTNER})`,
    `the built application's route lacks the application's or person's token middleware (${EITHER})`,
  ])
})

test('an integration operation: a test must have received each refusal it is written against', () => {
  const { input } = fixture()
  Object.assign(input.document.paths['/v1/status'].get, {
    'x-audience': 'integration',
    parameters: [{ name: 'at', in: 'query', required: true, schema: { type: 'string' } }],
  })
  const hashes = Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash]))
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status', middleware: [] }]
  const received = (status) => ({ test: 'T', operation: 'status.show', status, result: 'validated' })
  input.records = [received(200), received(401), received(404)]

  assert.deepEqual(state(report(input), 'status.show').problems, [
    'no test received the refusal 403, which other software is written against',
    'no test received the refusal 422, which other software is written against',
  ])

  input.records.push(received(403), received(422))
  assert.equal(state(report(input), 'status.show').state, 'correct')
})

test('a route in neither the contract nor the list beside it is named', () => {
  const { input } = fixture()
  input.routes = [
    { methods: ['GET', 'HEAD'], uri: '/up', middleware: [] },
    { methods: ['GET', 'HEAD'], uri: '/api/v1/things/{id}', middleware: [] },
    { methods: ['POST'], uri: '/api/v1/things', middleware: [] },
    { methods: ['GET'], uri: '/api/{fallback...}', middleware: [] },
  ]
  const result = report(input)

  assert.deepEqual(result.unnamed, ['POST /api/v1/things'])
  assert.match(summary(result), /POST \/api\/v1\/things is neither in the contract nor in/)
})

test('without the recorded guards no operation of the contract is correct', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  input.guards = null
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status' }]
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]

  assert.match(state(report(input), 'status.show').problems[0], /guards were not recorded: run the Go tests first/)
})

test('a refusal, an expected failure and a match are no statuses of the contract', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status' }]
  input.records = [
    { test: 'T', operation: 'status.show', status: 200, result: 'validated' },
    { test: 'T', operation: 'status.show', status: 200, result: 'matched' },
    { test: 'T', operation: 'status.show', status: 501, result: 'refused' },
    { test: 'T', operation: 'status.show', status: 500, result: 'server_error' },
  ]

  const row = state(report(input), 'status.show')

  assert.equal(row.state, 'correct')
  assert.deepEqual(row.evidence.statuses, { 200: 'validated' })
})

test('wrong: a response that is not described yet must have matched a recorded example', () => {
  const { input, hashes } = fixture()
  input.document.paths['/v1/status'].get['x-schema-status'] = 'pending'
  Object.assign(hashes, Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash])))
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status' }]
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]

  const row = state(report(input), 'status.show')
  assert.equal(row.evidence.example, 'missing')
  assert.match(row.problems[0], /no test matched a 200 with a recorded example/)

  input.records.push({ test: 'T', operation: 'status.show', status: 200, result: 'matched' })
  assert.equal(state(report(input), 'status.show').state, 'correct')
  assert.equal(state(report(input), 'status.show').evidence.example, 'matched')
})

test('a route outside the contract has a session where unlisted-routes.json gives it one', () => {
  const { input } = fixture()
  input.unlisted.push({ id: 'cookie', name: 'cookie', methods: ['GET', 'HEAD'], path: '/cookie', where: {}, middleware: ['web'] })
  const hashes = Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash]))
  port(input, hashes, 'cookie', 'GET /up')
  input.routes = [
    { methods: ['GET', 'HEAD'], uri: '/cookie', middleware: [] },
    { methods: ['GET', 'HEAD'], uri: '/up', middleware: ['go.laravel.com/middleware.StartSession'] },
  ]
  input.records = [
    { test: 'T', operation: 'cookie', kind: 'unlisted', status: 204, result: 'unchecked' },
    { test: 'T', operation: 'GET /up', kind: 'unlisted', status: 200, result: 'unchecked' },
  ]

  assert.match(state(report(input), 'cookie').problems[0], /GET \/cookie has no session in the application and unlisted-routes\.json gives it one/)
  assert.match(state(report(input), 'GET /up').problems[0], /has a session in the application and unlisted-routes\.json gives it none/)

  input.routes[0].middleware = ['go.laravel.com/middleware.StartSession']
  input.routes[1].middleware = []
  assert.equal(state(report(input), 'cookie').state, 'correct')
  assert.equal(state(report(input), 'GET /up').state, 'correct')
})

test('a part not served yet: named on the gate list, refused in a test, and reported', () => {
  const { input, hashes } = fixture()
  input.document.paths['/v1/status'].get.responses[202] = { description: 'another step' }
  Object.assign(hashes, Object.fromEntries(everything(input).map((entry) => [entry.id, entry.hash])))
  port(input, hashes, 'status.show')
  input.routes = [{ methods: ['GET'], uri: '/api/v1/status' }]
  input.records = [{ test: 'T', operation: 'status.show', status: 200, result: 'validated' }]

  assert.deepEqual(state(report(input), 'status.show').problems, ['no test received the documented status 202'])

  input.ported.operations['status.show'].not_yet = { 202: 'another step' }
  assert.deepEqual(state(report(input), 'status.show').problems, ['no test received the refusal of another step (202)'])

  input.records.push({ test: 'T', operation: 'status.show', status: 501, result: 'refused' })
  const result = report(input)
  assert.equal(state(result, 'status.show').state, 'correct')
  assert.deepEqual(state(result, 'status.show').evidence.statuses, { 200: 'validated', 202: 'not_yet' })
  assert.deepEqual(result.partial, ['status.show'])
  assert.match(summary(result), /partly served: status\.show refuses another step \(202\) until that is ported/)

  // Once it is served, the entry must say so.
  input.records.push({ test: 'T', operation: 'status.show', status: 202, result: 'validated' })
  assert.match(state(report(input), 'status.show').problems[0], /remove it from not_yet/)

  input.ported.operations['status.show'].not_yet = { 404: 'nothing' }
  assert.match(state(report(input), 'status.show').problems.join(' '), /names 404, which is no success status/)
})

test('behind: the contract changed after it was ported', () => {
  const { input, hashes } = fixture()
  port(input, hashes, 'status.show')
  input.document.paths['/v1/status'].get.responses[200].description = 'changed'

  const result = report(input)

  assert.equal(state(result, 'status.show').state, 'behind')
  assert.equal(result.totals.behind, 1)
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

test('regressions: served before and not correct now, unless allowed', () => {
  const { input, hashes } = fixture()
  const earlier = { operations: { 'status.show': { contract: hashes['status.show'] }, 'things.gone': { contract: 'x' } } }

  const found = regressions(report(input), earlier)

  assert.deepEqual(found, [
    { id: 'status.show', state: 'not_ported' },
    { id: 'things.gone', state: 'removed' },
  ])
  assert.deepEqual(regressions(report(input), earlier, ['status.show', 'things.gone']), [])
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

test('probing a build that does not own its database stops', async () => {
  const { input } = fixture()
  const request = async () => ({
    status: 503,
    body: JSON.stringify({ implementation: 'go', owner: 'php', operations: { open: 0, total: 3 } }),
  })

  await assert.rejects(probe('http://go.test', input, request), /does not own its database \(owner: php\)/)
})
