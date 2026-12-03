#!/usr/bin/env node
// The Go API's pre-build step (spec 041, research R7 and R10).
//
// Go can only embed files inside the application's own folder, so this copies what the
// build needs to know about the rest of the repository into
// apps/api-go/internal/buildinfo/buildinfo.json, which git ignores:
//
//   - the newest PHP migration's name, compared with the database at boot (FR-016);
//   - the hash of the public contract and its operations, which the gate answers for.
//
// ./taskw, the image and CI run it before `go build`; a build without it does not compile.
//
//   node tooling/api-go/prebuild.mjs            write the file
//   node tooling/api-go/prebuild.mjs --print    print it instead

import { createHash } from 'node:crypto'
import { mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const METHODS = ['get', 'put', 'post', 'delete', 'patch', 'head', 'options', 'trace']

export function buildInformation(repository = root) {
  const migrations = readdirSync(join(repository, 'apps/api/database/migrations'))
    .filter((name) => name.endsWith('.php'))
    .map((name) => name.slice(0, -'.php'.length))
    .sort()
  if (migrations.length === 0) {
    throw new Error('apps/api/database/migrations holds no migration')
  }

  const bytes = readFileSync(join(repository, 'contracts/openapi/openapi.json'))
  const document = JSON.parse(bytes.toString('utf8'))
  const prefix = (document.servers?.[0]?.url ?? '').replace(/\/$/, '')

  const operations = []
  for (const [path, item] of Object.entries(document.paths ?? {})) {
    for (const method of METHODS) {
      const operation = item[method]
      if (operation === undefined) continue
      if (typeof operation.operationId !== 'string' || operation.operationId === '') {
        throw new Error(`${method.toUpperCase()} ${path} has no operationId`)
      }
      operations.push({ id: operation.operationId, method: method.toUpperCase(), path: prefix + path })
    }
  }
  operations.sort((a, b) => (a.path === b.path ? a.method.localeCompare(b.method) : a.path < b.path ? -1 : 1))

  return {
    schema: migrations.at(-1),
    // The same hash the PHP application reports: of the committed file's bytes.
    contract: 'sha256:' + createHash('sha256').update(bytes).digest('hex'),
    operations,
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
    const { schema, operations } = JSON.parse(text)
    console.log(`wrote ${target.slice(root.length + 1)}: schema ${schema}, ${operations.length} operations`)
  }
}
