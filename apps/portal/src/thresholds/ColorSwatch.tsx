import { bandColor } from "../dashboards/model"

/** A range's colour as a swatch that opens the colour picker. */
export function ColorSwatch({
  label,
  value,
  disabled,
  onChange,
}: {
  label: string
  value: string
  disabled?: boolean
  onChange: (color: string) => void
}) {
  return (
    <label className="relative flex h-8 w-11 shrink-0 items-center justify-center rounded-md border border-input focus-within:ring-3 focus-within:ring-ring/50 has-disabled:opacity-50">
      <span aria-hidden className="h-4 w-7 rounded-xs" style={{ background: bandColor(value) }} />
      <input
        type="color"
        className="absolute inset-0 cursor-pointer opacity-0 disabled:cursor-not-allowed"
        aria-label={label}
        value={value.toLowerCase()}
        disabled={disabled}
        onChange={(event) => onChange(event.target.value)}
      />
    </label>
  )
}
