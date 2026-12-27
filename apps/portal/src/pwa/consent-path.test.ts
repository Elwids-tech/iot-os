import { describe, expect, it } from "vitest"
import { matchRoutes } from "react-router-dom"
import { isConsentPath } from "./consent-path"

describe("isConsentPath", () => {
  it("covers every spelling the router draws the consent page for", () => {
    for (const path of ["/connect", "/connect/", "/Connect", "/CONNECT//", "/%63onnect", "/%43ONNECT"]) {
      expect(matchRoutes([{ path: "connect" }], path), path).not.toBeNull()
      expect(isConsentPath(path), path).toBe(true)
    }
    for (const path of ["/authorize", "/Authorize/", "/%61uthorize"]) {
      expect(matchRoutes([{ path: "authorize" }], path), path).not.toBeNull()
      expect(isConsentPath(path), path).toBe(true)
    }
  })
  it("leaves other pages to the app shell", () => {
    for (const path of ["/", "/connections", "/connect/x", "/authorize/x", "/authorized", "/organizations/a/connections", "/%"]) expect(isConsentPath(path), path).toBe(false)
  })
})
