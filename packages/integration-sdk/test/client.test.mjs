import test from 'node:test'
import assert from 'node:assert/strict'
import { IotClient, IotApiError, IotContractError, IotTransportError } from '../dist/index.js'
const id = '00000000-0000-4000-8000-000000000001'
const item = { uuid: id, code: 'tag', name: 'Tag', lifecycle: 'active', presence: 'unseen', last_seen_at: null }
const make = fetch => new IotClient({ baseUrl: 'https://iot.example.test', organization: id, token: 'secret-for-test', fetch })
test('paginates with bounded requests and omits browser credentials', async () => {
  const requests = []
  const client = make(async (url, options) => {
    requests.push({url, options})
    return Response.json({data:[item],meta:{current_page:requests.length,last_page:2,total:2}})
  })
  const result = []
  for await(const device of client.allDevices({perPage:1}))result.push(device)
  assert.equal(result.length,2)
  assert.match(requests[1].url,/page=2&per_page=1$/)
  assert.equal(requests[0].options.credentials,'omit')
  assert.equal(requests[0].options.redirect,'error')
  assert.equal(requests[0].options.headers.Authorization,'Bearer secret-for-test')
})
test('does not replay errors and exposes rate-limit delay without body secrets', async () => {
  let count=0
  const client=make(async()=>{count++;return Response.json({secret:'sensitive'},{status:429,headers:{'Retry-After':'12'}})})
  await assert.rejects(client.devices(),e=>e instanceof IotApiError && e.status===429 && e.retryAfterSeconds===12 && !e.message.includes('sensitive'))
  assert.equal(count,1)
})
test('rejects malformed data and repeated pagination', async () => {
  await assert.rejects(make(async()=>Response.json({data:[{uuid:id}],meta:{current_page:1,last_page:1,total:1}})).devices(),IotContractError)
  const client=make(async()=>Response.json({data:[item],meta:{current_page:1,last_page:2,total:2}}))
  await assert.rejects(async()=>{for await(const ignored of client.allDevices()){}},IotContractError)
})
test('rejects unsafe URLs and invalid inputs before fetch', async () => {
  for(const baseUrl of ['http://remote.test','https://user:pass@host.test','https://host.test/path','https://host.test/?q=1'])assert.throws(()=>new IotClient({baseUrl,organization:id,token:'secret'}),TypeError)
  const client=make(async()=>{throw Error('must not fetch')})
  await assert.rejects(client.device('../private'),TypeError)
  await assert.rejects(client.devices({perPage:101}),TypeError)
})
test('aborts timed-out requests and hides transport credentials', async () => {
  const client=new IotClient({baseUrl:'https://iot.example.test',organization:id,token:'secret',timeoutMs:10,fetch:async(url,{signal})=>new Promise((resolve,reject)=>signal.addEventListener('abort',()=>reject(Error('secret'))))})
  await assert.rejects(client.devices(),e=>e instanceof IotTransportError && !e.message.includes('secret'))
})
test('validates alerts and preserves unknown timestamps', async () => {
  const alert={uuid:id,device_uuid:id,workflow_uuid:id,workflow_name:'Boundary',episode:1,condition:'active',activated_at:null,cleared_at:null,acknowledged_at:null,execution_stopped_reason:null}
  assert.equal((await make(async()=>Response.json({data:alert})).alert(id)).cleared_at,null)
  await assert.rejects(make(async()=>Response.json({data:{...alert,condition:'safe'}})).alert(id),IotContractError)
})
test('event checkpoints, opaque cursors and snapshots are validated', async()=>{
  const alert={uuid:id,device_uuid:id,workflow_uuid:id,workflow_name:'Boundary',episode:1,condition:'cleared',activated_at:null,cleared_at:'2026-09-25T00:00:00Z',acknowledged_at:null,execution_stopped_reason:null}
  let request
  const client=make(async(url)=>{request=url;return Response.json({data:[{id,schema_version:'integration-event.v1',type:'alert.activated.v1',occurred_at:'2026-09-25T00:00:00Z',recorded_at:'2026-09-25T00:00:00Z',data:alert}],next_cursor:'next',has_more:false})})
  assert.equal((await client.events({cursor:'opaque+/=',limit:1})).data[0].data.condition,'cleared')
  assert.match(request,/cursor=opaque%2B%2F%3D/)
  assert.equal(await make(async()=>Response.json({cursor:'checkpoint'})).eventCheckpoint(),'checkpoint')
  await assert.rejects(make(async()=>Response.json({data:[],next_cursor:'next',has_more:true})).events(),IotContractError)
  await assert.rejects(client.events({limit:101}),TypeError)
})
test('webhook raw-body signature rejects tampering, stale timestamps and wrong delivery identity', async()=>{
  const {createHmac}=await import('node:crypto')
  const {verifyWebhook}=await import('../dist/index.js')
  const secret='whsec_'+'s'.repeat(64), timestamp='1800000000'
  const payload={id,schema_version:'integration-event.v1',type:'alert.activated.v1',occurred_at:'2026-09-25T00:00:00Z',recorded_at:'2026-09-25T00:00:00Z',data:{uuid:id,device_uuid:id,workflow_uuid:id,workflow_name:'Boundary',episode:1,condition:'active',activated_at:null,cleared_at:null,acknowledged_at:null,execution_stopped_reason:null}}
  const body=JSON.stringify(payload)
  const signature='v1='+createHmac('sha256',secret).update(`${timestamp}.${id}.${body}`).digest('hex')
  const options={body,secret,signature,timestamp,deliveryId:id,nowSeconds:Number(timestamp)}
  assert.equal((await verifyWebhook(options)).id,id)
  await assert.rejects(verifyWebhook({...options,body:body+' '}),/Invalid webhook/)
  await assert.rejects(verifyWebhook({...options,nowSeconds:Number(timestamp)+301}),/Invalid webhook/)
  await assert.rejects(verifyWebhook({...options,deliveryId:'00000000-0000-4000-8000-000000000002'}),/Invalid webhook/)
  await assert.rejects(verifyWebhook({...options,secret:'different-secret-value'}),/Invalid webhook/)
})

