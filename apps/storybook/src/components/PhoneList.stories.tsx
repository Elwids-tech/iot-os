import { useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { CheckIcon } from "lucide-react"
import { Button } from "@iot-os/ui/components/button"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { PhoneList, PhoneSelectBar, PhoneSort, type PhoneSection } from "@iot-os/ui/components/phone-list"
import { StatusMark } from "@iot-os/ui/components/status-mark"

/**
 * A list people act on, at phone width: rows of three lines in sections, each with its own
 * heading and **Show more**. A row says what it is, why it is there, and where and since when,
 * with one thing to do at the right. Boxes show only while selecting.
 */
const meta: Meta = { title: "Components/PhoneList", globals: { viewport: { value: "phone", isRotated: false } } }
export default meta

type Room = { id: string; name: string; why: string; where: string; tone: "critical" | "warning"; done?: boolean; times?: number }
const rooms: Room[] = [
  { id: "1", name: "Too warm — Cold room 2", why: "8.4 °C, limit 5.0 °C · 20 s ago", where: "Critical · Cold store · 11 min", tone: "critical" },
  { id: "2", name: "Device offline — Loading dock sensor", why: "Last heard 13:05:12", where: "North plant · 40 min", tone: "warning", times: 4 },
  { id: "3", name: "Too warm — Cold room 4", why: "6.1 °C, limit 5.0 °C · 32 s ago", where: "Critical · Cold store · 25 min · with Maya", tone: "critical", done: true },
]
const sections = (change: Partial<PhoneSection<Room>> = {}): PhoneSection<Room>[] => [
  { id: "open", title: "2 not acknowledged", rows: rooms.filter((room) => !room.done) },
  { id: "done", title: "1 acknowledged, still active", rows: rooms.filter((room) => room.done), ...change },
]
function List({ problem, selecting, change, ...props }: { problem?: string; selecting?: boolean; change?: Partial<PhoneSection<Room>> } & Partial<React.ComponentProps<typeof PhoneList<Room>>>) {
  const [keys, setKeys] = useState<string[]>(selecting ? ["1"] : [])
  const [view, setView] = useState("mine")
  return (
    <div className="-m-6 flex min-h-svh flex-col">
      {selecting && (
        <PhoneSelectBar count={keys.length} onStop={() => setKeys([])}>
          <Button variant="ghost" size="sm" onClick={() => setKeys(["1", "2"])}>
            Select all 2
          </Button>
        </PhoneSelectBar>
      )}
      <div className="flex flex-1 flex-col p-4">
        <PhoneList<Room>
          label="Alerts"
          noun={["alert", "alerts"]}
          views={{
            label: "Alerts to show",
            value: view,
            options: [
              { value: "mine", label: "For you", count: 3 },
              { value: "active", label: "All active", count: 12 },
              { value: "cleared", label: "Cleared", count: 140 },
            ],
            onChange: setView,
          }}
          sections={sections(change)}
          rowKey={(room) => room.id}
          rowHref={(room) => `#${room.id}`}
          row={(room) => ({
            title: room.name,
            lead: (
              <StatusMark tone={room.tone}>
                <span className="sr-only">{room.tone}</span>
              </StatusMark>
            ),
            badge: room.times && <span className="text-meta text-muted-foreground">{room.times} times</span>,
            lines: [room.why, room.where],
            problem: room.id === "1" ? problem : undefined,
            end: !room.done && (
              <Button variant="outline" size="icon" aria-label={`Acknowledge ${room.name}`}>
                <CheckIcon />
              </Button>
            ),
          })}
          selecting={selecting}
          selection={{ value: keys, onChange: setKeys }}
          canSelect={(room) => !room.done}
          action={selecting && keys.length > 0 && <Button>Acknowledge {keys.length}</Button>}
          {...props}
        />
      </div>
    </div>
  )
}

export const Sections: StoryObj = { render: () => <List change={{ hasMore: true }} /> }
/** A tap ticks the whole row; the action waits at the bottom of the screen. */
export const Selecting: StoryObj = { render: () => <List selecting /> }
/** What was refused stays on its row, which does not move. */
export const Refused: StoryObj = { render: () => <List problem="Not acknowledged. You do not have permission for this action in this organization." /> }
/** One section that cannot be read does not take the other down. */
export const FailedSection: StoryObj = {
  render: () => <List change={{ rows: undefined, error: <p role="alert">These alerts could not be loaded.</p> }} />,
}
export const Loading: StoryObj = { render: () => <List sections={[{ id: "all", rows: undefined }]} /> }
export const Empty: StoryObj = {
  render: () => (
    <List
      sections={[{ id: "all", rows: [] }]}
      empty={<EmptyState inset title="Nothing waits for you" action={<Button variant="outline" size="sm">See all active</Button>} />}
    />
  ),
}
/** With a search or a filter on, an empty list says how to get back. */
export const NoMatch: StoryObj = { render: () => <List sections={[{ id: "all", rows: [] }]} filtered onReset={() => {}} /> }

/** Rows that lead elsewhere: a sentence that is never cut, with an arrow after it. */
export const Leads: StoryObj = {
  render: () => (
    <PhoneList
      label="Also worth a look"
      noun={["link", "links"]}
      sections={[{ id: "links", rows: ["3 active devices have sent nothing for over a day", "2 automations failed or were suspended"] }]}
      rowKey={(text) => text}
      rowHref={() => "#"}
      row={(text) => ({ title: text, lead: <StatusMark tone="warning" />, lines: [], leads: true })}
    />
  ),
}

/** What each row reads now, at the right, and the order behind **More actions**. */
export const Values: StoryObj = {
  render: function Render() {
    const [sort, setSort] = useState("name")
    const rooms = [
      { name: "Cold room 1", value: "3.1", age: "9 s" },
      { name: "Cold room 2", value: "8.4", age: "10 s" },
      { name: "Cold room 3", value: "2.8", age: "11 s" },
    ]
    return (
      <div className="flex flex-col gap-3">
        <PhoneSort
          label="rooms"
          value={sort}
          options={[
            { value: "name", label: "Name, A to Z" },
            { value: "-name", label: "Name, Z to A" },
          ]}
          onChange={setSort}
        />
        <PhoneList
          label="Rooms"
          noun={["room", "rooms"]}
          sections={[{ id: "rooms", rows: sort === "name" ? rooms : [...rooms].reverse() }]}
          rowKey={(room) => room.name}
          rowHref={() => "#"}
          row={(room) => ({
            title: room.name,
            lead: <StatusMark tone="good" />,
            lines: [null, "Cold store"],
            value: (
              <span className="flex flex-col">
                <span className="font-mono tabular-nums">
                  {room.value} <span className="text-meta text-muted-foreground">°C</span>
                </span>
                <span className="text-meta text-muted-foreground tabular-nums">{room.age}</span>
              </span>
            ),
          })}
        />
      </div>
    )
  },
}
