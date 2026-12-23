import * as React from "react"

/**
 * The Forge skin's palettes (ADR-066). Each theme keeps its own choice, so switching
 * between light and dark returns to the one the person picked. `tokens.css` holds the
 * colours; without an attribute it shows the first of each list.
 */
export const forgeDarkPalettes = [
  { value: "graphite", label: "Graphite", description: "Soft neutral grey" },
  { value: "slate", label: "Slate", description: "Soft blue-grey" },
  { value: "black", label: "Black", description: "Pure black, maximum contrast" },
] as const
export const forgeLightPalettes = [
  { value: "mist", label: "Mist", description: "Soft light grey" },
  { value: "white", label: "White", description: "Pure white" },
] as const

export type ForgeDark = (typeof forgeDarkPalettes)[number]["value"]
export type ForgeLight = (typeof forgeLightPalettes)[number]["value"]

// index.html sets the attributes from these keys before first paint; keep them in sync.
export const FORGE_DARK_STORAGE_KEY = "iot-forge-dark"
export const FORGE_LIGHT_STORAGE_KEY = "iot-forge-light"

export const isForgeDark = (value: unknown): value is ForgeDark =>
  forgeDarkPalettes.some((palette) => palette.value === value)
export const isForgeLight = (value: unknown): value is ForgeLight =>
  forgeLightPalettes.some((palette) => palette.value === value)

const listeners = new Set<() => void>()
const subscribe = (listener: () => void) => {
  listeners.add(listener)
  return () => void listeners.delete(listener)
}

function choose(attribute: "forgeDark" | "forgeLight", key: string, value: string) {
  document.documentElement.dataset[attribute] = value
  try {
    localStorage.setItem(key, value)
  } catch {
    // Storage can be blocked; the palette still applies for this page.
  }
  listeners.forEach((listener) => listener())
}

const setDark = (value: ForgeDark) => choose("forgeDark", FORGE_DARK_STORAGE_KEY, value)
const setLight = (value: ForgeLight) => choose("forgeLight", FORGE_LIGHT_STORAGE_KEY, value)

/** The Forge palettes in use. They live on <html>, so no provider is needed. */
export function useForgePalettes() {
  const dark = React.useSyncExternalStore(subscribe, () => document.documentElement.dataset.forgeDark)
  const light = React.useSyncExternalStore(subscribe, () => document.documentElement.dataset.forgeLight)
  return {
    dark: isForgeDark(dark) ? dark : "graphite",
    light: isForgeLight(light) ? light : "mist",
    setDark,
    setLight,
  }
}
