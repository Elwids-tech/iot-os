import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { Panel, PanelContent, PanelDescription, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { cn } from "@iot-os/ui/lib/utils"
import { api } from "../lib/api"
import { Confirm, LoadError } from "../components/forms"
import { useUnsaved } from "../lib/unsaved"
import { useStudio } from "../profiles/use-studio"
import { useDeviceOrganization } from "../devices/shared"
import { thresholdKind } from "./model"
import { SETS_KEY, ThresholdForm, useForgetThresholds } from "./ThresholdForm"

const KIND_LABEL = { numeric: "Number", values: "States", counter: "Counter" }

/** The profile page's Thresholds tab: a level for each range or state of each reading. */
export default function ProfileThresholds() {
  const { org, profile } = useStudio()
  const canManage = useDeviceOrganization().query.data?.capabilities?.thresholds?.manage ?? false
  const sets = useQuery({
    queryKey: [SETS_KEY, org, "profile", profile.uuid],
    queryFn: () => api.thresholds(org, { profile: profile.uuid }),
  })
  const readings = profile.parameters.flatMap((draft) => {
    const kind = thresholdKind(draft)
    return kind ? [{ kind, parameter: { ...draft, validation: draft.validation_logic, display: draft.display_config } }] : []
  })
  const [chosen, setChosen] = useState<string>()
  const [dirty, setDirty] = useState(false)
  const [leaving, setLeaving] = useState<string>()
  const [removing, setRemoving] = useState(false)
  const forget = useForgetThresholds(org)
  useUnsaved(dirty)

  const current =
    readings.find((reading) => reading.parameter.uuid === chosen) ??
    readings.find((reading) => reading.kind !== "counter") ??
    readings[0]
  if (!current)
    return (
      <Panel>
        <EmptyState
          title="No readings that can have thresholds"
          description="Numbers, on/off readings and choices can. Add one on the Parameters tab."
        />
      </Panel>
    )
  if (sets.error) return <LoadError error={sets.error} what="the thresholds" onRetry={() => sets.refetch()} />
  if (!sets.data) return <Skeleton className="h-64 w-full" />

  const setOf = (uuid: string) => sets.data.find((set) => set.parameter_uuid === uuid && !set.device_uuid)
  const stored = setOf(current.parameter.uuid)
  const overrides = sets.data.filter((set) => set.parameter_uuid === current.parameter.uuid && set.device_uuid).length

  return (
    <div className="grid min-w-0 items-start gap-(--panel-gap) lg:grid-cols-[16rem_minmax(0,56rem)]">
      <Panel aria-labelledby="threshold-readings">
        <PanelHeader>
          <PanelTitle id="threshold-readings">Readings</PanelTitle>
        </PanelHeader>
        <ul className="flex flex-col gap-0.5 p-1.5">
          {readings.map(({ parameter, kind }) => {
            const on = parameter.uuid === current.parameter.uuid
            return (
              <li key={parameter.uuid}>
                <button
                  type="button"
                  aria-current={on || undefined}
                  className={cn(
                    "flex w-full items-center gap-2 rounded-box px-2.5 py-1.5 text-left hover:bg-muted focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:outline-none",
                    on && "bg-accent",
                  )}
                  onClick={() => (dirty ? setLeaving(parameter.uuid) : setChosen(parameter.uuid))}
                >
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-medium">{parameter.label}</span>
                    <span className="block truncate text-meta text-muted-foreground">
                      {KIND_LABEL[kind]}
                      {parameter.unit ? ` · ${parameter.unit}` : ""}
                    </span>
                  </span>
                  <span className="text-meta">
                    {setOf(parameter.uuid) ? <StatusMark tone="good">Set</StatusMark> : <StatusMark tone="muted">Not set</StatusMark>}
                  </span>
                </button>
              </li>
            )
          })}
        </ul>
      </Panel>
      <Panel aria-labelledby="threshold-reading">
        <PanelHeader>
          <PanelTitle id="threshold-reading">{current.parameter.label}</PanelTitle>
          <PanelDescription className="ml-auto">
            Every device of this profile
            {overrides > 0 && `, except ${overrides} with ${overrides === 1 ? "its" : "their"} own values`}
          </PanelDescription>
        </PanelHeader>
        <PanelContent>
          {stored?.unit_changed && (
            <Alert className="mb-3">
              <AlertDescription>
                These were written in {stored.unit || "no unit"} and the reading is now in {current.parameter.unit || "no unit"}. Check the
                numbers and save; panels show no ranges until then.
              </AlertDescription>
            </Alert>
          )}
          {current.kind === "counter" ? (
            <p className="text-muted-foreground">Limits on a counter's use aren't available yet.</p>
          ) : (
            <ThresholdForm
              key={`${current.parameter.uuid}:${stored?.revision ?? 0}`}
              org={org}
              profile={profile.uuid}
              parameter={current.parameter}
              stored={stored}
              canManage={canManage && profile.status !== "archived"}
              onDirty={setDirty}
              actions={
                stored && (
                  <Button type="button" size="sm" variant="ghost" onClick={() => setRemoving(true)}>
                    Remove
                  </Button>
                )
              }
            />
          )}
        </PanelContent>
      </Panel>
      <Confirm
        open={Boolean(leaving)}
        title="Discard unsaved changes?"
        description={`Your changes to ${current.parameter.label} are not saved.`}
        action="Discard"
        onClose={() => setLeaving(undefined)}
        onConfirm={async () => {
          setDirty(false)
          setChosen(leaving)
          setLeaving(undefined)
        }}
      />
      <Confirm
        open={removing}
        title={`Remove the thresholds of ${current.parameter.label}?`}
        description="Panels that follow them show no ranges. Devices with their own values keep them."
        action="Remove"
        onClose={() => setRemoving(false)}
        onConfirm={async () => {
          await api.deleteThresholds(org, stored!.uuid)
          await forget()
          setRemoving(false)
        }}
      />
    </div>
  )
}
