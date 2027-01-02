import { useMemo, useRef, type ReactNode } from "react"
import {
  Responsive,
  WidthProvider,
  type ResponsiveLayouts,
} from "react-grid-layout/legacy"
import "react-grid-layout/css/styles.css"
import "react-resizable/css/styles.css"
import type {
  DashboardLayout,
  DashboardView,
  DashboardWidget,
  MovedDevice,
} from "@iot-os/api-client"
import { usePanelGap } from "@iot-os/ui/components/skin"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import {
  WidgetBody,
  WidgetCard,
  WidgetHeader,
  WidgetSubtitle,
  WidgetTitle,
} from "@iot-os/ui/components/widget-card"
import { cn } from "@iot-os/ui/lib/utils"
import { gridColumns, phoneColumns, resolveRange, responsiveLayouts, rowHeight } from "./model"
import { useBox } from "./useBox"
import { PanelBody } from "./registry"
import { DashboardLinks, useLinkedDashboards } from "./links"
import { useConnection } from "../pwa/connection"

const Grid = WidthProvider(Responsive)
const BREAKPOINTS = { lg: 1200, md: 996, sm: 768, xs: 480, xxs: 0 }

/** The devices a panel names: its sources, device health devices and GPS map devices. */
export function panelDevices(widget: DashboardWidget): string[] {
  const config = widget.config
  return [
    ...new Set([
      ...config.sources.map((source) => source.device_uuid),
      ...(config.devices ?? []).map((device) => device.device_uuid),
      ...(config.location_device_uuids ?? []),
    ]),
  ]
}

/** Where a panel's moved devices went, as its header says it: "Moved to Harbour Shop". */
export function movedNote(widget: DashboardWidget, moved: MovedDevice[] | undefined): string | null {
  if (!moved?.length) return null
  const names = new Set(moved.filter((device) => panelDevices(widget).includes(device.device_uuid)).map((device) => device.organization_name ?? "another organization"))
  return names.size ? `Moved to ${[...names].join(", ")}` : null
}

/**
 * A dashboard's panels on the grid. On its own it is read-only, so it can draw a
 * proposal that was never saved; with `preview`, Controls panels show their controls
 * without sending commands. The workspace adds drag handles, panel menus and layout
 * editing through the optional props. Panels whose devices moved to another
 * organization say so; they keep showing those devices' history up to the move.
 */
