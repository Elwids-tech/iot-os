import { useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { Button } from "@iot-os/ui/components/button"
import { DataTable, RowLink, type DataColumn } from "@iot-os/ui/components/data-table"
import { Panel, PanelContent, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { RecordSheet } from "@iot-os/ui/components/record-sheet"
import { Status } from "@iot-os/ui/components/status-mark"
import { PropertyList } from "@iot-os/ui/templates/entity-page"
import { fleet, type FixtureDevice } from "../fixtures"

const meta: Meta<typeof RecordSheet> = { title: "Components/RecordSheet", component: RecordSheet }
export default meta

const rows = fleet.slice(0, 6)

function ListWithSheet() {
  const [at, setAt] = useState<number | null>(1)
  const [shown, setShown] = useState(1)
  const open = (index: number) => {
    setAt(index)
    setShown(index)
  }
  const row = rows[shown]
  const columns: DataColumn<FixtureDevice>[] = [
    {
      id: "device",
      header: "Device",
      mobile: "title",
      cell: (d) => (
        <RowLink
          to={`#${d.uuid}`}
          onClick={(event) => {
            event.preventDefault()
            open(rows.indexOf(d))
          }}
        >
          {d.name}
        </RowLink>
      ),
    },
    { id: "status", header: "Status", mobile: "badge", cell: (d) => <Status value={d.presence} /> },
    { id: "profile", header: "Profile", cell: (d) => d.profile ?? "None" },
  ]
  return (
    <>
      <DataTable
        id="story-record-sheet"
        label="Devices"
        noun={["device", "devices"]}
        rows={rows}
        rowKey={(d) => d.uuid}
        columns={columns}
        current={at === null ? undefined : row.uuid}
      />
      <RecordSheet
        open={at !== null}
        onClose={() => setAt(null)}
        title="Device"
        position={`${shown + 1} of ${rows.length}`}
        previous={{ label: "Previous device", onSelect: shown > 0 ? () => open(shown - 1) : undefined }}
        next={{ label: "Next device", onSelect: shown < rows.length - 1 ? () => open(shown + 1) : undefined }}
        returnFocus={() => document.querySelector<HTMLElement>(`[href="#${row.uuid}"]`)}
      >
        <div className="p-4">
          <Panel>
            <PanelHeader>
              <PanelTitle>{row.name}</PanelTitle>
              <Button size="sm">Edit</Button>
            </PanelHeader>
            <PanelContent>
              <PropertyList items={[{ label: "Code", value: row.code }, { label: "Profile", value: row.profile ?? "None" }]} />
            </PanelContent>
          </Panel>
        </div>
      </RecordSheet>
    </>
  )
}

/**
 * One row of a list, opened over it. The arrows, or J and K, step through the list; Close,
 * Escape and the dimmed page close it, and the focus returns to the row.
 */
export const OverAList: StoryObj = { render: () => <ListWithSheet /> }
