// A person's token (ADR-033, spec 040, 0.8.0): sending and reading commands, acknowledging
// alerts, and a device read with what the person could command.
import test from 'node:test'
import assert from 'node:assert/strict'
import { IotClient, IotApiError, IotContractError, FINAL_COMMAND_STATUSES } from '../dist/index.js'

const org = '00000000-0000-4000-8000-000000000001'
const device = '00000000-0000-4000-8000-000000000002'
const parameter = '00000000-0000-4000-8000-000000000003'
const commandId = '00000000-0000-4000-8000-000000000004'
const key = '00000000-0000-4000-8000-000000000005'
const base = 'https://iot.example.test/api/integration/v1/organizations/' + org
const command = {
  uuid: commandId, device_uuid: device, parameter_uuid: parameter, value: 60, previous_value: 0, status: 'pending',
  diagnostic: null, reason: null, override: null, created_at: '2026-12-01T00:00:00+00:00', confirmed_at: '2026-12-01T00:00:00+00:00',
  sent_at: null, completed_at: null, expires_at: '2026-12-01T00:01:00+00:00',
}
const person = (fetch, personToken = 'person-token') => new IotClient({ baseUrl: 'https://iot.example.test', organization: org, personToken, fetch })
const application = fetch => new IotClient({ baseUrl: 'https://iot.example.test', organization: org, token: 'application-token', fetch })
const never = async () => { throw Error('must not fetch') }

test('a client takes exactly one kind of token and says which', () => {
  assert.equal(person(never).mode, 'person')
  assert.equal(application(never).mode, 'application')
  assert.throws(() => new IotClient({ baseUrl: 'https://iot.example.test', organization: org, token: 'a', personToken: 'b' }), TypeError)
  assert.throws(() => new IotClient({ baseUrl: 'https://iot.example.test', organization: org }), TypeError)
  assert.throws(() => new IotClient({ baseUrl: 'https://iot.example.test', organization: org, personToken: 'bad\ntoken' }), TypeError)
})

test('sendCommand posts the command with the person\'s token and returns it', async () => {
  const requests = []
  const client = person(async (url, options) => { requests.push({ url, options }); return Response.json({ data: command }, { status: 201 }) })
  const sent = await client.sendCommand(device, { parameterUuid: parameter, value: 60, idempotencyKey: key, override: { duration: 'one_hour' } })
  assert.equal(sent.status, 'pending')
  assert.equal(requests[0].url, `${base}/devices/${device}/commands/send`)
  assert.equal(requests[0].options.method, 'POST')
  assert.equal(requests[0].options.headers.Authorization, 'Bearer person-token')
  assert.equal(requests[0].options.credentials, 'omit')
  assert.deepEqual(JSON.parse(requests[0].options.body), { parameter_uuid: parameter, value: 60, idempotency_key: key, override: { duration: 'one_hour' } })

  await client.sendCommand(device, { parameterUuid: parameter, value: true, override: { releaseAt: '2026-12-02T06:00:00Z' } }).catch(() => undefined)
  assert.deepEqual(JSON.parse(requests[1].options.body).override, { release_at: '2026-12-02T06:00:00Z' })
})

test('a token function is asked before every request, so a refreshed token is used', async () => {
  const seen = []
  let current = 'first'
  const client = person(async (url, options) => { seen.push(options.headers.Authorization); return Response.json({ data: command }) }, async () => current)
  await client.command(commandId)
  current = 'second'
  await client.command(commandId)
  assert.deepEqual(seen, ['Bearer first', 'Bearer second'])
  await assert.rejects(person(never, async () => { throw Error('secret refresh failure') }).command(commandId), e => e instanceof TypeError && !e.message.includes('secret'))
  await assert.rejects(person(never, () => '').command(commandId), TypeError)
})

test('command reads one command and checks it is the one asked for', async () => {
  const observed = { ...command, status: 'observed', sent_at: '2026-12-01T00:00:01+00:00', completed_at: '2026-12-01T00:00:03+00:00' }
  const read = await person(async url => { assert.equal(url, `${base}/commands/${commandId}`); return Response.json({ data: observed }) }).command(commandId)
  assert.ok(FINAL_COMMAND_STATUSES.includes(read.status))
  await assert.rejects(person(async () => Response.json({ data: { ...observed, uuid: key } })).command(commandId), IotContractError)
  await assert.rejects(person(async () => Response.json({ data: { ...observed, status: 'done' } })).command(commandId), IotContractError)
  await assert.rejects(person(async () => Response.json({ data: { ...observed, value: null } })).command(commandId), IotContractError)
})

test('acknowledgeAlert posts for the person and returns the alert', async () => {
  const alert = { uuid: key, device_uuid: device, workflow_uuid: key, workflow_name: 'High temperature', episode: 1, condition: 'active', activated_at: '2026-12-01T00:00:00Z', cleared_at: null, acknowledged_at: '2026-12-01T00:05:00Z', execution_stopped_reason: null }
  let request
  const result = await person(async (url, options) => { request = { url, options }; return Response.json({ data: alert }) }).acknowledgeAlert(key)
  assert.equal(result.acknowledged_at, '2026-12-01T00:05:00Z')
  assert.equal(request.url, `${base}/alerts/${key}/acknowledge`)
  assert.equal(request.options.method, 'POST')
})

