import { describe, expect, it } from "vitest"
import { follow, looseIn, mentionAt, named, nearest, offered, standing, thingsOf, withName, type MentionableGroup, type Tag } from "./mentions"

const tag = (name: string, at: number, uuid = name): Tag => ({ kind: "device", uuid, name, at })
const at = (text: string, tags: Tag[] = []) => mentionAt(text, text.length, tags)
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
    expect(at("@Pump 1 is off", [tag("Pump 1", 0)])).toBeNull()
    expect(at("@Pump 1 and @Pu", [tag("Pump 1", 0)])).toEqual({ start: 12, query: "Pu" })
  })

  it("is written in place of what was typed", () => {
    expect(withName("Show @pu", 5, 8, "Pump 1")).toEqual({ text: "Show @Pump 1 ", caret: 13 })
    expect(withName("Show @pu today", 5, 8, "Pump 1")).toEqual({ text: "Show @Pump 1 today", caret: 13 })
  })

})

describe("a tag", () => {
  const two = "@Fan and @Fan"
  const fans = [tag("Fan", 0, "north"), tag("Fan", 9, "south")]
  /** The tags after typing, deleting or pasting so that the text and caret are these. */
  const after = (text: string, caret: number, before = two, tags = fans) => follow(tags, before, text, caret).map(({ uuid, at }) => [uuid, at])

  it("moves with the text around it", () => {
    expect(after("Is @Fan and @Fan", 3)).toEqual([["north", 3], ["south", 12]])
    expect(after("@Fan, and @Fan", 5)).toEqual([["north", 0], ["south", 10]])
    expect(after("@Fan and @Fan on?", 17)).toEqual([["north", 0], ["south", 9]])
  })

  it("is none any more once its name is changed", () => {
    expect(after("@Fa and @Fan", 3)).toEqual([["south", 8]])
    expect(after("@Fan2 and @Fan", 5)).toEqual([["south", 10]])
    expect(after("a@Fan and @Fan", 1)).toEqual([["south", 10]])
    expect(after("", 0)).toEqual([])
  })

  it("stays the right one of two with the same name", () => {
    expect(after(" and @Fan", 0)).toEqual([["south", 5]])
    expect(after("@Fan and ", 9)).toEqual([["north", 0]])
    expect(after("@Fan ", 0, "@Fan @Fan ", [tag("Fan", 0, "north"), tag("Fan", 5, "south")])).toEqual([["south", 0]])
    expect(after("@Fan ", 5, "@Fan @Fan ", [tag("Fan", 0, "north"), tag("Fan", 5, "south")])).toEqual([["north", 0]])
  })

  it("stands in a sent message only where its thing is named", () => {
    const things = [tag("Pump 1", 0), tag("Pump 12", 0)]
    const stood = (text: string, all: Tag[] = things) => standing(text, all).map(({ uuid, at }) => [uuid, at])
    expect(stood("@Pump 12, @Pump 1 and @Pump 1 again, not @Pump 3 or ops@Pump 1")).toEqual([["Pump 12", 0], ["Pump 1", 10], ["Pump 1", 22]])
    expect(stood(two, fans)).toEqual([["north", 0], ["south", 9]])
    expect(stood("@nobody", [])).toEqual([])
    expect(thingsOf(standing("@Pump 1 and @Pump 1", things)).map(({ uuid }) => uuid)).toEqual(["Pump 1"])
  })

  it("is found for a name written by hand, and for no other @", () => {
    const loose = looseIn("Is @pump 1, or @nobody at ops@example.com @ noon", [])
    expect(loose.map(({ at, words }) => [at, words])).toEqual([[3, ["pump", "pump 1", "pump 1, or"]], [15, ["nobody", "nobody at", "nobody at ops@example.com"]]])
    const things = [tag("Pump", 0), tag("Pump 1", 0), tag("Pump 12", 0)]
    expect(loose.map((one) => named(one, things)?.uuid)).toEqual(["Pump 1", undefined])
    // Two have the name: the person chooses.
    expect(named(looseIn("@Fan is off", [])[0], fans)).toBeNull()
    expect(looseIn(two, fans)).toEqual([])
  })
})

describe("what is offered", () => {
  it("has the nearest name first", () => {
    const groups = [devices("Cold room fan", "Hall humidity"), automations("Humidity too high")]
    expect(nearest(groups, "hum", 6).map((group) => group.things.map((one) => one.name))).toEqual([["Humidity too high"], ["Hall humidity", "Cold room fan"]])
    expect(nearest(groups, "", 1).map((group) => [group.label, group.things.length])).toEqual([["Devices", 1], ["Automations", 1]])
    expect(nearest([devices()], "", 3)).toEqual([])
  })

  it("leaves out what no longer matches while the next ones are looked up", () => {
    const groups = [devices("Pump 1", "Pump 2", "Fan")]
    const names = (stale: boolean) => offered(groups, "pump", stale).flatMap((group) => group.things.map((one) => one.name))
    expect(names(true)).toEqual(["Pump 1", "Pump 2"])
    expect(names(false)).toEqual(["Pump 1", "Pump 2", "Fan"])
  })
})
