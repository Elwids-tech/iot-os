import { useEffect, useState, type ReactNode } from "react"
import { TextField } from "@iot-os/ui/components/form-fields"

/** A number that may be left out. What is no number yet stays as typed and changes nothing. */
export function NumberField({ label, value, onChange, unit, help, error, minimum, disabled }: { label: ReactNode; value: number | null; onChange: (value: number | null) => void; unit?: string; help?: ReactNode; error?: ReactNode; minimum?: number; disabled?: boolean }) {
  const [text, setText] = useState(value === null ? "" : String(value))
  const read = (typed: string) => {
    const plain = typed.trim().replace(",", ".")
    if (!plain) return null
    const number = Number(plain)
    return Number.isFinite(number) && (minimum === undefined || number >= minimum) ? number : undefined
  }
  // Changed elsewhere, as when the measure goes.
  useEffect(() => {
    if (read(text) !== value) setText(value === null ? "" : String(value))
  }, [value])
  const wrong = read(text) === undefined
  return (
    <TextField
      label={label}
      inputMode="decimal"
      autoComplete="off"
      value={text}
      unit={unit}
      help={help}
      disabled={disabled}
      error={wrong ? (minimum === undefined ? "Enter a number." : `Enter a number from ${minimum}.`) : error}
      onChange={(event) => {
        setText(event.target.value)
        const next = read(event.target.value)
        if (next !== undefined) onChange(next)
      }}
    />
  )
}