export function DashboardGrid({
  org,
  widgets,
  layouts,
  view,
  window,
  preview,
  group,
  compare,
  onZoom,
  badge,
  moved,
  display,
  handle,
  menu,
  editable = false,
  invalid,
  onBreakpointChange,
  onLayoutChange,
  panelRef,
}: {
  org: string
  widgets: DashboardWidget[]
  layouts: DashboardLayout
  view: DashboardView
  /** The resolved time window; defaults to the view's range. */
  window?: { from: string; to: string }
  preview?: boolean
  /** Time charts in one group share their crosshair. */
  group?: string
  compare?: boolean
  onZoom?: (from: string, to: string) => void
  /** A note beside the panel title, such as a proposed panel's change. */
  badge?: (widget: DashboardWidget) => ReactNode
  /** Devices of the dashboard that moved to another organization (spec 031). */
  moved?: MovedDevice[]
  /** Status panels: the viewer's choice of cells or table. */
  display?: (widget: DashboardWidget) => "cells" | "table" | undefined
  handle?: (widget: DashboardWidget) => ReactNode
  menu?: (widget: DashboardWidget) => ReactNode
  /** Panels can be dragged and resized. */
  editable?: boolean
  /** A panel to outline as invalid. */
  invalid?: string | null
  onBreakpointChange?: (breakpoint: string) => void
  /** Called after the person drags or resizes a panel, not when the grid settles itself. */
  onLayoutChange?: (layouts: ResponsiveLayouts) => void
  panelRef?: (id: string, node: HTMLDivElement | null) => void
}) {
  // Controls refresh every second only while the API answers (FR-013).
  const disconnected = useConnection().state === "offline"
  const linked = useLinkedDashboards(org, widgets)
  const gap = usePanelGap()
  // Phones read the computer layout's order, each panel tall enough to read, and small ones
  // two to a row where the phone's text size leaves room for that.
  const phone = useIsMobile()
  const [boxRef, box] = useBox()
  const rem = phone && box ? Number.parseFloat(getComputedStyle(document.documentElement).fontSize) : 16
  const columns = phone && box ? phoneColumns(box.width, gap, rem) : null
  const gridLayouts = useMemo(
    () => responsiveLayouts(layouts, columns ? { widgets, columns, text: rem / 16 } : undefined),
    [layouts, columns, rem, widgets],
  )
  const gridCols = useMemo(() => gridColumns(columns), [columns])
  const rangeKey = JSON.stringify(view.range)
  const ownWindow = useMemo(() => resolveRange(view.range), [rangeKey])
  const layoutAction = useRef(false)
  const bodyProps = {
    preview,
    org,
    view,
    window: window ?? ownWindow,
    compare,
    group,
    onZoom,
  }
  return (
    <div ref={boxRef} className={cn(!gap && "border-t border-l")}>
      <Grid
        className="dashboard-grid"
        autoSize
        isBounded={false}
        // Panels stick to the panel above or the top, as in Grafana; dragging down only reorders.
        compactType="vertical"
        layouts={gridLayouts as ResponsiveLayouts}
        breakpoints={BREAKPOINTS}
        cols={gridCols}
        rowHeight={rowHeight(gap)}
        margin={[gap, gap]}
        containerPadding={[0, 0]}
        isDraggable={editable}
        isResizable={editable}
        resizeHandles={["s", "e", "se"]}
        draggableHandle=".dashboard-drag-handle"
        onBreakpointChange={onBreakpointChange}
        onDragStart={() => {
          layoutAction.current = true
        }}
        onResizeStart={() => {
          layoutAction.current = true
        }}
        onLayoutChange={(_, next) => {
          if (layoutAction.current) {
            onLayoutChange?.(next)
            layoutAction.current = false
          }
        }}
      >
        {widgets.map((widget) => {
          const devices = [
            ...new Set(
              widget.config.sources.flatMap((s) =>
                s.device_name ? [s.device_name] : [],
              ),
            ),
          ]
          // Controls say whether they are live; that is state, so it stays in view.
          const live = widget.type === "controls" ? (disconnected ? "Not updating" : "Live · 1 s") : ""
          // The subtitle is the panel's own description: leave it empty for a title alone.
          // The devices a panel reads are named when the title is hovered.
          const subtitle = [widget.description, live].filter(Boolean).join(" · ")
          const titleHint = [widget.title, devices.length > 2 ? `${devices.length} devices: ${devices.join(", ")}` : devices.join(", ")]
            .filter(Boolean)
            .join(" · ")
          const note = badge?.(widget)
          const movedTo = movedNote(widget, moved)
          const links = linked(widget)
          return (
            // Chart dimensions must settle with the grid, not animate through
            // intermediate sizes that trigger synchronous measurement updates.
            <div key={widget.id} style={{ transition: "none" }}>
              <WidgetCard
                id={`panel-${widget.id}`}
                footerEnd={links.length > 0 && <DashboardLinks org={org} links={links} />}
                className={cn(
                  "h-full",
                  // Skins without a gap tile the panels edge to edge, square.
                  !gap && "rounded-none border-0 border-r border-b",
                  invalid === widget.id && "ring-2 ring-destructive ring-inset",
                )}
              >
                {/* A phone's larger menu button sits level with the title. */}
                <WidgetHeader className="max-md:items-center max-md:pt-1 max-md:pr-1">
                  {handle?.(widget)}
                  <div className="min-w-0 flex-1">
                    <WidgetTitle id={`panel-title-${widget.id}`} title={titleHint}>
                      {widget.title}
                    </WidgetTitle>
                    {subtitle && <WidgetSubtitle title={subtitle}>{subtitle}</WidgetSubtitle>}
                  </div>
                  {note && <div className="shrink-0">{note}</div>}
                  {movedTo && (
                    <StatusMark tone="muted" className="shrink-0 text-meta" title="Readings up to the move">
                      {movedTo}
                    </StatusMark>
                  )}
                  {menu?.(widget)}
                </WidgetHeader>
                <WidgetBody
                  ref={panelRef && ((node) => panelRef(widget.id, node))}
                  // Focusable so keyboard users can scroll a panel whose
                  // content is taller than its grid cell.
                  role="group"
                  tabIndex={0}
                  aria-labelledby={`panel-title-${widget.id}`}
                  className="overflow-auto outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                >
                  <PanelBody
                    {...bodyProps}
                    widget={widget}
                    display={display?.(widget)}
                  />
                </WidgetBody>
              </WidgetCard>
            </div>
          )
        })}
      </Grid>
    </div>
  )
}
