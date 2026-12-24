#!/usr/bin/env node
// Every control a guide's tour names is marked by a `data-guide` in the portal, or a person
// would be shown a step with nothing marked (specs/045-unified-assistant/contracts/guides.md).
import { readdirSync, readFileSync } from "node:fs"
import { dirname, join } from "node:path"
import { fileURLToPath } from "node:url"

const portal = join(dirname(fileURLToPath(import.meta.url)), "..")
const guides = process.argv[2] ?? join(portal, "../api-go/resources/help")
const sources = process.argv[3] ? [process.argv[3]] : [join(portal, "src"), join(portal, "../../packages/workflow-editor/src")]

const marked = new Set()
for (const source of sources)
  for (const file of readdirSync(source, { recursive: true }))
    if (/\.tsx$/.test(file))
      for (const [, name] of readFileSync(join(source, file), "utf8").matchAll(/\bdata-guide="([^"]+)"/g)) marked.add(name)

const missing = []
let steps = 0
for (const file of readdirSync(guides).filter((name) => name.endsWith(".md"))) {
  const [, front] = readFileSync(join(guides, file), "utf8").split(/^---$/m)
  for (const tour of JSON.parse(front).tours ?? [])
    for (const step of tour.steps) {
      steps++
      if (!marked.has(step.control)) missing.push(`${file}: the tour ${tour.id} marks "${step.control}", which no page has.`)
    }
}
if (missing.length) {
  console.error(missing.join("\n"))
  console.error('Mark the control with data-guide="…" in apps/portal/src or packages/workflow-editor/src, or correct the guide.')
  process.exit(1)
}
console.log(`Guide checks passed: ${steps} steps of tours are marked.`)
