import { PresetPanel } from "./PresetPanel"
import { PRESETS } from "./presets"
import type { PanelProps } from "./registry"
import { RowsPanel } from "./RowsPanel"
import { StatusPanel } from "./StatusPanel"

/** A Stat panel in its layout: a ready-made card, rows, or tiles. */
export function StatPanel(props: PanelProps) {
  const { preset, layout } = props.widget.config
  if (preset) return <PresetPanel {...props} preset={PRESETS[preset]} />
  return layout === "rows" ? <RowsPanel {...props} /> : <StatusPanel {...props} />
}
