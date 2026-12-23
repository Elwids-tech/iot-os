import { createContext, useContext, useMemo, useState, type ReactNode } from "react"

/*
 * One workspace panel for the whole portal: the Ask tab holds the person's conversation
 * with the assistant (assistant/session.tsx), the other tabs hold the guides. The same
 * conversation can also be open on a page of its own (assistant/AssistantPage.tsx).
 */

export type PanelTab = "ask" | "page" | "guides"
/** A guide, at one of its headings. */
export type Guide = { slug: string; heading?: string }

export type PanelContextValue = {
  open: boolean
  tab: PanelTab
  /** Open on a tab (default Ask). */
  openPanel: (tab?: PanelTab) => void
  closePanel: () => void
  /** Open on the tab, or close when it is already open on that tab. */
  togglePanel: (tab: PanelTab) => void
  setTab: (tab: PanelTab) => void
  /** The guide being read over the tab, if any. */
  guide: Guide | null
  /** Opens a guide, or goes back from it. */
  setGuide: (guide: Guide | null) => void
}

export const PanelContext = createContext<PanelContextValue | null>(null)

export function usePanel() {
  const context = useContext(PanelContext)
  if (!context) throw new Error("usePanel must be used within the portal shell.")
  return context
}

/** Hosts the panel state; the shell renders this around the page and the panel. */
export function PanelProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false)
  const [tab, setTab] = useState<PanelTab>("page")
  const [guide, showGuide] = useState<Guide | null>(null)
  const value = useMemo<PanelContextValue>(
    () => ({
      open,
      tab,
      openPanel: (next = "ask") => {
        showGuide(null)
        setTab(next)
        setOpen(true)
      },
      closePanel: () => setOpen(false),
      togglePanel: (next) => {
        setOpen(!(open && tab === next))
        showGuide(null)
        setTab(next)
      },
      setTab: (next) => {
        showGuide(null)
        setTab(next)
      },
      guide,
      setGuide: (next) => {
        showGuide(next)
        if (!next) return
        if (!open) setTab("guides")
        setOpen(true)
      },
    }),
    [open, tab, guide],
  )
  return <PanelContext.Provider value={value}>{children}</PanelContext.Provider>
}