test('telemetry preserves no data and validates history bounds and response identity', async () => {
  let calls = 0
  const latest = { schema_version: 'telemetry-latest.v1', device_uuid: id, configuration_uuid: null, presence: 'unknown', data: [] }
  const history = { schema_version: 'telemetry-history.v1', device_uuid: id, parameter_uuid: id, retention_days: 30, from: null, to: null, data: [] }
  const client = make(async url => { calls++; return Response.json(url.includes('/latest') ? latest : history) })
  assert.deepEqual((await client.latestTelemetry(id)).data, [])
  const options = { parameterUuid: id, from: '2026-09-01T00:00:00Z', to: '2026-09-02T00:00:00Z' }
  assert.deepEqual((await client.telemetryHistory(id, options)).data, [])
  await assert.rejects(client.telemetryHistory(id, { ...options, to: '2026-11-01T00:00:00Z' }), TypeError)
  await assert.rejects(client.telemetryHistory(id, { ...options, maxPoints: 1001 }), TypeError)
  assert.equal(calls, 2)
  await assert.rejects(make(async () => Response.json({ ...latest, device_uuid: 'wrong' })).latestTelemetry(id), IotContractError)
  await assert.rejects(make(async () => Response.json({ ...history, data: [{ configuration_uuid: id, unit: null, data_type: 'number', points: [{ at: options.from, value: null, count: -1 }] }] })).telemetryHistory(id, options), IotContractError)
})

