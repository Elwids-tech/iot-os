import { StrictMode } from "react"
import { createRoot } from "react-dom/client"
import "@iot-os/ui/globals.css"
import { ThemeProvider } from "next-themes"
import { SkinProvider } from "@iot-os/ui/components/skin"
import { PaletteProvider } from "@iot-os/ui/components/palette"
import { reloadOnStaleChunks } from "@iot-os/ui/lib/stale-chunks"
import { App } from "./App"

reloadOnStaleChunks()
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ThemeProvider attribute="class" defaultTheme="dark" enableSystem disableTransitionOnChange>
      <SkinProvider>
        <PaletteProvider>
          <App />
        </PaletteProvider>
      </SkinProvider>
    </ThemeProvider>
  </StrictMode>,
)
