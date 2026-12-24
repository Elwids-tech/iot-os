import { useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { MentionMenu, mentionOptionId } from "@iot-os/ui/components/mention-menu"
import { Textarea } from "@iot-os/ui/components/textarea"
import { CpuIcon, WorkflowIcon } from "lucide-react"

const groups = [
  {
    label: "Devices",
    options: [
      { id: "device:1", name: "Humidity sensor 1", detail: "Greenhouse", icon: <CpuIcon /> },
      { id: "device:2", name: "Humidity sensor 2", detail: "Packing hall", icon: <CpuIcon /> },
    ],
  },
  { label: "Automations", options: [{ id: "automation:1", name: "Humidity too high", icon: <WorkflowIcon /> }] },
]
const all = groups.flatMap((group) => group.options)

function Example({ empty = false }: { empty?: boolean }) {
  const [open, setOpen] = useState(true)
  const [active, setActive] = useState<string | null>(empty ? null : all[0].id)
  const [text, setText] = useState("Show me @hum")
  return (
    <div className="flex h-96 max-w-md items-end">
      <MentionMenu
        id="mentions"
        open={open}
        label="What to name"
        groups={empty ? [] : groups}
        active={active}
        onActive={setActive}
        onPick={(id) => {
          setText(`Show me @${all.find((one) => one.id === id)?.name} `)
          setOpen(false)
        }}
        onClose={() => setOpen(false)}
        status={empty ? "Nothing here has that name." : undefined}
      >
        <Textarea
          aria-label="Message"
          aria-haspopup="listbox"
          aria-controls={open ? "mentions" : undefined}
          aria-autocomplete="list"
          aria-activedescendant={open && active ? mentionOptionId("mentions", active) : undefined}
          value={text}
          onChange={(event) => {
            setText(event.target.value)
            setOpen(event.target.value.includes("@"))
          }}
          onKeyDown={(event) => {
            const at = all.findIndex((one) => one.id === active)
            if (event.key === "ArrowDown") setActive(all[(at + 1) % all.length].id)
            if (event.key === "ArrowUp") setActive(all[(at - 1 + all.length) % all.length].id)
            if (event.key === "Escape") setOpen(false)
          }}
        />
      </MentionMenu>
    </div>
  )
}

const meta = { title: "Components/MentionMenu", component: Example } satisfies Meta<typeof Example>
export default meta
type Story = StoryObj<typeof meta>

export const Open: Story = { args: {} }
export const NothingFound: Story = { args: { empty: true } }