test('batch latest posts distinct devices, keeps request order and validates each entry like the single read', async () => {
  const other = '00000000-0000-4000-8000-000000000002'
  const reading = { parameter_uuid: id, key: 'vibration', label: 'Vibration', data_type: 'number', unit: 'mm/s', value: 1.8, quality: 'good', observed_at: '2026-11-07T09:41:57Z', received_at: '2026-11-07T09:41:58Z', historical: false }
  const batch = { schema_version: 'telemetry-latest-batch.v1', data: [
    { device_uuid: id, configuration_uuid: id, presence: 'online', last_seen_at: '2026-11-07T09:41:58Z', readings: [reading] },
    { device_uuid: other, configuration_uuid: null, presence: 'unseen', last_seen_at: null, readings: [] },
  ] }
  let request
  const client = make(async (url, options) => { request = { url, options }; return Response.json(batch) })
  const result = await client.latestQuery([id, other])
  assert.match(request.url, /\/telemetry\/latest\/query$/)
  assert.equal(request.options.method, 'POST')
  assert.deepEqual(JSON.parse(request.options.body), { device_uuids: [id, other] })
  assert.equal(result.data[1].last_seen_at, null)
  assert.equal(result.data[1].configuration_uuid, null)
  assert.deepEqual(result.data[1].readings, [])
  assert.equal(result.data[0].readings[0].value, 1.8)
  for (const invalid of [[], Array.from({ length: 101 }, () => id), [id, id], ['not-a-uuid']]) await assert.rejects(client.latestQuery(invalid), TypeError)
  await assert.rejects(make(async () => Response.json({ ...batch, data: [batch.data[1], batch.data[0]] })).latestQuery([id, other]), IotContractError)
  await assert.rejects(make(async () => Response.json({ ...batch, data: [batch.data[0]] })).latestQuery([id, other]), IotContractError)
  await assert.rejects(make(async () => Response.json({ ...batch, data: [{ ...batch.data[0], readings: [{ ...reading, historical: 'no' }] }, batch.data[1]] })).latestQuery([id, other]), IotContractError)
  await assert.rejects(make(async () => Response.json({ ...batch, data: [{ ...batch.data[0], last_seen_at: 0 }, batch.data[1]] })).latestQuery([id, other]), IotContractError)
  await assert.rejects(make(async () => Response.json({ message: 'not found' }, { status: 404 })).latestQuery([id, other]), e => e instanceof IotApiError && e.status === 404)
  await assert.rejects(make(async () => Response.json({ message: 'too many' }, { status: 422 })).latestQuery([id, other]), e => e instanceof IotApiError && e.status === 422)
})

test('the batch latest example of the contract is accepted', async () => {
  const { readFile } = await import('node:fs/promises')
  const contract = JSON.parse(await readFile(new URL('../../../contracts/openapi/openapi.json', import.meta.url), 'utf8'))
  const example = contract.paths['/integration/v1/organizations/{organization}/telemetry/latest/query'].post.responses['200'].content['application/json'].example
  const result = await make(async () => Response.json(example)).latestQuery(example.data.map(entry => entry.device_uuid))
  assert.deepEqual(result, example)
})

test('raw records preserve provenance and reject malformed pagination', async () => {
  const options={parameterUuid:id,from:'2026-09-01T00:00:00Z',to:'2026-09-02T00:00:00Z',pageSize:1,limit:2}
  const row={event_uuid:id,configuration_uuid:id,parameter_uuid:id,received_at:options.from,observed_at:options.from,data_type:'number',unit:null,value:0,quality:'good',timestamp_source:'source',historical:true}
  const body={schema_version:'telemetry-records.v1',device_uuid:id,parameter_uuid:id,data:[row],meta:{from:options.from,to:options.to,limit:2,page_size:1,returned:1,consumed:1,next_cursor:'signed',has_more:true,limit_reached:false}}
  const client=make(async()=>Response.json(body))
  assert.equal((await client.telemetryRecords(id,options)).data[0].historical,true)
  await assert.rejects(client.telemetryRecords(id,{...options,cursor:'signed'}),IotContractError)
  await assert.rejects(client.telemetryRecords(id,{...options,limit:5001}),TypeError)
  await assert.rejects(make(async()=>Response.json({...body,meta:{...body.meta,has_more:false}})).telemetryRecords(id,options),IotContractError)
  await assert.rejects(make(async()=>Response.json({...body,data:[{...row,historical:'false'}]})).telemetryRecords(id,options),IotContractError)
})
test('location fixes preserve unknown and reject invented valid coordinates', async () => {
  const fix={schema_version:'location-fix.v1',binding_uuid:id,binding_revision:1,event_id:id,organization_uuid:id,device_uuid:id,configuration_uuid:id,generation:1,evaluated_at:'2026-09-01T00:00:00Z',observed_at:null,received_at:null,timestamp_source:'unknown',historical:false,status:'unknown',reason:'incomplete_fix',live_eligible:false,point:null}
  const client=make(async()=>Response.json({version_uuid:id,data:fix}))
  assert.equal((await client.locationFix(id,id,id)).point,null)
  for(const invalid of [{...fix,point:{latitude:0,longitude:0,accuracy_metres:null}},{...fix,status:'valid',point:{latitude:91,longitude:0,accuracy_metres:null}},{...fix,live_eligible:true}]) {
    await assert.rejects(make(async()=>Response.json({version_uuid:id,data:invalid})).locationFix(id,id,id),IotContractError)
  }
})

