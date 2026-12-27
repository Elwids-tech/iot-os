import { afterEach, describe, expect, it, vi } from "vitest"
import { clientId } from "./client-id"

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/
const sources = import.meta.glob("../**/*.{ts,tsx}", { query: "?raw", import: "default", eager: true }) as Record<string, string>

afterEach(() => vi.unstubAllGlobals())

describe("clientId", () => {
  it("is a v4 UUID on plain HTTP, where randomUUID does not exist", () => {
    vi.stubGlobal("crypto", { getRandomValues: crypto.getRandomValues.bind(crypto) })
    expect(clientId()).toMatch(uuid)
  })
  it("is the only caller of randomUUID in the portal", () => {
    const bare = Object.entries(sources).filter(([file, text]) => !/client-id(\.test)?\.ts$/.test(file) && text.includes("randomUUID("))
    expect(bare.map(([file]) => file)).toEqual([])
  })
})
