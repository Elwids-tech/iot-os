import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import type { WorkflowNode } from "@iot-os/workflow-editor"
import { Button } from "@iot-os/ui/components/button"
import { Field, FieldDescription, FieldLabel } from "@iot-os/ui/components/field"
import { Textarea } from "@iot-os/ui/components/textarea"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { CopyIcon } from "lucide-react"
import { toast } from "sonner"
import { api } from "../lib/api"
import { RequestError } from "../components/forms"
import { parseGeofenceGeometry } from "../geospatial/geofence-json"

export function GeofenceConfig({ org, node, update }: { org: string; node: WorkflowNode; update: (node: WorkflowNode) => void }) {
  const [search, setSearch] = useState("")
  const [page, setPage] = useState(1)
  const fences = useQuery({ queryKey: ["geofences", org, search, page], queryFn: () => api.geofences(org, search, page) })
  const value = node.config.geometry
  const text = typeof value === "string" ? value : JSON.stringify(value ?? {}, null, 2)
  // Nothing chosen yet is not a mistake.
  const empty = value === undefined || value === ""
  let error = ""
  try { parseGeofenceGeometry(value) } catch (e) { error = e instanceof SyntaxError ? "Enter valid JSON." : (e as Error).message }
  const problem = empty ? "" : error
  const change = (geometry: unknown) => update({ ...node, config: { ...node.config, geometry } })
  return <>
    <SearchableSelect label="Copy a saved geofence" value="" placeholder="Choose a saved boundary" search={search} onSearchChange={(value) => { setSearch(value); setPage(1) }} options={(fences.data?.data ?? []).map((f) => ({ value: f.uuid, label: `${f.name} · revision ${f.revision}` }))} loading={fences.isFetching} page={page} hasNextPage={page < (fences.data?.meta.last_page ?? 1)} onPageChange={setPage} help="Later changes to the saved geofence do not reach this node." onChange={(id) => {
      const fence = fences.data?.data.find((f) => f.uuid === id)
      if (!fence) return
      try { change(parseGeofenceGeometry(fence.geometry)); toast.success(`Imported ${fence.name}, revision ${fence.revision}.`) } catch (e) { toast.error((e as Error).message) }
    }} />
    <RequestError error={fences.error} />
    <Field data-invalid={Boolean(problem)}><FieldLabel htmlFor={`geometry-${node.id}`}>Boundary (GeoJSON)</FieldLabel>
      <Textarea id={`geometry-${node.id}`} rows={6} className="max-h-64 font-mono text-xs" value={text} aria-invalid={Boolean(problem)} onChange={(event) => {
        try { change(parseGeofenceGeometry(event.target.value)) } catch { change(event.target.value) }
      }} />
      <FieldDescription>{problem || "Or paste a Polygon or a GeoJSON Feature."}</FieldDescription>
    </Field>
    {!error && <Button variant="ghost" size="sm" className="w-fit" onClick={async () => {
      try { await navigator.clipboard.writeText(JSON.stringify(parseGeofenceGeometry(value), null, 2)); toast.success("Boundary copied") } catch { toast.error("Could not copy. Select the JSON and copy it manually") }
    }}><CopyIcon data-icon="inline-start" />Copy boundary</Button>}
  </>
}
