import { describe, expect, it } from "vitest"
import { readMissing } from "./model"

describe("readMissing", () => {
  const parameters = [{ uuid: "a" }, { uuid: "b" }]

  it("asks again only for parameters with no reading yet", async () => {
    const asked: string[] = []
    const read = async (parameter: { uuid: string }) => {
      asked.push(parameter.uuid)
      return parameter.uuid === "a" ? 1 : undefined
    }
    const first = await readMissing(parameters, undefined, read)
    const second = await readMissing(parameters, first, read)
    expect(asked).toEqual(["a", "b", "b"])
    expect(second.map((row) => row.reading)).toEqual([1, undefined])
  })
})
