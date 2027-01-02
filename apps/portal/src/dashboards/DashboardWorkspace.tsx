import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { createPortal } from "react-dom"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useLocation, useNavigate, useSearchParams } from "react-router-dom"
import {
  ApiError,
  type AssistantPanelChanges,
  type Dashboard,
  type DashboardView,
  type DashboardWidget,
  type DashboardCapabilities,
} from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { PageHeader, PhoneBarContext } from "@iot-os/ui/components/page-header"
import { usePanelGap } from "@iot-os/ui/components/skin"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog"
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
} from "@iot-os/ui/components/alert-dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@iot-os/ui/components/dropdown-menu"
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@iot-os/ui/components/empty"
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Field, FieldGroup, FieldLabel } from "@iot-os/ui/components/field"
import { Input } from "@iot-os/ui/components/input"
import { Toggle } from "@iot-os/ui/components/toggle"
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@iot-os/ui/components/popover"
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from "@iot-os/ui/components/command"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@iot-os/ui/components/sheet"
import { cn } from "@iot-os/ui/lib/utils"
import {
  ArchiveIcon,
  ArchiveRestoreIcon,
  ChevronDownIcon,
  ChevronsUpDownIcon,
  CopyIcon,
  DownloadIcon,
  FileJsonIcon,
  GripVerticalIcon,
  HistoryIcon,
  LinkIcon,
  MaximizeIcon,
  MonitorIcon,
  LayoutDashboardIcon,
  MoreHorizontalIcon,
  NetworkIcon,
  PanelRightIcon,
  PencilIcon,
  PlusIcon,
  SaveIcon,
  Settings2Icon,
  Share2Icon,
  StarIcon,
  Trash2Icon,
} from "lucide-react"
import { toast } from "sonner"
import { periodLabel, usePageContext } from "../assistant/pageContext"
import { useAssistantDashboard } from "../assistant/session"
import { api } from "../lib/api"
import { usePortalOrigin } from "../lib/portal-origin"
import { Confirm, errorMessage, RequestError } from "../components/forms"
import { useDirtyContext, useUnsaved } from "../lib/unsaved"
import {
  absoluteError,
  appendLayout,
  cleanLayouts,
  compactLayouts,
  GRID_COLUMNS,
  withCompactLayouts,
  takePanels,
  giveBackPanels,
  dashboardPath,
  fileName,
  PANEL_LABELS,
  PRESET_LABELS,
  readView,
  resolveRange,
  responsiveLayouts,
  rowsFor,
  saveFile,
  toCsv,
  widgetError,
  writeView,
} from "./model"
import { PanelEditor } from "./PanelEditor"
import { AddPanelDialog } from "./AddPanelDialog"
import { PanelBody, widgetRegistry } from "./registry"
import { DashboardGrid } from "./DashboardGrid"
import { TimeControls } from "./TimeControls"
import { ContextRail } from "./ContextRail"
import { panelCsvRows, refreshPanels } from "./panelData"
import { LinksDialog } from "./links"
import { PlacesDialog } from "./PlacesDialog"
import { VersionHistory } from "./VersionHistory"
import { ShareDialog } from "./ShareDialog"
import { dashboardAbilities, useEntityCapabilities } from "./access"
import { DuplicateDialog, SettingsDialog } from "./LibraryDialogs"
import { downloadJson, exported } from "./importExport"
import { clientId } from "../lib/client-id"

/**
 * A title-row action's label: icon only on small phones, and between 768 and 1280 px,
 * where the row also holds the time range and the title needs the room.
 */
const ACTION_LABEL = "max-sm:sr-only md:max-xl:sr-only @max-5xl/bar:sr-only"

const COLS = GRID_COLUMNS
const RAIL_KEY = "iot-dashboard-rail"
// Per-viewer Status display by panel id; absent means fit automatically.
const DISPLAY_KEY = "iot-dashboard-status-display"
const NO_CSV: DashboardWidget["type"][] = ["text", "controls", "location", "alerts"]

function readStorage<T>(key: string, fallback: T): T {
  try {
    const value = localStorage.getItem(key)
    return value ? (JSON.parse(value) as T) : fallback
  } catch {
    return fallback
  }
}
function writeStorage(key: string, value: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(value))
  } catch {
    // Storage can be blocked; the choice lasts for this page.
  }
}

/** What a person puts in a dashboard, to tell whether a draft changed; the grid may restate layouts by itself. */
const content = ({ name, widgets, defaults }: Dashboard) => JSON.stringify([name, widgets, defaults])

