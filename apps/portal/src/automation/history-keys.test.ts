import { expect, it } from "vitest"
import { historyShortcut } from "./history-keys"

const press = (key: string, held: Partial<Record<"metaKey" | "ctrlKey" | "shiftKey" | "altKey", boolean>> = {}) =>
  historyShortcut({ key, metaKey: false, ctrlKey: false, shiftKey: false, altKey: false, ...held })

it("undoes and redoes with the keys of a Mac and of Windows", () => {
  expect(press("z", { metaKey: true })).toBe("undo")
  expect(press("Z", { metaKey: true, shiftKey: true })).toBe("redo")
  expect(press("z", { ctrlKey: true })).toBe("undo")
  expect(press("Z", { ctrlKey: true, shiftKey: true })).toBe("redo")
  expect(press("y", { ctrlKey: true })).toBe("redo")
})
it("leaves other keys alone", () => {
  expect(press("z")).toBeUndefined()
  expect(press("y", { metaKey: true })).toBeUndefined()
  expect(press("z", { ctrlKey: true, altKey: true })).toBeUndefined()
})
