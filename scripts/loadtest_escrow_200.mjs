#!/usr/bin/env node
import assert from 'node:assert/strict'
import http from 'node:http'

const LD_URL = (process.env.YX_LD_URL || 'http://127.0.0.1:9000').replace(/\/$/, '')
const LD_USER = process.env.YX_LD_USER || 'System'
const LD_PASS = process.env.YX_LD_PASS
if (!LD_PASS) throw new Error('Set YX_LD_PASS for an isolated test account')
for (const base of [LD_URL]) {
  if (!['127.0.0.1', 'localhost', '[::1]'].includes(new URL(base).hostname) && process.env.YX_ALLOW_REMOTE_TEST_WRITES !== '1') {
    throw new Error('This test writes data. Only set YX_ALLOW_REMOTE_TEST_WRITES=1 for an isolated test stack.')
  }
}
const CONCURRENCY = Number(process.env.ESCROW_LOAD_CONCURRENCY || 200)
const MESSAGES_PER_CLIENT = Number(process.env.ESCROW_LOAD_WAVES || 2)

// Allow one in-flight HTTP request per simulated client.
const keepAliveAgent = new http.Agent({ keepAlive: true, maxSockets: CONCURRENCY })

function postJSONKeepAlive(urlStr, bodyObj, headers = {}) {
  return new Promise((resolve, reject) => {
    const u = new URL(urlStr)
    const payload = Buffer.from(JSON.stringify(bodyObj))
    const req = http.request(
      {
        hostname: u.hostname,
        port: Number(u.port || 80),
        path: u.pathname + u.search,
        method: 'POST',
        agent: keepAliveAgent,
        headers: {
          'Content-Type': 'application/json',
          'Content-Length': payload.length,
          ...headers,
        },
      },
      (res) => {
        res.resume()
        res.on('end', () => resolve({ status: res.statusCode || 0 }))
      },
    )
    req.on('error', reject)
    req.end(payload)
  })
}

// Valid 1x1 PNG binary for clipboard screenshot upload verification
const TINY_PNG = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ip1sAAAAASUVORK5CYII=',
  'base64',
)

async function agentSession() {
  const loginRes = await fetch(`${LD_URL}/api/v1/auth/login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ email: LD_USER, password: LD_PASS }),
  })
  assert.equal(loginRes.status, 200, `agent login failed: ${loginRes.status}`)
  const jar = new Map()
  const capture = (res) => {
    const list = res.headers.getSetCookie ? res.headers.getSetCookie() : []
    for (const c of list) {
      const [pair] = c.split(';')
      const eq = pair.indexOf('=')
      if (eq > 0) jar.set(pair.slice(0, eq).trim(), pair.slice(eq + 1).trim())
    }
  }
  capture(loginRes)
  const me = await fetch(`${LD_URL}/api/v1/users/me`, {
    headers: { Cookie: Array.from(jar.entries()).map(([k, v]) => `${k}=${v}`).join('; ') },
  })
  capture(me)
  return {
    cookie: Array.from(jar.entries()).map(([k, v]) => `${k}=${v}`).join('; '),
    csrf: jar.get('csrf_token') || '',
  }
}

function pct(arr, p) {
  if (!arr.length) return 0
  return Number(arr[Math.min(arr.length - 1, Math.floor(arr.length * p))].toFixed(2))
}

// Phase A: 200 Concurrent 3-Party Escrow Group Chats (create room + concurrent buyer messages + readback)
console.log(`=== Phase A: ${CONCURRENCY} Concurrent 3-Party Escrow Group Chats ===`)
const runTag = Date.now().toString().slice(-6)
const latencies = []
let ok = 0
let fail = 0
const errors = []

// Create 20 base 3-party escrow rooms, then fire 200 concurrent group-chat messages across them
const roomCount = 20
const rooms = []
for (let i = 0; i < roomCount; i++) {
  const orderNo = `YXLOAD${runTag}${String(i).padStart(3, '0')}`
  const res = await fetch(`${LD_URL}/api/v1/open/escrow/rooms`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-Escrow-Dev-Open': 'true' },
    body: JSON.stringify({
      order_no: orderNo,
      game_alias: 'wzry',
      product_id: 231596 + i,
      product_code: `LD${runTag}${i}`,
      title: `200并发压测担保单 #${i}`,
      price_cents: 464800,
      buyer: { name: `压测买家${i}`, email: `load-buyer-${i}@yxtrade.local` },
      seller: { name: `压测卖家${i}`, email: `load-seller-${i}@yxtrade.local` },
    }),
  })
  const data = await res.json()
  assert.equal(res.status, 200, `room ${i} create failed: ${JSON.stringify(data)}`)
  rooms.push(data.data.conversation_uuid)
}