test('geospatial management uses bounded device queries and idempotent operation bodies', async () => {
  const requests=[]
  const fence={uuid:id,name:'North pasture',geometry:{type:'Polygon',coordinates:[[[0,0],[0.01,0],[0,0.01],[0,0]]]},revision:1,assignments:[],created_at:'2026-09-26T00:00:00Z',updated_at:'2026-09-26T00:00:00Z'}
  const activation={uuid:id,geofence_revision:1,status:'pending',items:[],created_at:'2026-09-26T00:00:00Z',updated_at:'2026-09-26T00:00:00Z'}
  const client=make(async(url,options)=>{requests.push({url,options});return Response.json(url.endsWith('/location-map/query')?{data:{schema_version:'location-map.v1',trail_window:'24h',geofence:null,devices:[]}}:{data:fence,activation})})
  await client.locationMap({deviceUuids:[id]})
  const input={operation_uuid:id,expected_revision:0,name:fence.name,geometry:fence.geometry,assignments:[{device_uuid:id,policy:{outside_for_seconds:60,max_gap_seconds:45,minimum_samples:2,uncertainty_metres:2}}]}
  assert.equal((await client.createGeofence(input)).activation.uuid,id)
  assert.deepEqual(JSON.parse(requests[0].options.body),{device_uuids:[id],trail_window:'24h',include_trails:true})
  assert.deepEqual(JSON.parse(requests[1].options.body),input)
  assert.equal(requests[1].options.method,'POST')
  await assert.rejects(client.locationMap({deviceUuids:[]}),TypeError)
  await assert.rejects(client.locationMap({deviceUuids:Array.from({length:101},()=>id)}),TypeError)
})

test('geofence events are accepted by the shared event stream contract', async()=>{
  const event={id,schema_version:'integration-event.v1',type:'geofence.exited.v1',occurred_at:'2026-09-26T00:00:00Z',recorded_at:'2026-09-26T00:00:01Z',data:{uuid:id,geofence_uuid:id,geofence_name:'North pasture',assignment_uuid:id,device_uuid:id,type:'exited',source_event_uuid:id,occurred_at:'2026-09-26T00:00:00Z'}}
  const page=await make(async()=>Response.json({data:[event],next_cursor:'next',has_more:false})).events()
  assert.equal(page.data[0].type,'geofence.exited.v1')
})

test('command status events are accepted by the feed, and a malformed one is refused', async()=>{
  const event={id,schema_version:'integration-event.v1',type:'command.status.v1',occurred_at:'2026-12-01T00:00:00Z',recorded_at:'2026-12-01T00:00:01Z',
    data:{command_uuid:id,device_uuid:id,parameter_uuid:id,value:60,status:'observed',diagnostic:null,reason:null,application_uuid:id}}
  const page=await make(async()=>Response.json({data:[event],next_cursor:'next',has_more:false})).events()
  assert.equal(page.data[0].data.value,60)
  assert.equal(page.data[0].data.status,'observed')
  await assert.rejects(make(async()=>Response.json({data:[{...event,data:{...event.data,value:null}}],next_cursor:'next',has_more:false})).events(),IotContractError)
})

test('automation events from the contract example are accepted by the feed and webhooks', async()=>{
  const {readFile}=await import('node:fs/promises')
  const {createHmac}=await import('node:crypto')
  const {verifyWebhook}=await import('../dist/index.js')
  const contract=JSON.parse(await readFile(new URL('../../../contracts/openapi/openapi.json',import.meta.url),'utf8'))
  const example=contract.paths['/integration/v1/organizations/{organization}/events'].get.responses['200'].content['application/json'].example
  const automation=example.data.find(event=>event.type==='automation.triggered.v1')
  const page=await make(async()=>Response.json(example)).events()
  assert.deepEqual(page.data.map(event=>event.type),example.data.map(event=>event.type))
  assert.deepEqual(page.data.find(event=>event.type==='automation.triggered.v1'),automation)
  const secret='whsec_'+'s'.repeat(64), timestamp='1800000000', body=JSON.stringify(automation)
  const signature='v1='+createHmac('sha256',secret).update(`${timestamp}.${id}.${body}`).digest('hex')
  assert.deepEqual((await verifyWebhook({body,secret,signature,timestamp,deliveryId:id,nowSeconds:Number(timestamp)})).data,automation.data)
  const {node_id,...missing}=automation.data
  await assert.rejects(make(async()=>Response.json({...example,data:[{...automation,data:missing}]})).events(),IotContractError)
})

