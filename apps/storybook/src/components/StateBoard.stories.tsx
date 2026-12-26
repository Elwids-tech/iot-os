import type { Meta, StoryObj } from "@storybook/react-vite"
import { StateBoard, StateMark, StateWall, type BoardItem, type BoardRowItem, type BoardStripPart } from "@iot-os/ui/components/state-board"
import { WidgetBody, WidgetCard, WidgetHeader, WidgetTitle } from "@iot-os/ui/components/widget-card"
import type { BoardState, BoardTextSize, WallTextSize } from "@iot-os/ui/lib/state-board"

const meta: Meta = { title: "Components/StateBoard" }
export default meta

const WORDS: Record<BoardState, string> = { running: "Running", stopped: "Idle", unknown: "No data" }
const strip = (...parts: [BoardState, number][]): BoardStripPart[] => {
  let from = 0
  return parts.map(([state, to]) => {
    const part = { state, from, to }
    from = to
    return part
  })
}
const row = (number: number, state: BoardState, span: BoardItem["span"], share: string | null, ...parts: [BoardState, number][]): BoardRowItem => ({
  id: String(number),
  name: `Machine 0${number}`,
  state,
  word: WORDS[state],
  span,
  share,
  strip: strip(...parts),
})
const stopped = [
  row(4, "stopped", [{ value: "5", unit: "h" }, { value: "00" }], "20%", ["running", 15], ["stopped", 75]),
  row(2, "stopped", [{ value: "10", unit: "min" }], "90%", ["running", 40], ["stopped", 52], ["running", 73], ["stopped", 75]),
]
const running = [
  row(1, "running", [{ value: "20", unit: "h" }, { value: "00" }], "100%", ["running", 75]),
  row(3, "running", [{ value: "3", unit: "h" }, { value: "00" }], "50%", ["stopped", 30], ["unknown", 45], ["running", 75]),
]
const silent = [row(5, "unknown", "2 Mar", null, ["unknown", 75])]
const all = [running[0], stopped[1], running[1], stopped[0], silent[0]]
const count = { running: 2, reporting: 4, silent: 1, word: "running" }
const ticks = [0, 25, 50, 75, 100].map((at) => ({ at, label: `${String((at * 24) / 100).padStart(2, "0")}:00` }))

const Board = ({ width, size }: { width: number | string; size?: BoardTextSize }) => (
  <WidgetCard style={{ width }}>
    <WidgetHeader>
      <WidgetTitle>State board</WidgetTitle>
    </WidgetHeader>
    <WidgetBody>
      <StateBoard
        count={count}
        note="Today"
        groups={[
          { label: "Idle, longest first", items: stopped },
          { label: "Running, longest first", items: running },
          { label: "Not reporting", items: silent },
        ]}
        ticks={ticks}
        until={75}
        shareLabel="Running"
        explanation="The percentage is of the time with data. Hatched time has none and is left out."
        size={size}
        state={{ tone: "good", label: "Live" }}
        time="18:00"
      />
    </WidgetBody>
  </WidgetCard>
)
const Wall = ({ width, height, size, items = all }: { width: number; height: number; size?: WallTextSize; items?: BoardItem[] }) => (
  <div style={{ width, height }}>
    <StateWall title="Hall" count={count} items={items} time="18:00" size={size} box={{ width, height }} />
  </div>
)

export const Rows: StoryObj = { render: () => <Board width={1000} /> }
export const LargeText: StoryObj = { render: () => <Board width={1000} size="large" /> }
/** On a phone the strip stands under the name. */
export const Phone: StoryObj = { render: () => <Board width={358} /> }
export const Tiles: StoryObj = { render: () => <Wall width={1000} height={520} /> }
export const TilesLargeText: StoryObj = { render: () => <Wall width={1000} height={520} size="large" /> }
/** Nine tiles on a 1920 × 1080 screen: no text is under 36 pixels. */
export const Tv: StoryObj = {
  render: () => <Wall width={1888} height={980} items={[...all, ...[6, 7, 8, 9].map((number) => ({ ...running[0], id: String(number), name: `Machine 0${number}` }))]} />,
}
/** The three shapes, which say the state without the colour. */
export const Marks: StoryObj = {
  render: () => (
    <div className="flex gap-6">
      {(["running", "stopped", "unknown"] as const).map((state) => (
        <span key={state} className="flex items-center gap-2 text-body">
          <StateMark state={state} />
          {WORDS[state]}
        </span>
      ))}
    </div>
  ),
}
