import { useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { PullToRefresh } from "@iot-os/ui/components/pull-to-refresh"

/**
 * Pull the page down from its top, with a finger or a touch-emulating browser, and let go
 * once the mark turns to the accent colour. The installed app has one in its shell, for
 * every page.
 */
const meta: Meta = { title: "Components/PullToRefresh", globals: { viewport: { value: "phone", isRotated: false } } }
export default meta

function Page() {
  const [times, setTimes] = useState(0)
  return (
    <div className="-m-6 min-h-svh p-6">
      <PullToRefresh
        onRefresh={async () => {
          await new Promise((done) => setTimeout(done, 800))
          setTimes((count) => count + 1)
        }}
      />
      <p>Refreshed {times} times.</p>
      <p data-no-pull="" className="mt-6 rounded-box border p-6 text-muted-foreground">
        A pull that starts here (data-no-pull) is this box's own.
      </p>
    </div>
  )
}
export const Default: StoryObj = { render: () => <Page /> }