// Parameters and sites (spec 030 PR 030-1, 0.6.0).
test('a device read carries its profile, site and parameters, validated additively', async () => {
  const parameters=[{uuid:id,key:'vibration',name:'Vibration',unit:'mm/s',data_type:'number',decimals:1,accepts_command:false,reports_state:true},{uuid:id,key:'setpoint',name:'Speed setpoint',unit:null,data_type:'integer',decimals:null,accepts_command:true,reports_state:true}]
  const detail={...item,profile:{uuid:id,name:'Pump',revision:3},site:{uuid:id,name:'Packaging hall',timezone:'Asia/Colombo'},parameters}
  const device=await make(async()=>Response.json({data:detail})).device(id)
  assert.deepEqual(device.parameters,parameters)
  assert.equal(device.profile.revision,3)
  assert.equal(device.site.timezone,'Asia/Colombo')
  // A 0.5 platform's device, and a device without a profile revision or site, still parse.
  assert.equal((await make(async()=>Response.json({data:item})).device(id)).parameters,undefined)
  const bare=await make(async()=>Response.json({data:{...item,profile:null,site:null,parameters:[]}})).device(id)
  assert.equal(bare.profile,null)
  assert.deepEqual(bare.parameters,[])
  for(const invalid of [{...detail,parameters:'none'},{...detail,parameters:[{...parameters[0],decimals:-1}]},{...detail,parameters:[{...parameters[0],accepts_command:'no'}]},{...detail,profile:{uuid:id,name:'Pump',revision:0}},{...detail,site:{uuid:id,name:'Hall'}}]) {
    await assert.rejects(make(async()=>Response.json({data:invalid})).device(id),IotContractError)
  }
  const list=await make(async()=>Response.json({data:[item],meta:{current_page:1,last_page:1,total:1}})).devices()
  assert.equal(list.data[0].parameters,undefined)
})
test('sites are listed with their granted device counts and malformed sites are rejected', async () => {
  const site={uuid:id,name:'Packaging hall',timezone:'Asia/Colombo',address:'Example Road 1',latitude:6.9,longitude:79.8,granted_devices_count:212}
  const bare={uuid:id,name:'Yard',timezone:'UTC',address:null,latitude:null,longitude:null,granted_devices_count:0}
  let request
  const sites=await make(async(url,options)=>{request={url,options};return Response.json({data:[site,bare]})}).sites()
  assert.deepEqual(sites,[site,bare])
  assert.match(request.url,/\/sites$/)
  assert.equal(request.options.headers.Authorization,'Bearer secret-for-test')
  for(const invalid of [{data:[{...site,granted_devices_count:-1}]},{data:[{...site,latitude:'6.9'}]},{data:[{...site,timezone:null}]},{data:{}}]) {
    await assert.rejects(make(async()=>Response.json(invalid)).sites(),IotContractError)
  }
  await assert.rejects(make(async()=>Response.json({message:'forbidden'},{status:403})).sites(),e=>e instanceof IotApiError&&e.status===403)
})

// Applications follow entities (spec 009 PR 8, 0.7.0).
test('entities are listed by cursor and a device read carries its place and points', async () => {
  const zone={uuid:id,name:'Zone B',path:'RiversidePlant/ZoneB',type_key:'area',parent_uuid:id,in_scope:true}
  const site={...zone,name:'Riverside plant',path:'RiversidePlant',type_key:'site',parent_uuid:null,in_scope:false}
  const requests=[]
  const client=make(async(url)=>{requests.push(url);return Response.json(url.includes('cursor=')
    ?{schema_version:'integration-entities.v1',data:[zone],next_cursor:null}
    :{schema_version:'integration-entities.v1',data:[site],next_cursor:'abc'})})
  const all=[]
  for await (const entity of client.allEntities()) all.push(entity)
  assert.deepEqual(all,[site,zone])
  assert.match(requests[0],/\/entities$/)
  assert.match(requests[1],/\/entities\?cursor=abc$/)
  for(const invalid of [{schema_version:'integration-entities.v1',data:[{...zone,in_scope:'yes'}],next_cursor:null},{schema_version:'other',data:[],next_cursor:null},{schema_version:'integration-entities.v1',data:[{...zone,path:null}],next_cursor:null},{schema_version:'integration-entities.v1',data:[],next_cursor:3}]) {
    await assert.rejects(make(async()=>Response.json(invalid)).entities(),IotContractError)
  }
  const points=[{parameter_uuid:id,leaf_name:'Ch3Energy',path:'RiversidePlant/ZoneB/LineB/Ch3Energy'}]
  const placed=await make(async()=>Response.json({data:{...item,entity:{uuid:id,path:'RiversidePlant/ZoneB'},points}})).device(id)
  assert.deepEqual(placed.points,points)
  assert.equal(placed.entity.path,'RiversidePlant/ZoneB')
  assert.equal((await make(async()=>Response.json({data:{...item,entity:null,points:[]}})).device(id)).entity,null)
  await assert.rejects(make(async()=>Response.json({data:{...item,points:[{parameter_uuid:id,leaf_name:'x'}]}})).device(id),IotContractError)
})

