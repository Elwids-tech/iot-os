import type { Meta, StoryObj } from "@storybook/react-vite"
import { BellIcon, CpuIcon, HouseIcon, LayoutGridIcon, SparklesIcon } from "lucide-react"
import { TabBar } from "@iot-os/ui/components/tab-bar"

const meta: Meta<typeof TabBar> = {
  title: "Components/TabBar",
  component: TabBar,
  parameters: { layout: "fullscreen" },
  globals: { viewport: { value: "phone", isRotated: false } },
  render: (args) => (
    <div className="-m-6 flex min-h-svh flex-col">
      <main className="flex-1 p-4 text-body text-muted-foreground">The page scrolls under the bar.</main>
      <TabBar {...args} />
    </div>
  ),
}
export default meta

const tabs = (waiting: number) => [
  { id: "home", label: "Home", icon: <HouseIcon />, to: "#home", current: true },
  { id: "alerts", label: "Alerts", icon: <BellIcon />, to: "#alerts", count: waiting, countLabel: "waiting for you" },
  { id: "devices", label: "Devices", icon: <CpuIcon />, to: "#devices" },
  { id: "dashboards", label: "Dashboards", icon: <LayoutGridIcon />, to: "#dashboards" },
  { id: "assistant", label: "Assistant", icon: <SparklesIcon />, to: "#assistant" },
]

/** A phone's main screens. The number is read out with the tab's name: "Alerts, 3 waiting for you". */
export const Waiting: StoryObj<typeof TabBar> = { args: { items: tabs(3) } }

/** Above 99 the number stops counting. */
export const Many: StoryObj<typeof TabBar> = { args: { items: tabs(240) } }

/** Someone who may not open dashboards, where the assistant is off. Nothing waits. */
export const Fewer: StoryObj<typeof TabBar> = { args: { items: tabs(0).slice(0, 3) } }
