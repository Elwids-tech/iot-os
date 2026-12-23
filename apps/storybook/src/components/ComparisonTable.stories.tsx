import type { Meta, StoryObj } from "@storybook/react-vite"
import { ComparisonTable } from "@iot-os/ui/components/comparison-table"
import { Panel, PanelContent, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"

const meta: Meta = { title: "Components/ComparisonTable" }
export default meta

/** Two devices over one period: the second minus the first, with its share of the first. */
export const TwoDevices: StoryObj = {
  render: () => (
    <Panel className="max-w-sm">
      <PanelHeader>
        <PanelTitle>Compressor power</PanelTitle>
      </PanelHeader>
      <PanelContent flush>
        <ComparisonTable
          caption="Power of Compressor A and Compressor B, last 7 days"
          columns={[
            { key: "a", name: "Compressor A", color: "var(--series-1)" },
            { key: "b", name: "Compressor B", color: "var(--series-2)" },
          ]}
          rows={[
            { key: "average", label: "Average over time", values: ["6.2 kW", "8.3 kW"], difference: "+2.1 kW", share: "+34%" },
            { key: "above", label: "Time at or above 8 kW", values: ["4 d 5 h", "4 d 6 h"], difference: "+1 h", share: "+1%" },
            { key: "below", label: "Average below 8 kW", values: ["0.3 kW", "3.1 kW"], difference: "+2.8 kW", share: "+933%" },
            { key: "covered", label: "Period with readings", values: ["100%", "91.4%"] },
          ]}
        />
      </PanelContent>
    </Panel>
  ),
}

/** Four at once scroll sideways while the figures' names stay in view. A missing figure is a dash. */
export const FourDevices: StoryObj = {
  render: () => (
    <Panel className="max-w-sm">
      <PanelContent flush>
        <ComparisonTable
          caption="Energy of four meters, last 7 days"
          columns={["North meter", "South meter", "Packing line", "Cold store"].map((name, index) => ({
            key: name,
            name,
            detail: "Energy",
            color: `var(--series-${index + 1})`,
          }))}
          rows={[
            { key: "total", label: "Total", values: ["1,204 kWh", "980 kWh", null, "2,310 kWh"] },
            { key: "highest", label: "Highest day", values: ["210 kWh", "166 kWh", null, "352 kWh"] },
          ]}
        />
      </PanelContent>
    </Panel>
  ),
}