// 0.6.0 adds methods and fields; nothing a 0.5 consumer calls changed. Every 0.5 read
// method still accepts the success example of its operation in the contract.
test('every 0.5 read method still accepts its contract example', async () => {
  const { readFile } = await import('node:fs/promises')
  const contract = JSON.parse(await readFile(new URL('../../../contracts/openapi/openapi.json', import.meta.url), 'utf8'))
  const example = (method, path) => contract.paths[`/integration/v1/organizations/{organization}${path}`][method].responses['200'].content['application/json'].example
  const serve = (payload) => make(async () => Response.json(payload))
  const devices = example('get', '/devices')
  assert.equal((await serve(devices).devices()).data[0].uuid, devices.data[0].uuid)
  const device = example('get', '/devices/{uuid}')
  assert.equal((await serve(device).device(device.data.uuid)).uuid, device.data.uuid)
  const alerts = example('get', '/alerts')
  assert.equal((await serve(alerts).alerts()).data.length, alerts.data.length)
  const alert = example('get', '/alerts/{uuid}')
  assert.equal((await serve(alert).alert(alert.data.uuid)).condition, alert.data.condition)
  const checkpoint = example('get', '/events/checkpoint')
  assert.equal(await serve(checkpoint).eventCheckpoint(), checkpoint.cursor)
  const events = example('get', '/events')
  assert.equal((await serve(events).events()).data.length, events.data.length)
  const latest = example('get', '/devices/{uuid}/telemetry/latest')
  assert.equal((await serve(latest).latestTelemetry(latest.device_uuid)).data.length, latest.data.length)
  const history = example('get', '/devices/{uuid}/telemetry/history')
  assert.equal((await serve(history).telemetryHistory(history.device_uuid, { parameterUuid: history.parameter_uuid, from: history.from, to: history.to })).data.length, history.data.length)
  const records = example('get', '/devices/{uuid}/telemetry/records')
  assert.equal((await serve(records).telemetryRecords(records.device_uuid, { parameterUuid: records.parameter_uuid, from: records.meta.from, to: records.meta.to, limit: records.meta.limit, pageSize: records.meta.page_size })).data.length, records.data.length)
  const bindings = example('get', '/devices/{uuid}/location-bindings')
  assert.equal((await serve(bindings).locationBindings(bindings.data[0].binding.device_uuid)).data.length, bindings.data.length)
  const fix = example('get', '/devices/{uuid}/locations/{event}')
  assert.equal((await serve(fix).locationFix(fix.data.device_uuid, fix.data.event_id, fix.version_uuid)).status, fix.data.status)
  const map = example('post', '/location-map/query')
  assert.equal((await serve(map).locationMap({ deviceUuids: map.data.devices.map((entry) => entry.device_uuid) })).trail_window, map.data.trail_window)
  const geofences = example('get', '/geofences')
  assert.equal((await serve(geofences).geofences()).length, geofences.data.length)
  const geofence = example('get', '/geofences/{uuid}')
  assert.equal((await serve(geofence).geofence(geofence.data.uuid)).uuid, geofence.data.uuid)
  const activation = example('get', '/geofences/{uuid}/activations/{batch}')
  assert.equal((await serve(activation).geofenceActivation(geofence.data.uuid, activation.data.uuid)).status, activation.data.status)
})
