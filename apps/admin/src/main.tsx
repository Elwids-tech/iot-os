import { StrictMode } from "react"
import { createRoot } from "react-dom/client"
import "@iot-os/ui/globals.css"
import { ThemeProvider } from "next-themes"
import { SkinProvider } from "@iot-os/ui/components/skin"
import { PaletteProvider } from "@iot-os/ui/components/palette"
import { reloadOnStaleChunks } from "@iot-os/ui/lib/stale-chunks"
import { loadPlatform } from "@iot-os/api-client"
import { App } from "./App"
import { apiUrl } from "./lib/api-client"

reloadOnStaleChunks()
const root = createRoot(document.getElementById("root")!)
// The platform's name first, so that the sign-in page never shows an old one (spec 049).
void loadPlatform(apiUrl).then(() => root.render(
  <StrictMode>
    <ThemeProvider attribute="class" defaultTheme="dark" enableSystem disableTransitionOnChange>
      <SkinProvider>
        <PaletteProvider>
          <App />
        </PaletteProvider>
      </SkinProvider>
    </ThemeProvider>
  </StrictMode>,
))