export function DashboardWorkspace({
  org,
  saved,
  capabilities,
}: {
  org: string
  saved: Dashboard
  capabilities: DashboardCapabilities
}) {
  const abilities = dashboardAbilities(saved, capabilities)
  const canEdit = abilities.edit
  const canPlace = useEntityCapabilities(org).manage
  /** The panel whose links to other dashboards are being chosen. */
  const [linking, setLinking] = useState<DashboardWidget | null>(null)
  const location = useLocation(),
    navigate = useNavigate(),
    cache = useQueryClient()
  const [params, setParams] = useSearchParams()
  const gap = usePanelGap()
  // Phones (under 768 px) read dashboards; editing needs a larger screen (FR-006), so a
  // link that asks to edit opens the dashboard to read there.
  const phone = useIsMobile()
  const [draft, setDraft] = useState<Dashboard | null>(() =>
    location.state?.edit && canEdit && !phone ? structuredClone(saved) : null,
  )
  const [base, setBase] = useState(saved)
  const latestDraft = useRef(draft)
  latestDraft.current = draft
  const dashboard = draft ?? saved
  const [editor, setEditor] = useState<DashboardWidget | null>(null)
  const [editorDirty, setEditorDirty] = useState(false)
  const [editorDiscard, setEditorDiscard] = useState(false)
  const [addOpen, setAddOpen] = useState(false)
  const [addKey, setAddKey] = useState(0)
  const addPlacement = useRef<"available" | "bottom">("available")
  const [revealWidget, setRevealWidget] = useState<string | null>(null)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [dialog, setDialog] = useState<
    "settings" | "duplicate" | "history" | "delete" | "share" | "places" | null
  >(null)
  const [discard, setDiscard] = useState(false)
  const [saving, setSaving] = useState(false)
  const [starring, setStarring] = useState(false)
  const [archiving, setArchiving] = useState(false)
  // Archived dashboards are read-only (the API sends no edit or share ability) until restored.
  const archived = Boolean(saved.archived_at)
  const [error, setError] = useState<unknown>(null)
  const [invalidPanel, setInvalidPanel] = useState<string | null>(null)
  const [breakpoint, setBreakpoint] = useState("lg")
  const [railOpen, setRailOpen] = useState(() => readStorage(RAIL_KEY, false))
  const [displays, setDisplays] = useState<
    Record<string, "cells" | "table">
  >(() => readStorage(DISPLAY_KEY, {}))
  const panelContent = useRef(new Map<string, HTMLDivElement>())
  useEffect(() => {
    if (!revealWidget || editor) return
    const frame = requestAnimationFrame(() => {
      panelContent.current.get(revealWidget)?.scrollIntoView({ block: "center" })
      setRevealWidget(null)
    })
    return () => cancelAnimationFrame(frame)
  }, [revealWidget, editor])
  const { setDirty } = useDirtyContext()
  const draftDirty = Boolean(
    draft && JSON.stringify(draft) !== JSON.stringify(base),
  )
  const dirty = draftDirty || editorDirty
  const view = readView(params, saved.defaults)
  const rangeKey = JSON.stringify(view.range)
  // Absolute ranges stay fixed; relative panels resolve their window per fetch.
  const window = useMemo(() => resolveRange(view.range), [rangeKey])
  usePageContext({
    item: { kind: "dashboard", uuid: saved.uuid, name: saved.name },
    range:
      view.range.mode === "relative"
        ? { preset: PRESET_LABELS[view.range.preset], label: PRESET_LABELS[view.range.preset] }
        : { from: view.range.from, to: view.range.to, label: periodLabel(view.range.from, view.range.to) },
    editing: dirty,
  })
  const compare = params.get("compare") === "1"
  const kiosk = params.get("kiosk") === "1"
  const linkOrigin = usePortalOrigin(org)
  const editorParam = params.get("edit-panel")
  const list = useQuery({
    queryKey: ["dashboards", org],
    queryFn: () => api.dashboards(org),
  })
  async function setArchived(archive: boolean) {
    setArchiving(true)
    try {
      await (archive ? api.archiveDashboard(org, saved.uuid) : api.restoreDashboard(org, saved.uuid))
      await cache.invalidateQueries({ queryKey: ["dashboard", org, saved.uuid] })
      void cache.invalidateQueries({ queryKey: ["dashboards", org] })
      toast.success(archive ? `Archived ${saved.name}` : `Restored ${saved.name}`)
    } catch (e) {
      toast.error(errorMessage(e))
    } finally {
      setArchiving(false)
    }
  }
  const save = useCallback(async () => {
    if (!draft || saving) return false
    if (editorDirty) {
      setError(
        new Error("Apply or cancel your panel edits before saving the dashboard."),
      )
      return false
    }
    if (!draft.name.trim()) {
      setError(new Error("Enter a dashboard name."))
      return false
    }
    const invalid = draft.widgets.find((w) => widgetError(w))
    if (invalid) {
      setInvalidPanel(invalid.id)
      setError(
        new Error(`${invalid.title.trim() || "Untitled panel"}: ${widgetError(invalid)}`),
      )
      return false
    }
    setSaving(true)
    setError(null)
    setInvalidPanel(null)
    try {
      const next = await api.updateDashboard(org, saved.uuid, {
        name: draft.name.trim(),
        widgets: draft.widgets,
        layouts: compactLayouts(cleanLayouts(draft.layouts)),
        defaults: draft.defaults,
        revision: base.revision,
      })
      cache.setQueryData(["dashboard", org, saved.uuid], next)
      void cache.invalidateQueries({ queryKey: ["dashboards", org] })
      setBase(withCompactLayouts(next))
      // Panels the assistant added meanwhile, or an Undo, were not in what was sent: the draft keeps them.
      const now = latestDraft.current
      const kept = Boolean(now) && content(now!) !== content(draft)
      if (kept)
        setDraft({ ...next, name: now!.name, widgets: now!.widgets, layouts: now!.layouts, defaults: now!.defaults })
      else {
        setDraft(null)
        setSettingsOpen(false)
        setDirty(false)
      }
      toast.success("Dashboard saved")
      return kept ? "changed" : true
    } catch (issue) {
      // Name the panel behind a server validation error and highlight it.
      const field =
        issue instanceof ApiError && issue.status === 422
          ? Object.keys(
              (issue.payload as { errors?: Record<string, string[]> } | null)
                ?.errors ?? {},
            ).find((key) => /^widgets\.\d+/.test(key))
          : undefined
      const widget = field ? draft.widgets[Number(field.split(".")[1])] : undefined
      setInvalidPanel(widget?.id ?? null)
      setError(widget ? new Error(`${widget.title}: ${errorMessage(issue)}`) : issue)
      return false
    } finally {
      setSaving(false)
    }
  }, [draft, editorDirty, org, saved.uuid, base.revision, saving, cache, setDirty])
  // Offer "Save and leave" only when the dashboard draft changed; an unsent
  // control value alone has nothing for Save to write.
  useUnsaved(dirty, draftDirty ? save : undefined)
  useEffect(() => {
    if (invalidPanel)
      document
        .getElementById(`panel-${invalidPanel}`)
        ?.scrollIntoView({ block: "nearest" })
  }, [invalidPanel])
  // The editor lives at ?edit-panel=<id>. Browser Back (or the header link)
  // removes the parameter; unapplied edits ask before closing.
  useEffect(() => {
    if (editor) {
      if (editorParam === editor.id) return
      if (editorDirty) {
        const next = new URLSearchParams(params)
        next.set("edit-panel", editor.id)
        setParams(next, { state: { panelEditor: true } })
        setEditorDiscard(true)
      } else setEditor(null)
      return
    }
    if (!editorParam) return
    // A reload, shared link or Forward opens the editor for a saved or
    // drafted panel; unknown ids, viewers and phones drop the parameter.
    const widget = (draft ?? saved).widgets.find((w) => w.id === editorParam)
    if (widget && canEdit && !phone) {
      if (!draft) startEditing()
      setEditor(structuredClone(widget))
    } else setParam("edit-panel", null)
    // Runs when the URL or permission changes, not when the editor state does.
  }, [editorParam, canEdit, phone])
  const kioskView = useRef<HTMLDivElement>(null)
  const kioskButton = useRef<HTMLButtonElement>(null)
  const wasKiosk = useRef(kiosk)
  useEffect(() => {
    if (kiosk) {
      const root = document.getElementById("root")
      const wasInert = root?.inert ?? false
      const overflow = document.body.style.overflow
      document.body.style.overflow = "hidden"
      root?.setAttribute("inert", "")
      kioskView.current?.focus()
      wasKiosk.current = true
      return () => {
        if (root) root.inert = wasInert
        document.body.style.overflow = overflow
      }
    }
    // Back from kiosk: return focus to the button that opened it.
    if (wasKiosk.current) kioskButton.current?.focus()
    wasKiosk.current = false
  }, [kiosk])
  useEffect(() => {
    if (!kiosk) return
    const exit = (event: KeyboardEvent) => {
      if (
        event.key === "Escape" &&
        // An open popover, menu or dialog has taken this Escape, and may be gone already.
        !event.defaultPrevented &&
        !document.querySelector("[role=dialog],[role=alertdialog],[role=menu]")
      )
        setParam("kiosk", null)
    }
    document.addEventListener("keydown", exit)
    return () => document.removeEventListener("keydown", exit)
  })
  function setParam(key: string, value: string | null) {
    const next = new URLSearchParams(params)
    if (value === null) next.delete(key)
    else next.set(key, value)
    setParams(next, { replace: true })
  }
  function updateView(next: DashboardView) {
    setParams(writeView(params, next))
  }
  function openEditor(widget: DashboardWidget) {
    setEditor(widget)
    const next = new URLSearchParams(params)
    next.set("edit-panel", widget.id)
    setParams(next, { state: { panelEditor: true } })
  }
  function closeEditor() {
    setEditor(null)
    setEditorDirty(false)
    setEditorDiscard(false)
    if (location.state?.panelEditor) navigate(-1)
    else setParam("edit-panel", null)
  }
  function startEditing() {
    setBase(saved)
    setDraft(structuredClone(saved))
    setError(null)
    setInvalidPanel(null)
  }
  function openAdd(placement: "available" | "bottom" = "available") {
    addPlacement.current = placement
    setAddKey((current) => current + 1)
    setAddOpen(true)
  }
  function applyWidget(widget: DashboardWidget) {
    const isNew = !draft?.widgets.some((item) => item.id === widget.id)
    setDraft((current) => {
      if (!current) return current
      const existing = current.widgets.some((w) => w.id === widget.id)
      return {
        ...current,
        widgets: existing
          ? current.widgets.map((w) => (w.id === widget.id ? widget : w))
          : [...current.widgets, widget],
        layouts: existing
          ? current.layouts
          : appendLayout(current.layouts, widget, addPlacement.current),
      }
    })
    if (invalidPanel === widget.id) setInvalidPanel(null)
    // Duplicate panel applies without an open editor.
    if (editor) closeEditor()
    if (isNew) setRevealWidget(widget.id)
  }
  /** Links are changed without the panel editor, and start editing when nobody does yet. */
  function linkDashboards(widget: DashboardWidget) {
    setLinking(null)
    if (!draft) startEditing()
    setDraft((current) => current && { ...current, widgets: current.widgets.map((one) => (one.id === widget.id ? widget : one)) })
  }
  /** Panels from the assistant join the draft, which they start when there is none (spec 045 US5). */
  function takeFromAssistant(changes: AssistantPanelChanges) {
    const before = structuredClone(draft ?? saved)
    if (!draft) startEditing()
    setDraft((current) => takePanels(current ?? before, changes))
    setRevealWidget(changes.widgets[0]?.id ?? null)
    const count = changes.widgets.length + (changes.removed?.length ?? 0)
    const added = !changes.before?.length && !changes.removed?.length
    toast(`${added ? "Added" : "Changed"} ${count === 1 && changes.widgets[0] ? changes.widgets[0].title : `${count} ${count === 1 ? "panel" : "panels"}`} ${added ? "to" : "in"} your draft`, {
      action: { label: "Undo", onClick: () => setDraft((current) => current && giveBackPanels(current, before, changes)) },
    })
  }
  useAssistantDashboard(canEdit && !phone && !archived ? { uuid: saved.uuid, take: takeFromAssistant } : null)
  function removePanel(widget: DashboardWidget) {
    if (!draft) return
    const index = draft.widgets.findIndex((w) => w.id === widget.id)
    const items = Object.fromEntries(
      Object.entries(draft.layouts).map(([key, list]) => [
        key,
        list?.find((item) => item.i === widget.id),
      ]),
    )
    setDraft((current) =>
      current && {
        ...current,
        widgets: current.widgets.filter((w) => w.id !== widget.id),
        layouts: Object.fromEntries(
          Object.entries(current.layouts).map(([key, list]) => [
            key,
            list?.filter((item) => item.i !== widget.id),
          ]),
        ),
      },
    )
    toast(`Removed ${widget.title}`, {
      action: {
        label: "Undo",
        onClick: () =>
          setDraft((current) =>
            current && !current.widgets.some((w) => w.id === widget.id)
              ? {
                  ...current,
                  widgets: [
                    ...current.widgets.slice(0, index),
                    widget,
                    ...current.widgets.slice(index),
                  ],
                  layouts: Object.fromEntries(
                    Object.entries(current.layouts).map(([key, list]) => {
                      const item = items[key]
                      return [
                        key,
                        item
                          ? [...(list ?? []), item]
                          : appendLayout({ [key]: list ?? [] }, widget)[key],
                      ]
                    }),
                  ),
                }
              : current,
          ),
      },
    })
  }
  /** Keyboard move for the focused drag handle at the current breakpoint. */
  function nudge(widgetId: string, key: string) {
    // The PUT payload is already captured while saving; later moves would be lost.
    if (saving) return
    setDraft((current) => {
      if (!current) return current
      const layout = responsiveLayouts(current.layouts)[breakpoint] ?? []
      const item = layout.find((i) => i.i === widgetId)
      if (!item) return current
      let next = layout
      if (key === "ArrowLeft" || key === "ArrowRight") {
        const x = Math.min(
          (COLS[breakpoint] ?? 12) - item.w,
          Math.max(0, item.x + (key === "ArrowLeft" ? -1 : 1)),
        )
        next = layout.map((i) => (i.i === widgetId ? { ...i, x } : i))
      } else {
        // Vertical moves swap with the nearest panel above or below, since
        // the grid compacts panels upward.
        const beside = layout.filter(
          (i) => i.i !== widgetId && i.x < item.x + item.w && i.x + i.w > item.x,
        )
        const up = key === "ArrowUp"
        const other = up
          ? beside.filter((i) => i.y < item.y).sort((a, b) => b.y - a.y)[0]
          : beside.filter((i) => i.y > item.y).sort((a, b) => a.y - b.y)[0]
        if (!other) return current
        next = layout.map((i) =>
          i.i === widgetId
            ? { ...i, y: up ? other.y : item.y + other.h }
            : i.i === other.i
              ? { ...i, y: up ? other.y + item.h : item.y }
              : i,
        )
      }
      return {
        ...current,
        layouts: compactLayouts({ ...current.layouts, [breakpoint]: next }),
      }
    })
  }
  function cancelEditing() {
    if (dirty) setDiscard(true)
    else {
      setDraft(null)
      setSettingsOpen(false)
      setInvalidPanel(null)
    }
  }
  function discardDraft() {
    setDraft(null)
    setEditor(null)
    setEditorDirty(false)
    setDirty(false)
    setError(null)
    setInvalidPanel(null)
    setSettingsOpen(false)
    setDiscard(false)
    void cache.invalidateQueries({ queryKey: ["dashboard", org, saved.uuid] })
  }
  async function toggleStar() {
    setStarring(true)
    try {
      const next = await api.starDashboard(org, saved.uuid, !saved.starred)
      cache.setQueryData<Dashboard>(["dashboard", org, saved.uuid], (current) =>
        current ? { ...current, starred: next.starred } : current,
      )
      void cache.invalidateQueries({ queryKey: ["dashboards", org] })
    } catch (issue) {
      toast.error(errorMessage(issue))
    } finally {
      setStarring(false)
    }
  }
  function link(extra: Record<string, string> = {}) {
    const next = writeView(params, view)
    for (const key of ["kiosk", "edit-panel", "panel"]) next.delete(key)
    for (const [key, value] of Object.entries(extra)) next.set(key, value)
    return `${linkOrigin}${location.pathname}?${next}`
  }
  async function copy(url: string, what: string) {
    try {
      await navigator.clipboard.writeText(url)
      toast.success(`${what} copied`)
    } catch {
      toast.error("The browser blocked copying. Copy the address bar instead")
    }
  }
  function downloadCsv(widget: DashboardWidget) {
    const rows = panelCsvRows(cache, org, widget, view)
    if (!rows.length) {
      toast("Nothing loaded to download yet")
      return
    }
    saveFile(
      `${fileName(widget.title)}.csv`,
      "﻿" + toCsv(rows),
      "text/csv;charset=utf-8",
    )
  }
  function chooseDisplay(id: string, value: string) {
    setDisplays((current) => {
      const next = { ...current }
      if (value === "cells" || value === "table") next[id] = value
      else delete next[id]
      writeStorage(DISPLAY_KEY, next)
      return next
    })
  }
  const absoluteIssue =
    params.has("from") && params.has("to")
      ? absoluteError(params.get("from")!, params.get("to")!)
      : null
  const fullWidget = dashboard.widgets.find((w) => w.id === params.get("panel"))
  const bodyProps = {
    preview: Boolean(draft),
    org,
    view,
    window,
    compare,
    group: `dashboard:${saved.uuid}`,
    onZoom: (from: string, to: string) =>
      updateView({ ...view, range: { mode: "absolute", from, to } }),
  }
  function fitPanelHeight(widgetId: string) {
    const content = panelContent.current.get(widgetId)
    if (!content) return
    const header = content.previousElementSibling as HTMLElement | null
    // Content that stretches to fill the panel (a Stat's values) stops stretching while
    // it is measured, so the panel shrinks to what it needs.
    content.dataset.fitting = ""
    const contentTop = content.getBoundingClientRect().top
    const contentStyle = getComputedStyle(content)
    const visibleLeaves = Array.from(content.querySelectorAll<HTMLElement>("*"))
      .filter((element) => {
        const style = getComputedStyle(element)
        return (
          element.childElementCount === 0 &&
          style.display !== "none" &&
          style.visibility !== "hidden" &&
          style.position !== "absolute"
        )
      })
      .map((element) => element.getBoundingClientRect())
      .filter((rect) => rect.width > 0 && rect.height > 0)
    const contentBottom = Math.max(
      contentTop + Number.parseFloat(contentStyle.paddingTop || "0"),
      ...visibleLeaves.map((rect) => rect.bottom),
    )
    // A widget footer sits at the foot of the card (margin-top: auto); the space that
    // opens above it is not content, so the panel may shrink by it.
    const slack = Math.max(
      0,
      ...Array.from(content.querySelectorAll<HTMLElement>('[data-slot="widget-footer"]')).map((footer) => {
        const before = footer.previousElementSibling?.getBoundingClientRect().bottom
        if (before === undefined) return 0
        const gap = Number.parseFloat(getComputedStyle(footer.parentElement!).rowGap) || 0
        return footer.getBoundingClientRect().top - before - gap
      }),
    )
    const naturalContentHeight =
      contentBottom -
      contentTop -
      slack +
      Number.parseFloat(contentStyle.paddingBottom || "0")
    delete content.dataset.fitting
    const requiredHeight = (header?.offsetHeight ?? 0) + naturalContentHeight + 2
    const rows = rowsFor(requiredHeight, gap)
    setDraft((current) => {
      if (!current) return current
      const currentLayout = responsiveLayouts(current.layouts)[breakpoint] ?? []
      return {
        ...current,
        layouts: compactLayouts({
          ...current.layouts,
          [breakpoint]: currentLayout.map((item) =>
            item.i === widgetId ? { ...item, h: rows } : item,
          ),
        }),
      }
    })
  }
  const backTo = `${location.pathname}?${(() => {
    const next = new URLSearchParams(params)
    next.delete("edit-panel")
    return next
  })()}`

  if (editor)
    return (
      <>
        <PanelEditor
          key={editor.id}
          initial={editor}
          org={org}
          view={view}
          window={window}
          dashboardName={dashboard.name}
          dashboard={saved.uuid}
          backTo={backTo}
          onDirty={setEditorDirty}
          onCancel={() => (editorDirty ? setEditorDiscard(true) : closeEditor())}
          onApply={applyWidget}
        />
        <AlertDialog open={editorDiscard} onOpenChange={setEditorDiscard}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>Discard panel changes?</AlertDialogTitle>
              <AlertDialogDescription>
                Unapplied changes in this editor will be lost. Your dashboard
                draft is unchanged.
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>Keep editing</AlertDialogCancel>
              <Button variant="destructive" onClick={closeEditor}>
                Discard panel changes
              </Button>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </>
    )

  const folders = [
    ...new Set((list.data ?? []).flatMap((d) => (d.folder ? [d.folder] : []))),
  ]
  const grid = !dashboard.widgets.length ? (
    <Empty className="border">
      <EmptyHeader>
        <EmptyTitle>No panels yet</EmptyTitle>
        {!canEdit && (
          <EmptyDescription>
            People who can edit this dashboard add panels here.
          </EmptyDescription>
        )}
      </EmptyHeader>
      {canEdit && (
        <Button
          onClick={() => {
            if (!draft) startEditing()
            openAdd()
          }}
        >
          <PlusIcon data-icon="inline-start" />
          Add panel
        </Button>
      )}
    </Empty>
  ) : (
    <DashboardGrid
      widgets={dashboard.widgets}
      layouts={dashboard.layouts}
      moved={saved.moved_devices}
      {...bodyProps}
      display={(widget) => displays[widget.id]}
      editable={Boolean(draft) && !saving && !kiosk}
      invalid={invalidPanel}
      onBreakpointChange={setBreakpoint}
      onLayoutChange={(layouts) =>
        setDraft((current) =>
          current ? { ...current, layouts: cleanLayouts(layouts) } : null,
        )
      }
      panelRef={(id, node) => {
        if (node) panelContent.current.set(id, node)
        else panelContent.current.delete(id)
      }}
      handle={
        draft
          ? (widget) => (
              <button
                type="button"
                aria-label="Drag panel"
                title="Drag, or use arrow keys to move"
                disabled={saving}
                className="dashboard-drag-handle -ml-1.5 mt-0.5 shrink-0 cursor-move rounded-sm text-muted-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                onKeyDown={(event) => {
                  if (event.key.startsWith("Arrow")) {
                    event.preventDefault()
                    nudge(widget.id, event.key)
                  }
                }}
              >
                <GripVerticalIcon className="size-4" />
              </button>
            )
          : undefined
      }
      menu={(widget) => (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label={`Panel menu: ${widget.title}`}
            >
              <MoreHorizontalIcon />
            </Button>
          </DropdownMenuTrigger>
          {/* The kit sizes a menu to its trigger; an icon trigger would wrap every item. */}
          <DropdownMenuContent align="end" className="w-56">
            <DropdownMenuGroup>
              <DropdownMenuItem onSelect={() => setParam("panel", widget.id)}>
                <MaximizeIcon />
                View fullscreen
              </DropdownMenuItem>
              {!NO_CSV.includes(widget.type) && (
                <DropdownMenuItem onSelect={() => downloadCsv(widget)}>
                  <DownloadIcon />
                  Download CSV
                </DropdownMenuItem>
              )}
              <DropdownMenuItem
                onSelect={() => void copy(link({ panel: widget.id }), "Panel link")}
              >
                <LinkIcon />
                Copy link
              </DropdownMenuItem>
            </DropdownMenuGroup>
            {widget.type === "status" && !widget.config.preset && widget.config.layout !== "rows" && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuLabel className="text-xs text-muted-foreground">
                  Show as
                </DropdownMenuLabel>
                <DropdownMenuRadioGroup
                  value={displays[widget.id] ?? "auto"}
                  onValueChange={(value) => chooseDisplay(widget.id, value)}
                >
                  <DropdownMenuRadioItem value="auto">
                    Fit automatically
                  </DropdownMenuRadioItem>
                  <DropdownMenuRadioItem value="cells">
                    Cells
                  </DropdownMenuRadioItem>
                  <DropdownMenuRadioItem value="table">
                    Table
                  </DropdownMenuRadioItem>
                </DropdownMenuRadioGroup>
              </>
            )}
            {canEdit && !phone && !archived && !kiosk && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuItem disabled={saving} onSelect={() => setLinking(widget)}>
                  <LayoutDashboardIcon />
                  Link dashboards…
                </DropdownMenuItem>
              </>
            )}
            {draft && (
              <>
                <DropdownMenuSeparator />
                <DropdownMenuGroup>
                  <DropdownMenuItem
                    disabled={saving}
                    onSelect={() => openEditor(widget)}
                  >
                    <PencilIcon />
                    Edit panel
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    disabled={saving}
                    onSelect={() => fitPanelHeight(widget.id)}
                  >
                    <ChevronsUpDownIcon />
                    Fit height to content
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    disabled={saving}
                    onSelect={() =>
                      applyWidget({
                        ...structuredClone(widget),
                        id: clientId(),
                        title: `${widget.title.slice(0, 110)} (copy)`,
                      })
                    }
                  >
                    <CopyIcon />
                    Duplicate panel
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    disabled={saving}
                    onSelect={() => removePanel(widget)}
                  >
                    <Trash2Icon />
                    Remove panel
                  </DropdownMenuItem>
                </DropdownMenuGroup>
              </>
            )}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
    />
  )

  const fullscreen = (
    <Dialog open={Boolean(fullWidget)} onOpenChange={(open) => !open && setParam("panel", null)}>
      <DialogContent className="flex h-[90svh] max-w-none flex-col sm:max-w-[95vw]">
        <DialogHeader>
          <DialogTitle>{fullWidget?.title}</DialogTitle>
          <DialogDescription>
            {fullWidget?.description || (fullWidget && PANEL_LABELS[fullWidget.type])}
          </DialogDescription>
        </DialogHeader>
        <div className="min-h-0 flex-1 overflow-auto">
          {fullWidget && (
            <PanelBody
              {...bodyProps}
              widget={fullWidget}
              display={displays[fullWidget.id]}
            />
          )}
        </div>
      </DialogContent>
    </Dialog>
  )

  // `updated` is false where the page already shows the "Updated" time itself (kiosk).
  const timeControls = (updated = true) => (
    <TimeControls
      compact
      view={view}
      defaults={saved.defaults}
      compare={compare}
      onChange={updateView}
      onCompare={(on) => setParam("compare", on ? "1" : null)}
      onRefresh={() => {
        refreshPanels(cache, org)
      }}
    >
      {updated && (
        // While editing, Forge's top bar gives this room to "Unsaved changes".
        <span className={cn("contents", draft && "md:forge:hidden")}>
          <UpdatedAt org={org} timezone={view.timezone} />
        </span>
      )}
    </TimeControls>
  )
  // One wall is what the whole screen is for: it fills it, instead of keeping its place on the grid.
  const wall = kiosk && dashboard.widgets.length === 1 && dashboard.widgets[0].type === "state_history" && dashboard.widgets[0].config.layout === "wall" ? dashboard.widgets[0] : null
  if (kiosk)
    // Portaled outside #root, which is inert meanwhile, so the shell is out of
    // the tab order and screen reader browse mode.
    return createPortal(
      <div
        ref={kioskView}
        data-kiosk
        tabIndex={-1}
        aria-label={`${dashboard.name}, kiosk`}
        role="region"
        className="fixed inset-0 z-40 flex flex-col overflow-auto bg-background outline-none"
      >
        {/* Nothing of the app around it: no menu, search or tab of a phone's header. */}
        <PhoneBarContext value={{}}>
          <PageHeader
            title={dashboard.name}
            meta={<UpdatedAt org={org} timezone={view.timezone} />}
            actions={
              <>
                {!phone && timeControls(false)}
                <Button variant={phone ? "default" : "outline"} onClick={() => setParam("kiosk", null)}>
                  Exit kiosk
                </Button>
              </>
            }
          >
            {/* A phone keeps Exit kiosk in view and gives the time range a row. */}
            {phone && timeControls(false)}
          </PageHeader>
        </PhoneBarContext>
        {wall ? (
          <div className="min-h-0 flex-1 overflow-auto p-4">
            <PanelBody {...bodyProps} widget={wall} alone />
          </div>
        ) : (
          <div className="p-4">{grid}</div>
        )}
        {fullscreen}
      </div>,
      document.body,
    )

  const panels = `${dashboard.widgets.length} ${dashboard.widgets.length === 1 ? "panel" : "panels"}`
  const toggleRail = () => {
    setRailOpen(!railOpen)
    writeStorage(RAIL_KEY, !railOpen)
  }
  const shareAction = abilities.share ? (
    <Button variant="outline" title="Share" data-guide="dashboard.share" onClick={() => setDialog("share")}>
      <Share2Icon data-icon="inline-start" />
      <span className={ACTION_LABEL}>Share</span>
    </Button>
  ) : (
    <Button variant="outline" title="Copy link" onClick={() => void copy(link(), "Dashboard link")}>
      <LinkIcon data-icon="inline-start" />
      <span className={ACTION_LABEL}>Copy link</span>
    </Button>
  )
  // Phones: one list behind More actions. Editing, its settings included, needs a larger
  // screen (FR-006), and the list says so where people look for Edit.
  const phoneActions = (
    <>
      {abilities.share && (
        <Button variant="ghost" size="sm" data-guide="dashboard.share" onClick={() => setDialog("share")}>
          <Share2Icon data-icon="inline-start" />
          Share
        </Button>
      )}
      <Button variant="ghost" size="sm" onClick={() => void copy(link(), "Dashboard link")}>
        <LinkIcon data-icon="inline-start" />
        Copy link
      </Button>
      <Button ref={kioskButton} variant="ghost" size="sm" onClick={() => setParam("kiosk", "1")}>
        <MonitorIcon data-icon="inline-start" />
        Kiosk
      </Button>
      <Button variant="ghost" size="sm" aria-pressed={railOpen} onClick={toggleRail}>
        <PanelRightIcon data-icon="inline-start" />
        Context panel
      </Button>
      {capabilities.create && (
        <Button variant="ghost" size="sm" onClick={() => setDialog("duplicate")}>
          <CopyIcon data-icon="inline-start" />
          Duplicate
        </Button>
      )}
      <Button variant="ghost" size="sm" onClick={() => downloadJson(saved.name, exported(saved))}>
        <FileJsonIcon data-icon="inline-start" />
        Export JSON
      </Button>
      <Button variant="ghost" size="sm" onClick={() => setDialog("history")}>
        <HistoryIcon data-icon="inline-start" />
        Version history
      </Button>
      {canPlace && !archived && (
        <Button variant="ghost" size="sm" onClick={() => setDialog("places")}>
          <NetworkIcon data-icon="inline-start" />
          Places in the hierarchy
        </Button>
      )}
      {abilities.delete && (
        <>
          <Button variant="ghost" size="sm" disabled={archiving} onClick={() => void setArchived(!archived)}>
            {archived ? <ArchiveRestoreIcon data-icon="inline-start" /> : <ArchiveIcon data-icon="inline-start" />}
            {archived ? "Restore" : "Archive"}
          </Button>
          <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive" onClick={() => setDialog("delete")}>
            <Trash2Icon data-icon="inline-start" />
            Delete
          </Button>
        </>
      )}
      {canEdit && (
        <p className="flex items-center gap-2 px-2.5 py-2 text-meta text-muted-foreground">
          <PencilIcon aria-hidden="true" className="size-4 shrink-0" />
          Editing needs a larger screen
        </p>
      )}
    </>
  )
  const star = (
    <Button
      variant="ghost"
      size="icon-sm"
      aria-pressed={Boolean(saved.starred)}
      disabled={starring}
      onClick={() => void toggleStar()}
      aria-label="Star dashboard"
      title={saved.starred ? "Starred" : "Star"}
    >
      <StarIcon className={cn(saved.starred && "fill-warning text-warning")} />
    </Button>
  )
  return (
    <>
      <PageHeader
        // Phones scroll the header away: a sticky three-row header would cover a quarter of the screen.
        className="sticky top-0 z-20 bg-background max-md:static"
        title={dashboard.name}
        heading={
          <DashboardSwitcher
            name={dashboard.name}
            current={saved.uuid}
            dashboards={list.data ?? [saved]}
            onChange={(id) => navigate(dashboardPath(org, id))}
          />
        }
        back={{ to: dashboardPath(org), label: "Dashboards" }}
        // A phone's row has the star beside the name; everything but the time range waits in More actions.
        phoneTools={!draft && star}
        phoneAction={Boolean(draft)}
        meta={(!phone || draft) && (
          <span className="flex items-center gap-2">
            {!draft && star}
            {/* Forge's top bar has no room for the count beside the time range. */}
            <span className="truncate md:forge:hidden">
              {dashboard.folder ? `${dashboard.folder} · ` : ""}
              {panels}
            </span>
            {draft && (
              <StatusMark tone={dirty ? "warning" : "info"}>{dirty ? "Unsaved changes" : "Editing"}</StatusMark>
            )}
          </span>
        )}
        actions={
          draft ? (
            <>
              {!phone && timeControls()}
              <Button ref={kioskButton} variant="outline" title="Kiosk" onClick={() => setParam("kiosk", "1")}><MonitorIcon data-icon="inline-start" /><span className={ACTION_LABEL}>Kiosk</span></Button>
              <Button variant="outline" disabled={saving} onClick={() => openAdd()}>
                <PlusIcon data-icon="inline-start" />
                <span className={ACTION_LABEL}>Add panel</span>
              </Button>
              <Button
                variant="outline"
                disabled={saving}
                onClick={() => setSettingsOpen(true)}
                aria-label="Dashboard settings"
                title="Dashboard settings"
              >
                <Settings2Icon />
              </Button>
              <Button variant="outline" disabled={saving} onClick={cancelEditing}>
                Cancel<span className="sr-only"> editing</span>
              </Button>
              <Button disabled={saving || !dirty} onClick={() => void save()}>
                <SaveIcon data-icon="inline-start" />
                {saving ? "Saving…" : <>Save<span className="sr-only"> dashboard</span></>}
              </Button>
            </>
          ) : phone ? (
            phoneActions
          ) : (
            <>
              {timeControls()}
              <Toggle
                variant="outline"
                pressed={railOpen}
                onPressedChange={toggleRail}
                aria-label="Context panel"
                title="Context panel"
              >
                <PanelRightIcon />
              </Toggle>
              {shareAction}
              <Button
                ref={kioskButton}
                variant="outline"
                title="Kiosk"
                onClick={() => setParam("kiosk", "1")}
              >
                <MonitorIcon data-icon="inline-start" />
                <span className={ACTION_LABEL}>Kiosk</span>
              </Button>
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="outline" size="icon" aria-label="More dashboard actions">
                    <MoreHorizontalIcon />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuGroup>
                    {capabilities.create && (
                      <DropdownMenuItem onSelect={() => setDialog("duplicate")}>
                        <CopyIcon />
                        Duplicate
                      </DropdownMenuItem>
                    )}
                    <DropdownMenuItem
                      onSelect={() => downloadJson(saved.name, exported(saved))}
                    >
                      <FileJsonIcon />
                      Export JSON
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => setDialog("history")}>
                      <HistoryIcon />
                      Version history
                    </DropdownMenuItem>
                    {canPlace && !archived && (
                      <DropdownMenuItem onSelect={() => setDialog("places")}>
                        <NetworkIcon />
                        Places in the hierarchy
                      </DropdownMenuItem>
                    )}
                    {canEdit && (
                      <DropdownMenuItem onSelect={() => setDialog("settings")}>
                        <Settings2Icon />
                        Settings
                      </DropdownMenuItem>
                    )}
                  </DropdownMenuGroup>
                  {abilities.delete && (
                    <>
                      <DropdownMenuSeparator />
                      <DropdownMenuItem disabled={archiving} onSelect={() => void setArchived(!archived)}>
                        {archived ? <ArchiveRestoreIcon /> : <ArchiveIcon />}
                        {archived ? "Restore" : "Archive"}
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        variant="destructive"
                        onSelect={() => setDialog("delete")}
                      >
                        <Trash2Icon />
                        Delete
                      </DropdownMenuItem>
                    </>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
              {canEdit && (
                <Button onClick={startEditing}>
                  <PencilIcon data-icon="inline-start" />
                  Edit<span className="sr-only"> dashboard</span>
                </Button>
              )}
            </>
          )
        }
      >
        {/* Phones give the time range a row of its own; wider screens keep it in the title row. */}
        {phone && timeControls()}
      </PageHeader>
      <div className="flex min-w-0 flex-col lg:flex-row">
        <div className="flex min-w-0 flex-1 flex-col gap-4 p-4 md:p-(--page-gutter)">
          {absoluteIssue && (
            <Alert>
              <AlertDescription>
                The URL time range is invalid: {absoluteIssue} Showing the saved
                dashboard default instead.
              </AlertDescription>
            </Alert>
          )}
          {archived && (
            <Alert>
              <ArchiveIcon />
              <AlertTitle>This dashboard is archived</AlertTitle>
              <AlertDescription>
                <p>
                  It is read-only and hidden from the library
                  {saved.archived_by?.name ? `. ${saved.archived_by.name} archived it ` : ". Archived "}
                  <RelativeTime at={saved.archived_at} />.
                </p>
              </AlertDescription>
              {abilities.delete && (
                <AlertAction>
                  <Button variant="outline" size="sm" disabled={archiving} onClick={() => void setArchived(false)}>
                    <ArchiveRestoreIcon data-icon="inline-start" />
                    Restore
                  </Button>
                </AlertAction>
              )}
            </Alert>
          )}
          <RequestError error={error} />
          {error instanceof ApiError && error.status === 409 && (
            <Button variant="outline" className="self-start" onClick={() => setDiscard(true)}>
              Reload saved dashboard…
            </Button>
          )}
          {grid}
          {draft && dashboard.widgets.length > 0 && (
            <Button variant="outline" disabled={saving} onClick={() => openAdd("bottom")}>
              <PlusIcon data-icon="inline-start" />Add panel below
            </Button>
          )}
        </div>
        {railOpen && !draft && (
          <div className="border-t lg:w-72 lg:shrink-0 lg:border-t-0 lg:border-l">
            <ContextRail
              org={org}
              dashboard={saved}
              timezone={view.timezone}
            />
          </div>
        )}
      </div>
      {draft && (
        <Sheet open={settingsOpen} onOpenChange={setSettingsOpen}>
          <SheetContent className="data-[side=right]:w-full sm:data-[side=right]:max-w-md">
            <SheetHeader>
              <SheetTitle>Dashboard settings</SheetTitle>
              <SheetDescription>
                Changes stay in this draft until you save.
              </SheetDescription>
            </SheetHeader>
            <FieldGroup className="overflow-y-auto px-4 pb-4">
              <Field data-invalid={!draft.name.trim()}>
                <FieldLabel htmlFor="dashboard-name">Dashboard name</FieldLabel>
                <Input
                  id="dashboard-name"
                  maxLength={120}
                  value={draft.name}
                  disabled={saving}
                  aria-invalid={!draft.name.trim()}
                  onChange={(event) => setDraft({ ...draft, name: event.target.value })}
                />
              </Field>
              <Field>
                <FieldLabel>Current viewing settings</FieldLabel>
                <p className="text-sm text-muted-foreground">
                  {viewSummary(view)}
                </p>
              </Field>
              <Field>
                <FieldLabel>Saved viewing defaults</FieldLabel>
                <p className="text-sm text-muted-foreground">
                  {viewSummary(draft.defaults)}
                </p>
                <Button
                  variant="outline"
                  disabled={saving}
                  onClick={() => setDraft({ ...draft, defaults: structuredClone(view) })}
                >
                  Use current time settings as defaults
                </Button>
              </Field>
            </FieldGroup>
          </SheetContent>
        </Sheet>
      )}
      <AddPanelDialog
        key={addKey}
        open={addOpen}
        onOpenChange={setAddOpen}
        org={org}
        view={view}
        window={window}
        onAdd={applyWidget}
        onCustomize={openEditor}
      />
      {fullscreen}
      <AlertDialog open={discard} onOpenChange={setDiscard}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Discard dashboard changes?</AlertDialogTitle>
            <AlertDialogDescription>
              Your draft will be discarded and the latest saved dashboard
              loaded. Other dashboards will not change.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Stay</AlertDialogCancel>
            <Button variant="destructive" onClick={discardDraft}>
              Discard and reload
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <Sheet open={dialog === "history"} onOpenChange={(open) => setDialog(open ? "history" : null)}>
        <SheetContent className="data-[side=right]:w-full sm:data-[side=right]:max-w-md">
          <SheetHeader>
            <SheetTitle>Version history</SheetTitle>
            <SheetDescription>Restoring saves the old version as a new one.</SheetDescription>
          </SheetHeader>
          <div className="overflow-y-auto px-4 pb-4">
            {dialog === "history" && (
              <VersionHistory
                org={org}
                dashboard={saved.uuid}
                revision={saved.revision}
                canManage={canEdit}
                onRestored={(next) => {
                  setBase(withCompactLayouts(next))
                  setDialog(null)
                }}
              />
            )}
          </div>
        </SheetContent>
      </Sheet>
      {dialog === "settings" && (
        <SettingsDialog
          org={org}
          dashboard={saved}
          folders={folders}
          folderOnly={false}
          onReload={() => cache.invalidateQueries({ queryKey: ["dashboard", org, saved.uuid] })}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog === "share" && (
        <ShareDialog
          org={org}
          dashboard={saved}
          link={link()}
          onClose={() => setDialog(null)}
          onSaved={(access) => {
            cache.setQueryData<Dashboard>(["dashboard", org, saved.uuid], (current) => (current ? { ...current, access } : current))
            setBase((current) => ({ ...current, access }))
            void cache.invalidateQueries({ queryKey: ["dashboards", org] })
          }}
        />
      )}
      {linking && <LinksDialog org={org} dashboard={saved.uuid} widget={linking} onClose={() => setLinking(null)} onApply={linkDashboards} />}
      {dialog === "places" && <PlacesDialog org={org} dashboard={saved} onClose={() => setDialog(null)} />}
      {dialog === "duplicate" && (
        <DuplicateDialog org={org} dashboard={saved} onClose={() => setDialog(null)} />
      )}
      <Confirm
        open={dialog === "delete"}
        title={`Delete ${saved.name}?`}
        description="The dashboard is removed for everyone in this organization."
        action="Delete dashboard"
        onClose={() => setDialog(null)}
        onConfirm={async () => {
          await api.deleteDashboard(org, saved.uuid)
          toast.success(`Deleted ${saved.name}`)
          navigate(dashboardPath(org), { replace: true })
          cache.removeQueries({ queryKey: ["dashboard", org, saved.uuid] })
          await cache.invalidateQueries({ queryKey: ["dashboards", org] })
        }}
      />
    </>
  )
}

function viewSummary(view: DashboardView) {
  return [
    view.range.mode === "relative"
      ? PRESET_LABELS[view.range.preset]
      : "Fixed historical interval",
    view.timezone === "browser" ? "Browser time" : "UTC",
    view.refresh ? `Refresh every ${view.refresh}s` : "Refresh off",
  ].join(" · ")
}

/** The title is also the switcher: a searchable list of this organization's dashboards. */
function DashboardSwitcher({
  name,
  current,
  dashboards,
  onChange,
}: {
  name: string
  current: string
  dashboards: Dashboard[]
  onChange: (id: string) => void
}) {
  const [open, setOpen] = useState(false)
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-haspopup="dialog"
          aria-expanded={open}
          title="Switch dashboard"
          className="tap-target inline-flex max-w-full min-w-0 items-center gap-1 rounded-sm outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
        >
          <span className="truncate">{name}</span>
          <ChevronDownIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-80 max-w-[calc(100vw-2rem)] p-0" aria-label="Switch dashboard">
        <Command>
          <CommandInput aria-label="Search dashboards" placeholder="Search dashboards…" />
          <CommandList aria-label="Dashboards">
            <CommandEmpty>No matching dashboards</CommandEmpty>
            <CommandGroup>
              {dashboards.map((d) => (
                <CommandItem
                  key={d.uuid}
                  value={d.uuid}
                  keywords={[d.name, d.folder ?? ""]}
                  data-checked={d.uuid === current}
                  onSelect={() => {
                    setOpen(false)
                    if (d.uuid !== current) onChange(d.uuid)
                  }}
                >
                  <span className="min-w-0 flex-1 truncate">{d.name}</span>
                  {d.folder && (
                    <span className="truncate text-xs text-muted-foreground">{d.folder}</span>
                  )}
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
      </PopoverContent>
    </Popover>
  )
}

/**
 * Time of the last successful dashboard data fetch. Subscribes on its own so
 * that each panel refresh re-renders this label, not the whole grid.
 */
function UpdatedAt({
  org,
  timezone,
}: {
  org: string
  timezone: DashboardView["timezone"]
}) {
  const cache = useQueryClient()
  const ours = (key: readonly unknown[]) =>
    typeof key[0] === "string" && key[0].startsWith("dashboard-") && key[1] === org
  const [at, setAt] = useState(
    () =>
      Math.max(
        0,
        ...cache
          .getQueryCache()
          .findAll({ predicate: (query) => ours(query.queryKey) })
          .map((query) => query.state.dataUpdatedAt),
      ) || null,
  )
  useEffect(
    () =>
      cache.getQueryCache().subscribe((event) => {
        if (
          event.type === "updated" &&
          event.action.type === "success" &&
          ours(event.query.queryKey)
        )
          setAt(Date.now())
      }),
    // ours only reads org.
    [cache, org],
  )
  if (!at) return null
  return (
    <span className="text-xs whitespace-nowrap text-muted-foreground">
      Updated{" "}
      <span className="font-mono tabular-nums">
        {new Date(at).toLocaleTimeString(undefined, {
          hourCycle: "h23",
          ...(timezone === "utc" ? { timeZone: "UTC" } : {}),
        })}
      </span>
    </span>
  )
}