test('an application token never commands, and a person\'s token reads only a device', async () => {
  const app = application(never)
  await assert.rejects(app.sendCommand(device, { parameterUuid: parameter, value: 1 }), TypeError)
  await assert.rejects(app.command(commandId), TypeError)
  await assert.rejects(app.acknowledgeAlert(key), TypeError)
  const client = person(never)
  await assert.rejects(client.devices(), TypeError)
  await assert.rejects(client.alerts(), TypeError)
  await assert.rejects(client.events(), TypeError)
  await assert.rejects(client.latestTelemetry(device), TypeError)
  await assert.rejects(client.telemetryStream().next(), TypeError)
})

test('invalid command input is refused before a request', async () => {
  const client = person(never)
  await assert.rejects(client.sendCommand('../x', { parameterUuid: parameter, value: 1 }), TypeError)
  await assert.rejects(client.sendCommand(device, { parameterUuid: parameter, value: null }), TypeError)
  await assert.rejects(client.sendCommand(device, { parameterUuid: parameter, value: Number.NaN }), TypeError)
  await assert.rejects(client.sendCommand(device, { parameterUuid: parameter, value: 1, idempotencyKey: 'retry-1' }), TypeError)
  await assert.rejects(client.sendCommand(device, { parameterUuid: parameter, value: 1, override: { duration: 'forever' } }), TypeError)
  await assert.rejects(client.sendCommand(device, { parameterUuid: parameter, value: 1, override: { duration: 'one_hour', releaseAt: '2026-12-02T06:00:00Z' } }), TypeError)
})

test('a refused write carries the platform\'s sentence and field errors, never in the message', async () => {
  const client = person(async () => Response.json({ message: 'Send a value from 0 to 100.', errors: { value: ['Send a value from 0 to 100.'] } }, { status: 422 }))
  await assert.rejects(client.sendCommand(device, { parameterUuid: parameter, value: 180 }), e =>
    e instanceof IotApiError && e.status === 422 && e.detail.errors.value[0] === 'Send a value from 0 to 100.' && !e.message.includes('Send a value'))
  const busy = person(async () => Response.json({ message: 'A command to this parameter is still outstanding.' }, { status: 409 }))
  await assert.rejects(busy.sendCommand(device, { parameterUuid: parameter, value: 1 }), e => e.status === 409 && e.detail.message.includes('outstanding') && e.detail.errors === null)
  const limited = person(async () => Response.json({ message: 'secret' }, { status: 429, headers: { 'Retry-After': '30' } }))
  await assert.rejects(limited.sendCommand(device, { parameterUuid: parameter, value: 1 }), e => e.status === 429 && e.retryAfterSeconds === 30 && e.detail === null)
  const html = person(async () => new Response('<html>', { status: 403 }))
  await assert.rejects(html.sendCommand(device, { parameterUuid: parameter, value: 1 }), e => e.status === 403 && e.detail === null)
})

test('a device read with a person\'s token carries what the person could command', async () => {
  const commandable = [{ uuid: parameter, key: 'position_setpoint', limits: [0, 100], states: null }, { uuid: key, key: 'mode', limits: null, states: [0, 1] }]
  const detail = { uuid: device, code: 'L03-BLD-1', name: 'Blinds', lifecycle: 'active', presence: 'online', last_seen_at: null, commandable_parameters: commandable }
  assert.deepEqual((await person(async () => Response.json({ data: detail })).device(device)).commandable_parameters, commandable)
  for (const wrong of [{ limits: [100, 0] }, { limits: [0] }, { states: [0.5] }, { limits: 'any' }])
    await assert.rejects(person(async () => Response.json({ data: { ...detail, commandable_parameters: [{ ...commandable[0], ...wrong }] } })).device(device), IotContractError)
  // The SDK of 0.7 parsed the same read; an application token's read has no such field.
  assert.equal((await application(async () => Response.json({ data: { ...detail, commandable_parameters: undefined } })).device(device)).commandable_parameters, undefined)
})

test('the contract\'s partner command example parses', async () => {
  const { readFile } = await import('node:fs/promises')
  const contract = JSON.parse(await readFile(new URL('../../../contracts/openapi/openapi.json', import.meta.url), 'utf8'))
  const prefix = '/integration/v1/organizations/{organization}'
  const example = contract.paths[`${prefix}/devices/{uuid}/commands/send`].post.responses['201'].content['application/json'].example
  const client = person(async () => Response.json(example, { status: 201 }))
  const sent = await client.sendCommand(example.data.device_uuid, { parameterUuid: example.data.parameter_uuid, value: example.data.value })
  assert.equal(sent.uuid, example.data.uuid)
  const read = contract.paths[`${prefix}/commands/{uuid}`].get.responses['200'].content['application/json'].example
  if (read) assert.equal((await person(async () => Response.json(read)).command(read.data.uuid)).uuid, read.data.uuid)
  const acknowledged = contract.paths[`${prefix}/alerts/{uuid}/acknowledge`].post.responses['200'].content['application/json'].example
  assert.equal((await person(async () => Response.json(acknowledged)).acknowledgeAlert(acknowledged.data.uuid)).uuid, acknowledged.data.uuid)
})
