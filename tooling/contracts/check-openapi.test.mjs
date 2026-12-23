import assert from 'node:assert/strict'
import { test } from 'node:test'

import { encode, openParts, ordered, problems } from './check-openapi.mjs'

const json = (schema) => ({ description: 'ok', content: { 'application/json': { schema } } })
const document = (operation = {}) => ({
  openapi: '3.1.0',
  paths: {
    '/v1/things': {
      get: { operationId: 'things', 'x-audience': 'portal', security: [{ session: [] }], responses: { 200: json({ $ref: '#/components/schemas/Thing' }) }, ...operation },
    },
  },
  components: {
    securitySchemes: { session: { type: 'http' } },
    schemas: { Thing: { type: 'object', properties: { name: { type: 'string' }, parent: { $ref: '#/components/schemas/Thing' } } } },
  },
})

test('a complete document has no problems, a schema that refers to itself included', () => {
  assert.deepEqual(problems(document()), [])
})

test('what an operation lacks is named', () => {
  assert.deepEqual(problems(document({ operationId: undefined, 'x-audience': undefined, security: [{ card: [] }] })), [
    'GET /v1/things has no operationId',
    'GET /v1/things has no x-audience',
    'GET /v1/things uses the security scheme card, which is not defined',
  ])
  const twice = document()
  twice.paths['/v1/others'] = twice.paths['/v1/things']
  assert.deepEqual(problems(twice), ['GET /v1/others has the operationId of GET /v1/things: things'])
})

test('a reference to nothing is named, before anything follows it', () => {
  assert.deepEqual(problems(document({ responses: { 200: json({ $ref: '#/components/schemas/Gone' }) } })), ['#/components/schemas/Gone is referenced and not defined'])
  assert.deepEqual(problems(document({ responses: { 200: json({ $ref: '../events/v9/gone.schema.json#/a' }) } }), { directory: import.meta.dirname }), [
    '../events/v9/gone.schema.json#/a is referenced and there is no such file',
  ])
})

test('an open schema is found at any depth', () => {
  const open = (schema) => openParts(schema, document())
  assert.deepEqual(open({}), ['/'])
  assert.deepEqual(open({ description: 'anything' }), ['/'])
  assert.deepEqual(open({ type: 'object' }), ['/'])
  assert.deepEqual(open({ type: ['array', 'null'] }), ['/'])
  assert.deepEqual(open({ type: 'object', properties: { list: { type: 'array', items: {} }, either: { oneOf: [{ type: 'object' }, { type: 'null' }] } } }), ['/list/*', '/either'])
  assert.deepEqual(open({ type: 'object', additionalProperties: { type: 'string' } }), [])
  assert.deepEqual(open({ $ref: '../events/v1/x.schema.json' }), [])
})

test('an open success body is refused, an open error body is not', () => {
  assert.deepEqual(problems(document({ responses: { 200: json({ type: 'object' }), 422: json({}) } })), ['GET /v1/things 200 application/json: / is not described'])
})

test('an operation may stay pending and may not become it', () => {
  const pending = document({ 'x-schema-status': 'pending', responses: { 200: json({}) } })
  assert.deepEqual(problems(pending), [])
  assert.deepEqual(problems(pending, { base: pending }), [])
  assert.match(problems(pending, { base: document() })[0], /^GET \/v1\/things is marked x-schema-status: pending, and was not at the base commit/)
})

test('the order is by path, method, status and component, whatever order it was written in', () => {
  const text = encode(
    ordered({
      components: { schemas: { B: {}, A: {} }, parameters: {} },
      paths: { '/b': {}, '/a': { delete: { responses: { 404: {}, 204: {} } }, post: {}, parameters: [], get: {} } },
      info: {},
      openapi: '3.1.0',
    }),
  )
  assert.deepEqual(text.match(/"[^"]+"(?=:)/g).map((key) => key.slice(1, -1)), [
    'openapi', 'info', 'paths', '/a', 'get', 'post', 'delete', 'responses', '204', '404', 'parameters', '/b', 'components', 'parameters', 'schemas', 'A', 'B',
  ])
})
