import type { Meta, StoryObj } from "@storybook/react-vite"
import { ReadingTile } from "@iot-os/ui/components/reading-tile"
import { Status } from "@iot-os/ui/components/status-mark"

/**
 * One reading of a device at phone width: its name, newest value and trend. It opens the
 * reading. The note is there only when the value would mislead without it.
 */
const meta: Meta<typeof ReadingTile> = {
  title: "Components/ReadingTile",
  component: ReadingTile,
  globals: { viewport: { value: "phone", isRotated: false } },
}
export default meta
type Story = StoryObj<typeof ReadingTile>

const wave = Array.from({ length: 30 }, (_, index) => ({ x: index / 29, y: Math.sin(index / 4) + index / 20 }))

/** Two to a row, as a device's Overview lays them out. */
export const Tiles: Story = {
  render: () => (
    <div className="grid grid-cols-2 gap-2">
      <ReadingTile name="Humidity" value="71.3" unit="%" points={wave} />
      <ReadingTile name="Door" value="On" word />
      <ReadingTile name="Supply air temperature of the second floor" value="31.9" unit="°C" color="var(--destructive)" points={wave} />
      <ReadingTile name="Battery" value="3.1" unit="V" note="3 h ago" points={wave} />
      <ReadingTile name="Flow" value="11.2" unit="l/s" note={<Status value="uncertain" />} points={wave} />
      <ReadingTile name="Pressure" value="No reading yet" word quiet points={[]} />
    </div>
  ),
}

/** Before the trend arrives the tile has its height already. */
export const WaitingForTheTrend: Story = { args: { name: "Humidity", value: "71.3", unit: "%", points: [] } }
