// The seeded super administrator's sign-in for the checks that act as one. Super
// administrators must have two-step sign-in (spec 034), so the first sign-in on an
// environment sets it up, as the portal's setup page does; `state` (a JSON file beside
// the environment) keeps the key for the next one. Disposable environments only.
import assert from "node:assert/strict"
import { createHmac } from "node:crypto"
import { existsSync, readFileSync, writeFileSync } from "node:fs"

/** The authenticator app's code for a base32 key (RFC 6238). */
export function totp(key, at = Date.now()) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
  let bits = ""
  for (const c of key.replace(/[\s=]/g, "").toUpperCase()) bits += alphabet.indexOf(c).toString(2).padStart(5, "0")
  const counter = Buffer.alloc(8)
  counter.writeBigUInt64BE(BigInt(Math.floor(at / 30000)))
  const sum = createHmac("sha1", Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)))).update(counter).digest()
  return String((sum.readUInt32BE(sum[19] & 15) & 0x7fffffff) % 1_000_000).padStart(6, "0")
}

/** Signs a Playwright request context in as the super administrator. */
export async function signInSuperAdmin(request, { api, origin, state, email = "super-admin@example.test", password = "password" }) {
  async function send(method, path, data, expected = [200]) {
    const cookie = (await request.storageState()).cookies.find((c) => c.name === "XSRF-TOKEN")
    const response = await request.fetch(api + path, {
      method,
      data,
      headers: { Accept: "application/json", Origin: origin, Referer: origin + "/", "X-XSRF-TOKEN": decodeURIComponent(cookie?.value ?? "") },
    })
    assert.ok(expected.includes(response.status()), `${method} ${path}: ${response.status()} ${await response.text()}`)
    return response.status() === 204 ? null : response.json().catch(() => null)
  }
  const saved = state && existsSync(state) ? JSON.parse(readFileSync(state, "utf8")) : null
  await request.get(api + "/sanctum/csrf-cookie", { headers: { Origin: origin } })
  await send("POST", "/api/v1/auth/login", { email, password }, saved ? [202] : [200])
  if (saved) {
    // Each recovery code works once and never waits for the next half minute, as a code would.
    await send("POST", "/api/v1/auth/two-step", { recovery_code: saved.codes.shift() })
    writeFileSync(state, JSON.stringify(saved), { mode: 0o600 })
    return
  }
  await send("POST", "/api/v1/auth/confirm-password", { password }, [200, 201, 204])
  const started = await send("POST", "/api/v1/me/two-step")
  const key = started.setup_key ?? started.data.setup_key
  const confirmed = await send("POST", "/api/v1/me/two-step/confirm", { code: totp(key) })
  if (state) writeFileSync(state, JSON.stringify({ codes: confirmed.recovery_codes ?? confirmed.data.recovery_codes }), { mode: 0o600 })
}
