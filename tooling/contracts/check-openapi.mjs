#!/usr/bin/env node
// Checks the public API contract, contracts/openapi/openapi.json, which is written by
// hand (ADR-065), and contracts/openapi/unlisted-routes.json, the routes outside it.
//
//   node tooling/contracts/check-openapi.mjs                      check both files
//   node tooling/contracts/check-openapi.mjs --base origin/main   also compare with a commit
//   node tooling/contracts/check-openapi.mjs --write              put both files in order first
//
// What it asks of the document itself:
//   - it is in the one order and layout --write gives it, so a change's diff is the change;
//   - every reference resolves, and every operation has an operationId of its own, an
//     x-audience and only security schemes the document defines;
//   - the JSON body of every success response is described to the last field, unless the
//     operation is marked `x-schema-status: pending`. No operation may be added to the
//     pending ones, which --base checks.
//
// Whether the API answers as the document says is for the Go tests, which check every
// response, and tooling/api-conformance.mjs, which counts what they checked.

import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const METHODS = ['get', 'put', 'post', 'delete', 'patch', 'head', 'options', 'trace']
const TOP_LEVEL = ['openapi', 'info', 'servers', 'security', 'tags', 'paths', 'webhooks', 'components']
const SHAPE = ['$ref', 'type', 'properties', 'items', 'oneOf', 'anyOf', 'allOf', 'enum', 'const']

const isObject = (value) => value !== null && typeof value === 'object' && !Array.isArray(value)
const compare = (a, b) => (a < b ? -1 : a > b ? 1 : 0)
const sortKeys = (object, order = compare) => Object.fromEntries(Object.entries(object).sort(([a], [b]) => order(a, b)))

function rank(list, order = compare) {
  const at = (key) => (list.indexOf(key) + 1 || list.length + 1)
  return (a, b) => at(a) - at(b) || order(a, b)
}

/** The document with its paths, methods, responses and components in a fixed order. */
export function ordered(document) {
  const out = sortKeys(document, rank(TOP_LEVEL, () => 0))
  if (out.paths) {
    out.paths = sortKeys(out.paths)
    for (const [path, item] of Object.entries(out.paths)) {
      out.paths[path] = sortKeys(item, rank(METHODS))
      for (const operation of Object.values(out.paths[path])) {
        if (isObject(operation?.responses)) operation.responses = sortKeys(operation.responses)
      }
    }
  }
  if (out.webhooks) out.webhooks = sortKeys(out.webhooks)
  if (out.components) {
    out.components = sortKeys(out.components)
    for (const [type, components] of Object.entries(out.components)) out.components[type] = sortKeys(components)
  }
  return out
}

export const encode = (document) => JSON.stringify(document, null, 2) + '\n'

/** What a `#/...` reference names, or undefined. */
function named(document, reference) {
  let node = document
  for (const part of reference.slice(2).split('/')) {
    const key = part.replaceAll('~1', '/').replaceAll('~0', '~')
    if (node === null || typeof node !== 'object' || !Object.hasOwn(node, key)) return undefined
    node = node[key]
  }
  return node
}

/** Every operation as `{ key: 'GET /v1/me', operation }`. */
function operationsOf(document) {
  return Object.entries(document.paths ?? {}).flatMap(([path, item]) =>
    Object.entries(item)
      .filter(([method]) => METHODS.includes(method))
      .map(([method, operation]) => ({ key: `${method.toUpperCase()} ${path}`, operation })),
  )
}

/**
 * Where a schema leaves its shape open: `{}`, an object without properties, an array
 * without items, to any depth. An `additionalProperties` schema states a free-form map on
 * purpose, and a schema in another contract file has checks of its own.
 */
export function openParts(schema, document, pointer = '', visiting = []) {
  const here = [pointer === '' ? '/' : pointer]
  if (schema === true || (isObject(schema) && Object.keys(schema).length === 0)) return here
  if (!isObject(schema)) return []
  if (typeof schema.$ref === 'string') {
    if (!schema.$ref.startsWith('#/') || visiting.includes(schema.$ref)) return []
    return openParts(named(document, schema.$ref), document, pointer, [...visiting, schema.$ref])
  }
  if (!SHAPE.some((keyword) => keyword in schema)) return here
  const types = [schema.type ?? []].flat()
  if (types.includes('object') && !schema.properties && !schema.patternProperties && !isObject(schema.additionalProperties)) return here
  if (types.includes('array') && !('items' in schema)) return here

  const open = Object.entries(schema.properties ?? {}).flatMap(([name, property]) => openParts(property, document, `${pointer}/${name}`, visiting))
  if ('items' in schema) open.push(...openParts(schema.items, document, `${pointer}/*`, visiting))
  for (const variant of [schema.oneOf, schema.anyOf, schema.allOf].flatMap((variants) => variants ?? [])) {
    open.push(...openParts(variant, document, pointer, visiting))
  }
  return [...new Set(open)]
}

