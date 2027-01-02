import { useState } from "react"
import type { ReportEdition } from "@iot-os/api-client"
import { SelectField } from "@iot-os/ui/components/form-fields"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { periodLabel } from "./model"

export const editionName = (edition: Pick<ReportEdition, "starts_on" | "ends_on" | "version" | "state">) =>
  `${periodLabel(edition)}${edition.version > 1 ? `, version ${edition.version}` : ""}${edition.state === "draft" ? ", draft" : ""}`

/** Another edition of the report. A daily one has hundreds, which are found by typing. */
export function EditionField({ value, editions, onChange }: { value: Pick<ReportEdition, "uuid" | "starts_on" | "ends_on" | "version" | "state">; editions: ReportEdition[]; onChange: (uuid: string) => void }) {
  const [search, setSearch] = useState("")
  const options = editions.map((one) => ({ value: one.uuid, label: editionName(one) }))
  if (options.length <= 24) return <SelectField label="Edition" labelHidden value={value.uuid} options={options} onChange={onChange} />
  const wanted = search.trim().toLowerCase()
  return (
    <SearchableSelect
      label="Edition"
      labelHidden
      value={value.uuid}
      selectedLabel={editionName(value)}
      options={options.filter((one) => one.label.toLowerCase().includes(wanted))}
      search={search}
      onSearchChange={setSearch}
      emptyText="No edition with that date."
      onChange={onChange}
    />
  )
}
