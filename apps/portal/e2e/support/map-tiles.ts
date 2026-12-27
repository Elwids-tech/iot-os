import type { Page } from "@playwright/test"

/** A transparent pixel. */
const BLANK_TILE = Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==", "base64")

/** Maps draw blank street tiles, so a spec with a map needs no outside server. */
export function mockMapTiles(page: Page) {
  return page.route("https://tile.openstreetmap.org/**", (route) =>
    route.fulfill({ contentType: "image/png", headers: { "Access-Control-Allow-Origin": "*" }, body: BLANK_TILE }),
  )
}
