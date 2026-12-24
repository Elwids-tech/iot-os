import "@iot-os/ui/globals.css"

import type { Decorator, Preview } from "@storybook/react-vite"
import { MemoryRouter } from "react-router-dom"
import { isForgeDark, isForgeLight } from "@iot-os/ui/components/forge-palette"
import { PaletteProvider } from "@iot-os/ui/components/palette"
import { SkinProvider } from "@iot-os/ui/components/skin"
import { TooltipProvider } from "@iot-os/ui/components/tooltip"

/** Links need a router; the gallery uses an in-memory one. Mirrors the three <html> axes the apps pre-paint: light/dark, dark palette and skin. */
const withAppearance: Decorator = (Story, context) => {
  const { theme, palette, skin } = context.globals
  const html = document.documentElement
  html.classList.toggle("dark", theme === "dark")
  html.style.colorScheme = theme === "dark" ? "dark" : "light"
  // Forge has palettes of its own; the older skins fall back to Dusk for them.
  html.dataset.palette = palette === "ink" ? "ink" : "dusk"
  html.dataset.forgeDark = isForgeDark(palette) ? palette : "graphite"
  html.dataset.forgeLight = isForgeLight(palette) ? palette : "mist"
  html.dataset.skin = skin
  return (
    <MemoryRouter>
      <PaletteProvider key={palette}>
        <SkinProvider key={skin}>
          <TooltipProvider>
            <div className="min-h-svh bg-background p-6 text-foreground">
              <Story />
            </div>
          </TooltipProvider>
        </SkinProvider>
      </PaletteProvider>
    </MemoryRouter>
  )
}

const preview: Preview = {
  globalTypes: {
    theme: {
      description: "Light or dark",
      toolbar: {
        title: "Theme",
        icon: "mirror",
        dynamicTitle: true,
        items: [
          { value: "dark", title: "Dark" },
          { value: "light", title: "Light" },
        ],
      },
    },
    palette: {
      description: "Palette (Graphite to White are Forge's)",
      toolbar: {
        title: "Palette",
        icon: "paintbrush",
        dynamicTitle: true,
        items: [
          { value: "dusk", title: "Dusk" },
          { value: "ink", title: "Ink" },
          { value: "graphite", title: "Graphite" },
          { value: "slate", title: "Slate" },
          { value: "black", title: "Black" },
          { value: "mist", title: "Mist (light)" },
          { value: "white", title: "White (light)" },
        ],
      },
    },
    skin: {
      description: "Skin",
      toolbar: {
        title: "Skin",
        icon: "component",
        dynamicTitle: true,
        items: [
          { value: "forge", title: "Forge" },
          { value: "console", title: "Console" },
          { value: "instrument", title: "Instrument" },
          { value: "flight-deck", title: "Flight deck" },
        ],
      },
    },
  },
  initialGlobals: { theme: "dark", palette: "graphite", skin: "forge" },
  decorators: [withAppearance],
  parameters: {
    layout: "fullscreen",
    controls: { expanded: true },
    // Phone layouts switch below 768 px (spec 033): stories pick these with `globals.viewport`.
    viewport: {
      options: {
        phone: { name: "Phone, 375 px", styles: { width: "375px", height: "812px" }, type: "mobile" },
        smallPhone: { name: "Small phone, 320 px", styles: { width: "320px", height: "640px" }, type: "mobile" },
        computer: { name: "Computer, 1280 px", styles: { width: "1280px", height: "800px" }, type: "desktop" },
      },
    },
    a11y: { test: "error" },
    options: {
      storySort: { order: ["Introduction", "Foundations", "Components", "Templates"] },
    },
  },
}

export default preview
