import type { Meta, StoryObj } from "@storybook/react-vite"
import { StatTile, type StatLook } from "@iot-os/ui/components/stat-tile"
import { WidgetBody, WidgetCard, WidgetFooter, WidgetHeader, WidgetTitle } from "@iot-os/ui/components/widget-card"
import { statEms, statFit, type StatFit } from "@iot-os/ui/lib/stat"

const meta: Meta = { title: "Components/StatTile" }
export default meta

const cold = [-20.4, -20.9, -21.1, -20.2, -19.4, -18.6, -18.2, -19.1, -19.9, -20.3, -19.7, -19.3]
const steady = [12.1, 12.12, 12.1, 12.09, 12.11, 12.1, 12.08, 12.1]
const points = (values: number[]) => values.map((y, index) => ({ x: index / (values.length - 1), y }))
const box = { width: 230, height: 150 }
const fit = statFit(box, { ems: statEms("Power on", true, ""), detail: true, trend: true })

/** Four readings of one device: they share one size, set by the longest value. */
function Tiles({ look, tinted, size = fit }: { look?: StatLook; tinted?: boolean; size?: StatFit }) {
  return (
    <ul className="grid gap-2" style={{ gridTemplateColumns: "repeat(2, 230px)", gridAutoRows: 150 }}>
      <li className="flex">
        <StatTile name="Cold room" value="−19.3" unit="°C" mark={{ color: "var(--success)", label: "Normal" }} detail="Low −21.1 · high −18.2" trend={{ points: points(cold), limit: -15, color: "var(--widget-series-1)" }} fit={size} look={look} />
      </li>
      <li className="flex">
        <StatTile name="Loading bay" value="−9.8" unit="°C" mark={{ color: "var(--destructive)", label: "Critical" }} detail="Low −20.4 · high −9.8" valueColor={tinted ? undefined : "var(--destructive)"} tint={tinted ? "var(--destructive)" : undefined} trend={{ points: points([-20, -20.4, -19, -17, -13, -9.8]), limit: -15, color: "var(--destructive)" }} fit={size} look={look} />
      </li>
      <li className="flex">
        <StatTile name="Battery" value="12.1" unit="V" detail="Low 12.0 · high 12.1" trend={{ points: points(steady), color: "var(--widget-series-1)" }} fit={size} look={look} />
      </li>
      <li className="flex">
        <StatTile name="Compressor" value="Power on" word mark={{ color: "var(--success)" }} detail="Changed 4 times in 24 h" strip={[{ from: 0, to: 0.3, color: "var(--success)" }, { from: 0.45, to: 1, color: "var(--success)" }]} fit={size} look={look} />
      </li>
    </ul>
  )
}

export const Default: StoryObj = { render: () => <Tiles /> }
export const Centred: StoryObj = { render: () => <Tiles look={{ align: "center", unitStyle: "raised" }} /> }
export const RightWithUnitByName: StoryObj = { render: () => <Tiles look={{ align: "right", unitStyle: "name" }} /> }
export const Background: StoryObj = { render: () => <Tiles tinted /> }
export const SideBySide: StoryObj = {
  render: () => <Tiles look={{ layout: "side" }} size={statFit(box, { ems: statEms("Power on", true, ""), side: true, detail: true, trend: true })} />,
}

/** One reading fills its card without a tile of its own. A currency symbol goes before the number. */
export const Single: StoryObj = {
  render: () => (
    <WidgetCard className="h-56 w-80">
      <WidgetHeader>
        <WidgetTitle>Energy cost</WidgetTitle>
      </WidgetHeader>
      <WidgetBody className="flex flex-col gap-2">
        <StatTile framed={false} name="Today" value="1,284" unit="$" detail="▲ 96 in 24 h" trend={{ points: points([900, 960, 1010, 1100, 1190, 1284]), color: "var(--widget-series-1)" }} fit={statFit({ width: 290, height: 130 }, { ems: statEms("1,284", false, "$"), detail: true, trend: true })} />
        <WidgetFooter>Live · updated 4 s ago · last 24 hours</WidgetFooter>
      </WidgetBody>
    </WidgetCard>
  ),
}