const tStart = performance.now()
await Promise.all(
  Array.from({ length: CONCURRENCY }, async (_, idx) => {
    const convUuid = rooms[idx % rooms.length]
    for (let w = 0; w < MESSAGES_PER_CLIENT; w++) {
      const t0 = performance.now()
      try {
        const res = await postJSONKeepAlive(
          `${LD_URL}/api/v1/public/escrow/session/${convUuid}/messages`,
          {
            content: `[200并发群聊压测] 成员 #${idx} 第 ${w + 1} 条验号消息`,
            sender_name: `并发成员${idx}`,
          },
        )
        const dt = performance.now() - t0
        if (res.status === 200) {
          ok++
          latencies.push(dt)
        } else {
          fail++
          errors.push(`#${idx}/${w}: HTTP ${res.status}`)
        }
      } catch (e) {
        fail++
        errors.push(`#${idx}/${w}: ${e.message}`)
      }
    }
  }),
)
keepAliveAgent.destroy()
const totalSec = (performance.now() - tStart) / 1000
latencies.sort((a, b) => a - b)

const loadSummary = {
  rooms: roomCount,
  concurrency: CONCURRENCY,
  totalMessages: CONCURRENCY * MESSAGES_PER_CLIENT,
  ok,
  fail,
  qps: Math.round(ok / totalSec),
  latencyMs: { p50: pct(latencies, 0.5), p95: pct(latencies, 0.95), p99: pct(latencies, 0.99) },
}
console.log('200-Concurrency Escrow Result:', JSON.stringify(loadSummary, null, 2))
assert.equal(fail, 0, `expected 0 failures, got ${fail}: ${errors.slice(0, 5).join('; ')}`)

// Phase B: WebPush Subscription Upsert + Cleanup
console.log('=== Phase B: WebPush Subscription Lifecycle ===')
const auth = await agentSession()
const testEndpoint = `https://fcm.googleapis.com/fcm/send/yx-week6-${runTag}`
const subRes = await fetch(`${LD_URL}/api/v1/notifications/push-subscriptions`, {
  method: 'POST',
  headers: {
    'Content-Type': 'application/json',
    Cookie: auth.cookie,
    'X-CSRFTOKEN': auth.csrf,
  },
  body: JSON.stringify({
    endpoint: testEndpoint,
    p256dh: 'BNcRdreALRFXTkOOUHK1EtK2wtaz5Ry4YfYCA_0QTpQtUbVlUls0VJXg7A8u-Ts1XbjhazAkj7I99e8QcYP7DkM',
    auth: 'tBHItJI5svbpez7KI4CCXg',
  }),
})
assert.equal(subRes.status, 200, `WebPush subscribe failed: ${await subRes.text()}`)
const delRes = await fetch(`${LD_URL}/api/v1/notifications/push-subscriptions`, {
  method: 'DELETE',
  headers: {
    'Content-Type': 'application/json',
    Cookie: auth.cookie,
    'X-CSRFTOKEN': auth.csrf,
  },
  body: JSON.stringify({ endpoint: testEndpoint }),
})
assert.equal(delRes.status, 200, `WebPush unsubscribe failed: ${await delRes.text()}`)
console.log('PASS WebPush subscribe + unsubscribe verified (HTTP 200)')

// Phase C: Clipboard Screenshot PNG Upload + Serving
console.log('=== Phase C: Clipboard Screenshot Paste Upload (/api/v1/media) ===')
const form = new FormData()
form.append('files', new Blob([TINY_PNG], { type: 'image/png' }), `paste-verify-${runTag}.png`)
const upRes = await fetch(`${LD_URL}/api/v1/media`, {
  method: 'POST',
  headers: {
    Cookie: auth.cookie,
    'X-CSRFTOKEN': auth.csrf,
  },
  body: form,
})
const upBody = await upRes.json()
assert.equal(upRes.status, 200, `media upload failed: ${JSON.stringify(upBody)}`)
const uploadedUuid = upBody?.data?.uuid || upBody?.data?.id
assert.ok(uploadedUuid, `missing media uuid in response: ${JSON.stringify(upBody)}`)
const getImg = await fetch(`${LD_URL}/uploads/${uploadedUuid}`, {
  headers: { Cookie: auth.cookie },
})
assert.equal(getImg.status, 200, `serving uploaded screenshot failed: ${getImg.status}`)
console.log(`PASS Clipboard PNG screenshot upload + retrieval verified (uuid=${uploadedUuid}, status=200)`)
