import * as React from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { ColorPicker } from "@iot-os/ui/components/color-picker"

const meta: Meta<typeof ColorPicker> = { title: "Components/ColorPicker", component: ColorPicker }
export default meta

const PRESETS = [
  { value: "normal", label: "Normal", color: "var(--success)", hex: "#006133" },
  { value: "warning", label: "Warning", color: "var(--warning)", hex: "#844600" },
  { value: "critical", label: "Critical", color: "var(--destructive)", hex: "#be1218" },
]

function WithPresets({ disabled }: { disabled?: boolean }) {
  const [preset, setPreset] = React.useState<string | undefined>("warning")
  const [own, setOwn] = React.useState("#378add")
  const chosen = PRESETS.find((item) => item.value === preset)

  return (
    <ColorPicker
      label="Threshold colour"
      color={chosen?.color ?? own}
      value={chosen?.hex ?? own}
      presets={PRESETS}
      preset={preset}
      disabled={disabled}
      onPreset={setPreset}
      onColor={(hex) => {
        setPreset(undefined)
        setOwn(hex)
      }}
    />
  )
}

function ColoursOnly() {
  const [color, setColor] = React.useState("#7f77dd")

  return <ColorPicker label="Series colour" color={color} value={color} onColor={setColor} />
}

/** Named presets first, then any colour: swatches, a hex field, the system's picker. */
export const Presets: StoryObj = { render: () => <WithPresets /> }

export const Colours: StoryObj = { render: () => <ColoursOnly /> }

export const Disabled: StoryObj = { render: () => <WithPresets disabled /> }
