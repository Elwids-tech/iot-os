import type { Meta, StoryObj } from "@storybook/react-vite"
import { SummaryTiles } from "@iot-os/ui/components/summary-tiles"

const meta: Meta<typeof SummaryTiles> = { title: "Components/SummaryTiles", component: SummaryTiles }
export default meta

/**
 * The figures over a list that say what needs attention. Each is a link to the rows it
 * counts, and the outlined one is what the list shows now.
 */
export const Default: StoryObj = {
  render: () => (
    <SummaryTiles
      label="Summary"
      tiles={[
        { label: "Active now", hint: "Conditions currently true", value: 20, tone: "warning", to: "/alerts", current: true },
        { label: "Active, unacknowledged", hint: "Nobody has confirmed seeing these", value: 19, tone: "critical", to: "/alerts?acknowledged=0" },
        { label: "Cleared, unacknowledged", hint: "History waiting for review", value: 3843, to: "/alerts?condition=cleared" },
      ]}
    />
  ),
}

/** Zero loses its colour, and a figure that is still loading shows a dash. */
export const QuietAndLoading: StoryObj = {
  render: () => (
    <SummaryTiles
      label="Summary"
      tiles={[
        { label: "Active now", hint: "Conditions currently true", value: 0, tone: "warning", to: "/alerts" },
        { label: "Active, unacknowledged", hint: "Nobody has confirmed seeing these", value: undefined, tone: "critical", to: "/alerts?acknowledged=0" },
      ]}
    />
  ),
}