const pending = (document) =>
  operationsOf(document)
    .filter(({ operation }) => operation['x-schema-status'] === 'pending')
    .map(({ key }) => key)

/** Everything wrong with the document, one line each. `base` is an earlier document. */
export function problems(document, { base = null, directory = null } = {}) {
  const found = []
  const references = new Set()
  JSON.stringify(document, (key, value) => {
    if (key === '$ref' && typeof value === 'string') references.add(value)
    return value
  })
  for (const reference of references) {
    if (reference.startsWith('#/')) {
      if (named(document, reference) === undefined) found.push(`${reference} is referenced and not defined`)
    } else if (directory !== null && !existsSync(resolve(directory, reference.split('#')[0]))) {
      found.push(`${reference} is referenced and there is no such file`)
    }
  }
  if (found.length > 0) return found

  const ids = new Map()
  for (const { key, operation } of operationsOf(document)) {
    const id = operation.operationId
    if (!id) found.push(`${key} has no operationId`)
    else if (ids.has(id)) found.push(`${key} has the operationId of ${ids.get(id)}: ${id}`)
    else ids.set(id, key)
    if (!operation['x-audience']) found.push(`${key} has no x-audience`)
    for (const scheme of (operation.security ?? []).flatMap((requirement) => Object.keys(requirement))) {
      if (!document.components?.securitySchemes?.[scheme]) found.push(`${key} uses the security scheme ${scheme}, which is not defined`)
    }
    if (operation['x-schema-status'] === 'pending') continue
    for (const [status, given] of Object.entries(operation.responses ?? {})) {
      if (!status.startsWith('2')) continue
      const response = given.$ref ? named(document, given.$ref) : given
      for (const [mediaType, content] of Object.entries(response.content ?? {})) {
        if (!mediaType.includes('json')) continue
        for (const part of openParts(content.schema ?? {}, document)) found.push(`${key} ${status} ${mediaType}: ${part} is not described`)
      }
    }
  }
  if (base !== null) {
    const before = new Set(pending(base))
    for (const key of pending(document)) {
      if (!before.has(key)) found.push(`${key} is marked x-schema-status: pending, and was not at the base commit: describe its responses`)
    }
  }
  return found
}

function main(argv) {
  const openapi = join(root, 'contracts/openapi')
  const file = join(openapi, 'openapi.json')
  const unlistedFile = join(openapi, 'unlisted-routes.json')
  let text = readFileSync(file, 'utf8')
  let unlistedText = readFileSync(unlistedFile, 'utf8')
  const document = JSON.parse(text)
  const unlisted = JSON.parse(unlistedText)
  const inOrder = [encode(ordered(document)), encode({ ...unlisted, routes: [...unlisted.routes].sort((a, b) => compare(a.path, b.path) || compare(a.methods.join(), b.methods.join())) })]
  if (argv.includes('--write')) {
    ;[text, unlistedText] = inOrder
    writeFileSync(file, text)
    writeFileSync(unlistedFile, unlistedText)
  }

  let base = null
  if (argv.includes('--base')) {
    const commit = argv[argv.indexOf('--base') + 1]
    base = JSON.parse(execFileSync('git', ['show', `${commit}:contracts/openapi/openapi.json`], { cwd: root, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 }))
  }
  const found = problems(document, { base, directory: openapi })
  if (text !== inOrder[0]) found.push('openapi.json is not in its order or layout: run node tooling/contracts/check-openapi.mjs --write')
  if (unlistedText !== inOrder[1]) found.push('unlisted-routes.json is not in its order or layout: run node tooling/contracts/check-openapi.mjs --write')
  for (const problem of found) console.error(problem)
  if (found.length > 0) return 1
  console.log(`${operationsOf(document).length} operations checked; ${pending(document).length} have response bodies that are not described yet. ${unlisted.routes.length} routes are outside the contract.`)
  return 0
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) process.exitCode = main(process.argv.slice(2))
