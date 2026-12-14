#!/usr/bin/env node
// The Go API's pre-build step (spec 041, research R7 and R10).
//
// Go can only embed files inside the application's own folder, so this copies what the
// build needs to know about the rest of the repository into
// apps/api-go/internal/buildinfo/buildinfo.json, which git ignores:
//
//   - the newest PHP migration's name, compared with the database at boot (FR-016);
//   - the hash of the public contract, and each operation and each route outside the
//     contract with its own hash, which the gate answers for;
//   - the Help library (apps/api/resources/help): its contexts and each article's
//     source, which the build checks and renders as HelpCatalog does;
//   - the unit catalogue (contracts/units/v1/units.json), as UnitCatalogue reads it;
//   - the Laravel version composer.lock holds, which the welcome page shows.
//
// ./taskw, the image and CI run it before `go build`; a build without it does not compile.
//
//   node tooling/api-go/prebuild.mjs            write the file
//   node tooling/api-go/prebuild.mjs --print    print it instead

import { createHash } from 'node:crypto'
import { mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

import { operations, routeHash } from './operation-hash.mjs'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..')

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

  const unlisted = JSON.parse(readFileSync(join(repository, 'contracts/openapi/unlisted-routes.json'), 'utf8'))
  const help = join(repository, 'apps/api/resources/help')

  return {
    schema: migrations.at(-1),
    // The same hash the PHP application reports: of the committed file's bytes.
    contract: 'sha256:' + createHash('sha256').update(bytes).digest('hex'),
    // `path` is the request path, with the contract's server prefix; `hash` is what the
    // gate list must hold for the operation to be open (operation-hash.mjs).
    operations: operations(document, join(repository, 'contracts/openapi')).map((operation) => ({ ...operation, path: prefix + operation.path })),
    // The routes the PHP application serves outside the contract.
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
    // As written: the build reads the contexts' keys in their order, as PHP does.
    help: {
      contexts: readFileSync(join(help, 'contexts.json'), 'utf8'),
      articles: readdirSync(help)
        .filter((name) => name.endsWith('.md'))
        .sort()
        .map((name) => ({ file: name, source: readFileSync(join(help, name), 'utf8') })),
    },
    // As written: the build decodes it as UnitCatalogue does.
    units: readFileSync(join(repository, 'contracts/units/v1/units.json'), 'utf8'),
    // `app()->version()`: laravel/framework's version without its `v`.
    laravel: laravelVersion(repository),
  }
}

function laravelVersion(repository) {
  const lock = JSON.parse(readFileSync(join(repository, 'apps/api/composer.lock'), 'utf8'))
  const framework = lock.packages.find((found) => found.name === 'laravel/framework')
  if (!framework) {
    throw new Error('apps/api/composer.lock holds no laravel/framework')
  }

  return framework.version.replace(/^v/, '')
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const text = JSON.stringify(buildInformation(), null, 2) + '\n'
  if (process.argv.includes('--print')) {
    process.stdout.write(text)
  } else {
    const target = join(root, 'apps/api-go/internal/buildinfo/buildinfo.json')
    mkdirSync(dirname(target), { recursive: true })
    writeFileSync(target, text)
    const { schema, operations: listed, unlisted } = JSON.parse(text)
    console.log(
      `wrote ${target.slice(root.length + 1)}: schema ${schema}, ${listed.length} operations, ${unlisted.length} routes outside the contract`,
    )
  }
}
