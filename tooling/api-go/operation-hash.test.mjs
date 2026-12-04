// node --test tooling/api-go/
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

import { canonical, operationHash, operations, resolved, routeHash } from './operation-hash.mjs'

const directory = fileURLToPath(new URL('./testdata/operation-hash/', import.meta.url))
const read = (name) => JSON.parse(readFileSync(new URL(`./testdata/operation-hash/${name}`, import.meta.url), 'utf8'))
const fixture = () => read('openapi.json')
const expected = read('expected.json')

test('the fixture gives the recorded hashes', () => {
  // A change here closes every operation on the gate list: change the definition on
  // purpose, with the list refreshed in the same pull request, or not at all.
  assert.deepEqual(Object.fromEntries(operations(fixture(), directory).map((o) => [o.id, o.hash])), expected.operations)
  assert.equal(
    routeHash({ methods: ['GET'], path: '/sanctum/csrf-cookie', where: {}, middleware: ['web'] }),
    expected.route,
  )
  assert.equal(
    routeHash({ methods: ['GET'], path: '/storage/{path}', where: { path: '.*' }, middleware: [] }),
    expected.rest,
  )
})

test('the order of keys does not matter and the order of items does', () => {
  assert.equal(canonical({ b: 1, a: [2, { d: 3, c: 4 }] }), '{"a":[2,{"c":4,"d":3}],"b":1}')
  assert.notEqual(canonical([1, 2]), canonical([2, 1]))
})

test('a schema an operation uses changes its hash, at any depth', () => {
  const document = fixture()
  document.components.schemas.Thing.properties.name.type = 'string'

  const after = Object.fromEntries(operations(document, directory).map((o) => [o.id, o.hash]))
  assert.notEqual(after['things.index'], expected.operations['things.index'])
  assert.notEqual(after['things.store'], expected.operations['things.store'])
  // Through Tree, which refers to Thing.
  assert.notEqual(after['things.show'], expected.operations['things.show'])
})

test('a change elsewhere in the document changes nothing', () => {
  const document = fixture()
  document.components.schemas.Unused.type = 'integer'
  document.info.version = '2'
  document.paths['/v1/others'] = { get: { operationId: 'others.index', responses: {} } }

  const after = Object.fromEntries(operations(document, directory).map((o) => [o.id, o.hash]))
  for (const [id, hash] of Object.entries(expected.operations)) assert.equal(after[id], hash)
})

test('the path parameters and the security that applies are part of the hash', () => {
  const parameters = fixture()
  parameters.components.parameters.thing.schema.format = 'ulid'
  assert.notEqual(operationHash(parameters, '/v1/things/{thing}', 'get', directory), expected.operations['things.show'])

  const security = fixture()
  security.security = [{ applicationToken: [] }]
  assert.notEqual(operationHash(security, '/v1/things', 'get', directory), expected.operations['things.index'])
  // things.store sets its own, so the document's default does not reach it.
  assert.equal(operationHash(security, '/v1/things', 'post', directory), expected.operations['things.store'])
})

test('a recursive schema ends', () => {
  const tree = resolved(fixture(), { $ref: '#/components/schemas/Tree' }, directory)
  assert.equal(tree.$ref.properties.children.items.$ref, '#/components/schemas/Tree')
  assert.equal(tree.$ref.properties.thing.$ref.type, 'object')
})

test('a reference to another file takes that file in, with its own references', () => {
  const thing = resolved(fixture(), { $ref: '#/components/schemas/Thing' }, directory)
  assert.equal(thing.$ref.properties.part.$ref.$ref.properties.size.$ref.minimum, 0)
  assert.throws(() => operations(fixture()), /no folder to read it from/)
})

test('a reference to nothing is an error, not a hash', () => {
  const document = fixture()
  delete document.components.schemas.Thing
  assert.throws(() => operations(document, directory), /reference to nothing: #\/components\/schemas\/Thing/)
})

test('a route outside the contract changes with its middleware and its patterns', () => {
  assert.notEqual(
    routeHash({ methods: ['GET'], path: '/sanctum/csrf-cookie', where: {}, middleware: ['web', 'throttle:60,1'] }),
    expected.route,
  )
  assert.notEqual(routeHash({ methods: ['GET'], path: '/storage/{path}', where: {}, middleware: [] }), expected.rest)
})
