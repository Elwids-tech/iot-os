import * as React from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { FactoryIcon, FlameIcon, LayoutGridIcon, SnowflakeIcon, WarehouseIcon, ZapIcon } from "lucide-react"
import { IconPicker } from "@iot-os/ui/components/icon-picker"
import { IconTile } from "@iot-os/ui/components/icon-tile"

const meta: Meta<typeof IconPicker> = { title: "Components/IconPicker", component: IconPicker }
export default meta

const GROUPS = [
  {
    label: "Buildings",
    icons: [
      { value: "factory", label: "Factory", icon: <FactoryIcon />, words: "plant works" },
      { value: "warehouse", label: "Warehouse", icon: <WarehouseIcon />, words: "store depot" },
    ],
  },
  {
    label: "Energy and climate",
    icons: [
      { value: "zap", label: "Electricity", icon: <ZapIcon />, words: "power" },
      { value: "flame", label: "Flame", icon: <FlameIcon />, words: "boiler gas" },
      { value: "snowflake", label: "Freezer", icon: <SnowflakeIcon />, words: "cold" },
    ],
  },
]

function Picker({ color, disabled }: { color?: string; disabled?: boolean }) {
  const [value, setValue] = React.useState<string | null>("snowflake")

  return (
    <IconPicker
      label="Icon"
      value={value}
      onChange={setValue}
      groups={GROUPS}
      none={{ label: "Icon of its type", icon: <LayoutGridIcon /> }}
      color={color}
      disabled={disabled}
    />
  )
}

export const Default: StoryObj = { render: () => <Picker /> }

export const Coloured: StoryObj = { render: () => <Picker color="#378add" /> }

export const Disabled: StoryObj = { render: () => <Picker disabled /> }

/** The tile a chosen icon and colour make, beside the name it belongs to. */
export const Tiles: StoryObj = {
  render: () => (
    <ul className="flex flex-col gap-2 text-body">
      <li className="flex items-center gap-2">
        <IconTile>
          <LayoutGridIcon />
        </IconTile>
        Zone 4, no colour
      </li>
      <li className="flex items-center gap-2">
        <IconTile color="#378add">
          <SnowflakeIcon />
        </IconTile>
        Cold store
      </li>
      <li className="flex items-center gap-2">
        <IconTile color="#e8710a" size="lg">
          <FlameIcon />
        </IconTile>
        Boiler house
      </li>
    </ul>
  ),
}
