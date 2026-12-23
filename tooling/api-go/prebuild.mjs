#!/usr/bin/env node
// The Go API's pre-build step (spec 041, research R7 and R10).
//
// Go can only embed files inside the application's own folder, so this copies what the
// build needs to know about the rest of the repository into
// apps/api-go/internal/buildinfo/buildinfo.json, which git ignores:
//
//   - the hash of the public contract, and each operation and each route outside the
//     contract with its own hash, which the gate answers for;
//   - the unit catalogue (contracts/units/v1/units.json).
//
// ./taskw, the image and CI run it before `go build`; a build without it does not compile.
//
//   node tooling/api-go/prebuild.mjs            write the file
//   node tooling/api-go/prebuild.mjs --print    print it instead

import { createHash } from 'node:crypto'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import { operations, routeHash } from './operation-hash.mjs'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..')

export function buildInformation(repository = root) {
  const bytes = readFileSync(join(repository, 'contracts/openapi/openapi.json'))
  const document = JSON.parse(bytes.toString('utf8'))
  const prefix = (document.servers?.[0]?.url ?? '').replace(/\/$/, '')

  const unlisted = JSON.parse(readFileSync(join(repository, 'contracts/openapi/unlisted-routes.json'), 'utf8'))

  return {
    // Of the committed file's bytes.
    contract: 'sha256:' + createHash('sha256').update(bytes).digest('hex'),
    // `path` is the request path, with the contract's server prefix; `hash` is what the
    // gate list must hold for the operation to be open (operation-hash.mjs).
    operations: operations(document, join(repository, 'contracts/openapi')).map((operation) => ({ ...operation, path: prefix + operation.path })),
    // The routes the API serves outside the contract.
    unlisted: unlisted.routes.map((route) => ({
      id: route.id,
      methods: route.methods,
      path: route.path,
      // Parameters that take the rest of the path, as `storage/{path}` does.
      rest: Object.entries(route.where ?? {})
        .filter(([, pattern]) => pattern === '.*')
        .map(([name]) => name),
      hash: routeHash(route),
    })),
    // As written.
    units: readFileSync(join(repository, 'contracts/units/v1/units.json'), 'utf8'),
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const text = JSON.stringify(buildInformation(), null, 2) + '\n'
  if (process.argv.includes('--print')) {
    process.stdout.write(text)
  } else {
    const target = join(root, 'apps/api-go/internal/buildinfo/buildinfo.json')
    mkdirSync(dirname(target), { recursive: true })
    writeFileSync(target, text)
    const { operations: listed, unlisted } = JSON.parse(text)
    console.log(
      `wrote ${target.slice(root.length + 1)}: ${listed.length} operations, ${unlisted.length} routes outside the contract`,
    )
  }
}
