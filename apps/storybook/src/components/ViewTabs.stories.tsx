import { useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { ViewTabs } from "@iot-os/ui/components/view-tabs"

const meta: Meta<typeof ViewTabs> = { title: "Components/ViewTabs", component: ViewTabs }
export default meta

function Demo({ className }: { className?: string }) {
  const [value, setValue] = useState("all")
  return (
    <div className={className}>
      <ViewTabs
        label="Status"
        value={value}
        onChange={setValue}
        options={[
          { value: "all", label: "All", count: 1312 },
          { value: "online", label: "Online", count: 1301 },
          { value: "offline", label: "Offline", count: 6, tone: "critical" },
          { value: "setup", label: "Needs setup", count: 5, tone: "warning" },
          { value: "failed", label: "Failed", count: 0, tone: "critical" },
        ]}
      />
    </div>
  )
}

/** The saved views of a list. A count is coloured when its rows need attention, and stays quiet at zero. */
export const Counts: StoryObj = { render: () => <Demo /> }

/** Where the box is wider than its place, such as a phone, it scrolls sideways. */
export const Narrow: StoryObj = { render: () => <Demo className="w-64" /> }
