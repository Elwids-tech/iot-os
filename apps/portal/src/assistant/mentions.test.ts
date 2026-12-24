import { describe, expect, it } from "vitest"
import { mentionAt, nearest, offered, stillNamed, withName, withoutMark, type MentionableGroup } from "./mentions"

const at = (text: string, named: { name: string }[] = []) => mentionAt(text, text.length, named)
const devices = (...names: string[]): MentionableGroup => ({ kind: "device", label: "Devices", things: names.map((name) => ({ kind: "device", uuid: name, name })) })
const automations = (...names: string[]): MentionableGroup => ({ kind: "automation", label: "Automations", things: names.map((name) => ({ kind: "automation", uuid: name, name })) })

describe("a name after @", () => {
  it("is what stands between the last @ and the caret", () => {
    expect(at("@")).toEqual({ start: 0, query: "" })
    expect(at("Compare @pump 1 with @pu")).toEqual({ start: 21, query: "pu" })
    expect(at("Show (@cold room")).toEqual({ start: 6, query: "cold room" })
    expect(mentionAt("Show @pump today", 8)).toEqual({ start: 5, query: "pu" })
    expect(mentionAt("Show @pump", 5)).toBeNull()
    expect(at("Show pumps")).toBeNull()
  })

  it("is not an address, another line, or an @ on its own", () => {
    expect(at("Write to ops@example.com")).toBeNull()
    expect(at("@pump\nand")).toBeNull()
    expect(at("meet @ noon")).toBeNull()
    expect(at(`@${"a".repeat(61)}`)).toBeNull()
  })

  it("ends behind a name that was chosen", () => {
    const named = [{ name: "Pump 1" }]
    expect(at("@Pump 1 is off", named)).toBeNull()
    expect(at("@Pump 1 and @Pu", named)).toEqual({ start: 12, query: "Pu" })
  })

  it("is written in place of what was typed", () => {
    expect(withName("Show @pu", 5, 8, "Pump 1")).toEqual({ text: "Show @Pump 1 ", caret: 13 })
    expect(withName("Show @pu today", 5, 8, "Pump 1")).toEqual({ text: "Show @Pump 1 today", caret: 13 })
  })

  it("goes with the message for as long as the text names it", () => {
    const mentions = [{ name: "Pump 1" }, { name: "Pump 2" }]
    expect(stillNamed(mentions, "@Pump 1 and @Pump 2", "@Pump 1 and @Pump")).toEqual([{ name: "Pump 1" }])
    // Added without its name in the text, it is not the text's to take away.
    expect(stillNamed(mentions, "@Pump 1", "@Pump 1 now")).toEqual(mentions)
    expect(withoutMark("Is @Pump 1 on?", "Pump 1")).toBe("Is Pump 1 on?")
  })
})

describe("what is offered", () => {
  it("has the nearest name first", () => {
    const groups = [devices("Cold room fan", "Hall humidity"), automations("Humidity too high")]
    expect(nearest(groups, "hum", 6).map((group) => group.things.map((one) => one.name))).toEqual([["Humidity too high"], ["Hall humidity", "Cold room fan"]])
    expect(nearest(groups, "", 1).map((group) => [group.label, group.things.length])).toEqual([["Devices", 1], ["Automations", 1]])
    expect(nearest([devices()], "", 3)).toEqual([])
  })

  it("leaves out what is named already, and what no longer matches while the next ones are looked up", () => {
    const groups = [devices("Pump 1", "Pump 2", "Fan")]
    const names = (stale: boolean) => offered(groups, "pump", stale, [{ kind: "device", uuid: "Pump 1", name: "Pump 1" }]).flatMap((group) => group.things.map((one) => one.name))
    expect(names(true)).toEqual(["Pump 2"])
    expect(names(false)).toEqual(["Pump 2", "Fan"])
  })
})
