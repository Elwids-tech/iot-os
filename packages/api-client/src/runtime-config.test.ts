import { afterEach, describe, expect, it, vi } from "vitest"
import { PLATFORM_NAME, loadPlatform, platformName, runtimeAddress, runtimeApiUrl, runtimeBrand, runtimeConfig } from "./runtime-config"

// The one fixture the portal's inline bootstrap also tests against (spec 036). It is a
// script that sets window.__IOT_CONFIG__, so it is run, not parsed.
const fixture = "../../../apps/portal/src/lib/__fixtures__/runtime-config.branded.js"

function load(script: string, origin = "https://acme.example.com") {
  const window: Record<string, unknown> = { location: { origin } }
  new Function("window", script)(window)
  vi.stubGlobal("window", window)
}

afterEach(() => vi.unstubAllGlobals())

describe("runtime config", () => {
  it("reads the brand and address of a name under the platform's domain", async () => {
    vi.stubGlobal("window", { location: { origin: "https://acme.example.com" } })
    await import(/* @vite-ignore */ new URL(fixture, import.meta.url).href)

    expect(runtimeAddress()).toEqual({ kind: "name", host: "acme.example.com", state: "active" })
    expect(runtimeBrand()).toMatchObject({ product_name: "Acme Monitor", short_name: "Acme", powered_by: "IoT OS", logo_dark: null })
    expect(runtimeApiUrl("http://build.example")).toBe("https://api.example.com")
    expect(runtimeConfig("VITE_ADMIN_URL", "http://build.example")).toBe("http://build.example")
    expect(runtimeConfig("environment")).toBe("production")
  })

  it("takes an empty API address on an address to mean this origin", () => {
    load('window.__IOT_CONFIG__ = {"VITE_API_URL":"","address":{"kind":"domain","host":"portal.example.org","state":"active"},"brand":null};', "https://portal.example.org")

    expect(runtimeApiUrl("http://build.example")).toBe("https://portal.example.org")
    expect(runtimeBrand()).toBeNull()
  })

  it("is the platform's own address without an address, as before", () => {
    load('window.__IOT_CONFIG__ = {"VITE_API_URL":"","environment":"local"};', "http://localhost:5173")

    expect(runtimeAddress()).toBeNull()
    expect(runtimeBrand()).toBeNull()
    expect(runtimeApiUrl("http://build.example")).toBe("http://build.example")
  })

  it("draws the deployment's platform name, else the built-in one", () => {
    load('window.__IOT_CONFIG__ = {"VITE_API_URL":"","environment":"local","platform_name":"Northwind Cloud"};', "http://localhost:5173")
    expect(platformName()).toBe("Northwind Cloud")

    load('window.__IOT_CONFIG__ = {"VITE_API_URL":"","environment":"local","platform_name":"  "};', "http://localhost:5173")
    expect(platformName()).toBe(PLATFORM_NAME)

    load('window.__IOT_CONFIG__ = {"VITE_API_URL":"","environment":"local"};', "http://localhost:5173")
    expect(platformName()).toBe(PLATFORM_NAME)
  })

  it("has no brand on a host that is not in use", () => {
    load('window.__IOT_CONFIG__ = {"VITE_API_URL":"","address":{"state":"not_in_use"}};')

    expect(runtimeAddress()).toBeNull()
    expect(runtimeBrand()).toBeNull()
    expect(runtimeApiUrl("http://build.example")).toBe("http://build.example")
  })
})

describe("the platform's own values", () => {
  const container = 'window.__IOT_CONFIG__ = {"VITE_API_URL":"https://api.example.com","VITE_MAP_STYLE_URL":"https://maps.example.com/old.json","platform_name":"Old Name"};'
  const answering = (body: unknown, status = 200) => {
    const asked = vi.fn(async (..._: Parameters<typeof fetch>) => new Response(typeof body === "string" ? body : JSON.stringify(body), { status }))
    vi.stubGlobal("fetch", asked)
    return asked
  }
  const kept = () => [platformName(), runtimeConfig("VITE_MAP_STYLE_URL"), runtimeConfig("VITE_API_URL")]

  it("lie over the container's", async () => {
    load(container)
    const asked = answering({ data: { name: "Northwind Cloud", url: null, map_style_url: "https://maps.example.com/new.json" } })
    await loadPlatform("https://api.example.com/")

    expect(asked.mock.calls[0][0]).toBe("https://api.example.com/api/v1/platform")
    expect(kept()).toEqual(["Northwind Cloud", "https://maps.example.com/new.json", "https://api.example.com"])
  })

  it("bring the built-in map back when no style is chosen", async () => {
    load(container)
    answering({ data: { name: "Old Name", url: null, map_style_url: null } })
    await loadPlatform("https://api.example.com")

    expect(runtimeConfig("VITE_MAP_STYLE_URL")).toBeUndefined()
  })

  it("are used where no container set any, as in development", async () => {
    vi.stubGlobal("window", { location: { origin: "http://localhost:5173" } })
    answering({ data: { name: "Northwind Cloud", url: null, map_style_url: null } })
    await loadPlatform("http://127.0.0.1:8001")

    expect(platformName()).toBe("Northwind Cloud")
  })

  it("leave the container's in place when the API refuses, or answers something else", async () => {
    for (const [body, status] of [[{ message: "Too many requests" }, 429], ["<html>", 200], [{ data: [] }, 200], ["null", 200]] as const) {
      load(container)
      answering(body, status)
      await loadPlatform("https://api.example.com")

      expect(kept()).toEqual(["Old Name", "https://maps.example.com/old.json", "https://api.example.com"])
    }
  })

  it("are waited for no longer than 2 seconds", async () => {
    load(container)
    const limit = vi.spyOn(AbortSignal, "timeout").mockReturnValue(AbortSignal.abort())
    vi.stubGlobal("fetch", (_: unknown, { signal }: { signal: AbortSignal }) => new Promise((_, refuse) => (signal.aborted ? refuse(signal.reason) : signal.addEventListener("abort", () => refuse(signal.reason)))))
    await loadPlatform("https://api.example.com")

    expect(limit).toHaveBeenCalledWith(2_000)
    expect(kept()[0]).toBe("Old Name")
    limit.mockRestore()
  })

  it("are not asked for on an account's address", async () => {
    const asked = answering({ data: { name: "Northwind Cloud", url: null, map_style_url: null } })
    for (const address of ['{"kind":"name","host":"acme.example.com","state":"active"}', '{"state":"not_in_use"}']) {
      load(`window.__IOT_CONFIG__ = {"platform_name":"IoT OS","address":${address}};`)
      await loadPlatform("https://api.example.com")
    }

    expect(asked).not.toHaveBeenCalled()
    expect(platformName()).toBe("IoT OS")
  })
})
