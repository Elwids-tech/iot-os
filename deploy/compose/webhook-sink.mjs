// The local webhook sink of compose.webhook-verification.yml: it answers POST /events,
// refuses the first attempt of each delivery with 503 and takes the next, which proves a
// delivery is retried with the same ID. Every attempt is kept in /tmp/webhook-<id>.jsonl for
// tooling/verify-webhooks.mjs to read. It runs nowhere else.
import { appendFileSync, chmodSync, existsSync, readFileSync } from 'node:fs'
import { createServer } from 'node:http'

const LIMIT = 1024 * 1024

createServer((request, response) => {
  const answer = (status) => response.writeHead(status).end()
  if (request.method !== 'POST' || request.url !== '/events') return answer(404)
  const id = request.headers['x-iot-delivery-id'] ?? ''
  if (!/^[a-f0-9-]{36}$/.test(id)) return answer(400)
  const chunks = []
  let size = 0
  request.on('data', (chunk) => {
    size += chunk.length
    if (size <= LIMIT) chunks.push(chunk)
  })
  request.on('end', () => {
    if (size > LIMIT) return answer(413)
    const file = `/tmp/webhook-${id}.jsonl`
    const attempt = existsSync(file) ? readFileSync(file, 'utf8').trimEnd().split('\n').length + 1 : 1
    appendFileSync(file, JSON.stringify({ headers: request.headers, body: Buffer.concat(chunks).toString('utf8'), attempt }) + '\n')
    chmodSync(file, 0o600)
    answer(attempt === 1 ? 503 : 204)
  })
}).listen(8080, '0.0.0.0')

for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => process.exit(0))
