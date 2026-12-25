type Keys = Pick<KeyboardEvent, "key" | "metaKey" | "ctrlKey" | "shiftKey" | "altKey">

/** ⌘Z and ⇧⌘Z, or Ctrl+Z, Ctrl+Shift+Z and Ctrl+Y. */
export function historyShortcut({ key, metaKey, ctrlKey, shiftKey, altKey }: Keys): "undo" | "redo" | undefined {
  if (altKey || metaKey === ctrlKey) return undefined
  const pressed = key.toLowerCase()
  if (pressed === "z") return shiftKey ? "redo" : "undo"
  return pressed === "y" && ctrlKey && !shiftKey ? "redo" : undefined
}

const mac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform)
/** The shortcuts as this computer writes them. */
export const historyKeys = mac ? { undo: "⌘Z", redo: "⇧⌘Z" } : { undo: "Ctrl+Z", redo: "Ctrl+Shift+Z" }
