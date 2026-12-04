// The hash of one operation of the public contract, and of one route outside it
// (spec 041, specs/041-laravel-go-api/data-model.md "Gate list").
//
// The Go API's gate list (apps/api-go/conformance/ported.json) records this hash for
// each operation it serves. The pre-build step computes it again from the committed
// contract; when the two differ the operation is closed, because the contract moved
// after it was ported. One function, used by the pre-build step and the progress
// check, so the two can never disagree.
//
// What goes in: the method, the path, the path's shared parameters, the security that
// applies, and the operation with every `$ref` replaced by what it points at. So a
// change to a schema the operation uses changes its hash, and a change elsewhere in the
// document does not. A reference to another contract file takes that file's content in.
// Keys are sorted, so the order of keys in the file does not matter.
// The order of array items does: it is part of the contract.

import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'

export const METHODS = ['get', 'put', 'post', 'delete', 'patch', 'head', 'options', 'trace']

/** JSON with sorted keys and no spacing. */
export function canonical(value) {
  if (Array.isArray(value)) return '[' + value.map(canonical).join(',') + ']'
  if (value !== null && typeof value === 'object') {
    return (
      '{' +
      Object.keys(value)
        .sort()
        .map((key) => JSON.stringify(key) + ':' + canonical(value[key]))
        .join(',') +
      '}'
    )
  }
  return JSON.stringify(value)
}

function pointer(document, fragment, reference) {
  let node = document
  for (const part of fragment === '' ? [] : fragment.slice(1).split('/')) {
    const key = part.replaceAll('~1', '/').replaceAll('~0', '~')
    if (node === null || typeof node !== 'object' || !(key in node)) {
      throw new Error(`the contract has a reference to nothing: ${reference}`)
    }
    node = node[key]
  }
  return node
}

/**
 * The node with every `$ref` value replaced by the node it names, to any depth. A
 * reference back to something already being expanded stays a string, which is what
 * ends a recursive schema.
 *
 * A reference to another file (`../events/v1/x.schema.json`) is read from `directory`,
 * the folder the document is in, and references inside that file are its own.
 */
export function resolved(document, node, directory = null, open = [], file = '') {
  if (Array.isArray(node)) return node.map((item) => resolved(document, item, directory, open, file))
  if (node === null || typeof node !== 'object') return node
  const out = {}
  for (const [key, value] of Object.entries(node)) {
    if (key !== '$ref' || typeof value !== 'string') {
      out[key] = resolved(document, value, directory, open, file)
      continue
    }
    const hash = value.indexOf('#')
    const path = hash < 0 ? value : value.slice(0, hash)
    const fragment = hash < 0 ? '' : value.slice(hash + 1)
    let target = document
    let targetDirectory = directory
    let targetFile = file
    if (path !== '') {
      if (directory === null) {
        throw new Error(`the contract has a reference to another file, and no folder to read it from: ${value}`)
      }
      targetFile = resolve(directory, path)
      targetDirectory = dirname(targetFile)
      try {
        target = JSON.parse(readFileSync(targetFile, 'utf8'))
      } catch (error) {
        throw new Error(`the contract has a reference to nothing: ${value} (${error.message})`)
      }
    }
    // One name per target, whatever file the reference was written in.
    const name = targetFile + '#' + fragment
    out[key] = open.includes(name)
      ? value
      : resolved(target, pointer(target, fragment, value), targetDirectory, [...open, name], targetFile)
  }
  return out
}

function sha256(text) {
  return 'sha256:' + createHash('sha256').update(text).digest('hex')
}

/**
 * `path` is the key in the document's `paths`; `method` in any case; `directory` is the
 * folder the document is in, for its references to other files.
 */
export function operationHash(document, path, method, directory = null) {
  const item = document.paths?.[path]
  const operation = item?.[method.toLowerCase()]
  if (operation === undefined) {
    throw new Error(`the contract has no ${method.toUpperCase()} ${path}`)
  }
  return sha256(
    canonical({
      method: method.toUpperCase(),
      path,
      parameters: resolved(document, item.parameters ?? [], directory),
      security: operation.security ?? document.security ?? [],
      operation: resolved(document, operation, directory),
    }),
  )
}

/** One entry of contracts/openapi/unlisted-routes.json. */
export function routeHash(route) {
  return sha256(canonical({ methods: route.methods, path: route.path, where: route.where ?? {}, middleware: route.middleware }))
}

/** Every operation of a document: `{ id, method, path, hash }`, by path then method. */
export function operations(document, directory = null) {
  const list = []
  for (const [path, item] of Object.entries(document.paths ?? {})) {
    for (const method of METHODS) {
      const operation = item[method]
      if (operation === undefined) continue
      if (typeof operation.operationId !== 'string' || operation.operationId === '') {
        throw new Error(`${method.toUpperCase()} ${path} has no operationId`)
      }
      list.push({
        id: operation.operationId,
        method: method.toUpperCase(),
        path,
        hash: operationHash(document, path, method, directory),
      })
    }
  }
  list.sort((a, b) => (a.path === b.path ? a.method.localeCompare(b.method) : a.path < b.path ? -1 : 1))
  return list
}
