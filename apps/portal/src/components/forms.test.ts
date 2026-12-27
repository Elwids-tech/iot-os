import { describe, expect, it } from "vitest"
import { ApiError } from "@iot-os/api-client"
import { errorMessage } from "./forms"

const conflict = (payload: unknown) => errorMessage(new ApiError(409, payload))
const stale = /^Another change was saved while you were editing\./

describe("errorMessage on a 409", () => {
  it("says another change was saved for a stale revision", () => {
    for (const payload of [null, {}, { message: "" }, { message: "Changed" }, { message: "Layout changed." },
      { message: "This profile was changed by another author. Reload it before saving.", code: "profile.draft_conflict" }])
      expect(conflict(payload)).toMatch(stale)
  })
  it("gives the server's reason for any other conflict", () => {
    for (const message of ["A command for this parameter is already outstanding, sent by Operator. Wait for its outcome.",
      "This source is already assigned to another device.", "The geofence changed. Reload before saving."])
      expect(conflict({ message })).toBe(message)
  })
})
