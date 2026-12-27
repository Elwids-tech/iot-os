import { lazy, Suspense, useEffect, useMemo, useRef, useState, type ChangeEvent } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate, useParams, useSearchParams } from "react-router-dom"
import { ApiError, type Geofence, type GeofenceActivationBatch, type GeofenceInput, type GeofencePolicy } from "@iot-os/api-client"
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import { DraftBar } from "@iot-os/ui/components/draft-bar"
import { EmptyState } from "@iot-os/ui/components/empty-state"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@iot-os/ui/components/field"
import { Input } from "@iot-os/ui/components/input"
import { Panel, PanelContent, PanelDescription, PanelFooter, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel"
import { SearchableMultiSelect } from "@iot-os/ui/components/searchable-select"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { WorkspacePage } from "@iot-os/ui/templates/workspace-page"
import { MapPinIcon, PlusIcon, Redo2Icon, SaveIcon, Trash2Icon, Undo2Icon } from "lucide-react"
import { toast } from "sonner"
import { LoadError, RequestError, TextField } from "../components/forms"
import { api } from "../lib/api"
import { clientId } from "../lib/client-id"
import { useDirtyContext, useUnsaved } from "../lib/unsaved"
import { DeviceRules } from "./DeviceRules"
import { GeofenceActivation } from "./GeofenceActivation"
import { GeofenceEvents } from "./GeofenceEvents"
import { GeofenceSummary } from "./GeofenceSummary"
import { useFenceAccess } from "./access"
import { closeRing, validateVertices } from "./geometry"
import { assignedTo, ownPolicies } from "./policy"

const LocationMap = lazy(() => import("./LocationMap").then((module) => ({ default: module.LocationMap })))

const defaultPolicy: GeofencePolicy = { outside_for_seconds: 60, max_gap_seconds: 45, minimum_samples: 2, uncertainty_metres: 2 }

type Saved = { data: Geofence; activation: GeofenceActivationBatch }
/** A save as the form says it, without what tells the API which request it is. */
type Content = Omit<GeofenceInput, "operation_uuid" | "expected_revision">

/** What the form holds of a fence; a new one starts empty. */
function formOf(fence: Geofence | undefined) {
  const assignments = fence ? assignedTo(fence) : []
  return {
    name: fence?.name ?? "",
    vertices: (fence?.geometry.coordinates[0] ?? []).slice(0, -1),
    devices: assignments.map((assignment) => assignment.device.uuid),
    policy: assignments[0]?.policy ?? defaultPolicy,
    // Rules saved per device are kept as they are, until someone asks for one rule.
    own: ownPolicies(assignments),
  }
}
/** Two forms that say the same are the same text. */
const textOf = ({ name, vertices, devices, policy, own }: ReturnType<typeof formOf>) => JSON.stringify([name, vertices, devices, policy, own])

/**
 * Draws a fence on the map, chooses its devices and rule, and saves it; a saved fence shows its
 * activation and events. `onBecoming` hears that a new fence, saved with edits made meanwhile, is
 * about to get its address: this form then goes on as that fence's.
 */
export function GeofenceEditor({ onBecoming }: { onBecoming: (uuid: string) => void }) {
  const { organizationUuid = "", geofenceUuid } = useParams()
  const [searchParams] = useSearchParams()
  const activationUuid = searchParams.get("activation")
  const navigate = useNavigate()
  const cache = useQueryClient()
  const { mayChange, query: access } = useFenceAccess()
  const existing = useQuery({
    queryKey: ["geofence", organizationUuid, geofenceUuid],
    queryFn: () => api.geofence(organizationUuid, geofenceUuid!),
    enabled: Boolean(geofenceUuid),
  })
  const bindings = useQuery({ queryKey: ["location-bindings", organizationUuid], queryFn: () => api.locationBindings(organizationUuid) })
  const deviceName = (uuid: string) => bindings.data?.data.find((binding) => binding.device_uuid === uuid)?.device_name

  const [name, setName] = useState("")
  const [vertices, setVertices] = useState<number[][]>([])
  const [history, setHistory] = useState<number[][][]>([])
  const [future, setFuture] = useState<number[][][]>([])
  const [selectedVertex, setSelectedVertex] = useState<number | null>(null)
  const [devices, setDevices] = useState<string[]>([])
  const [policy, setPolicy] = useState<GeofencePolicy>(defaultPolicy)
  const [own, setOwn] = useState<Record<string, GeofencePolicy>>()
  const policyOf = (device: string) => own?.[device] ?? policy
  // What the form was filled from: saving sends this revision, so a newer one is never overwritten unseen.
  const [base, setBase] = useState<{ revision: number; form: string }>()
  function fill(fence: Geofence | undefined) {
    const next = formOf(fence)
    setName(next.name)
    setVertices(next.vertices)
    setDevices(next.devices)
    setPolicy(next.policy)
    setOwn(next.own)
    setHistory([])
    setFuture([])
    setSelectedVertex(null)
    setBase({ revision: fence?.revision ?? 0, form: textOf(next) })
  }
  const form = textOf({ name, vertices, devices, policy, own })
  const latest = useRef(form)
  latest.current = form
  const dirty = Boolean(base) && form !== base?.form
  const newer = Boolean(base && existing.data && existing.data.revision > base.revision)
  useUnsaved(dirty)
  const { setDirty } = useDirtyContext()
  useEffect(() => {
    if (geofenceUuid && !existing.data) return
    // Someone else saved: follow it unless this form has changes of its own.
    if (!base || (newer && !dirty)) fill(existing.data)
  }, [existing.data, geofenceUuid, base, newer, dirty])

  const validation = useMemo(() => validateVertices(vertices), [vertices])
  function changeVertices(next: number[][]) {
    setHistory((items) => [...items.slice(-49), vertices.map((point) => [...point])])
    setFuture([])
    setVertices(next)
    setSelectedVertex(null)
  }
  function undo() {
    setFuture([vertices, ...future])
    setVertices(history.at(-1)!)
    setHistory(history.slice(0, -1))
  }
  function redo() {
    setHistory([...history, vertices])
    setVertices(future[0])
    setFuture(future.slice(1))
  }
  async function copyGeometry() {
    try {
      await navigator.clipboard.writeText(JSON.stringify({ type: "Polygon", coordinates: [closeRing(vertices)] }, null, 2))
      toast.success("Geometry JSON copied. Paste it into an automation geofence node")
    } catch {
      toast.error("Clipboard access failed. Try copying from the automation node instead")
    }
  }

  // A save answered after the person left this page does not bring them back to it.
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])
  // Changes that were sent and not answered, the last first: one of them may be what is stored now.
  // The API knows a change sent again by its ID and content, and makes nothing twice. It refuses
  // an ID it knows with other content, so other content gets a new one.
  const unanswered = useRef<{ operation_uuid: string; expected_revision: number; content: Content }[]>([])
  async function update(uuid: string, expected_revision: number, content: Content): Promise<Saved> {
    const isSame = (one: Content) => JSON.stringify(one) === JSON.stringify(content)
    const send = ({ content, ...request }: (typeof unanswered.current)[number]) => api.updateGeofence(organizationUuid, uuid, { ...request, ...content })
    const change = unanswered.current.find((one) => one.expected_revision === expected_revision && isSame(one.content)) ?? { operation_uuid: clientId(), expected_revision, content }
    const earlier = unanswered.current.filter((one) => one !== change)
    unanswered.current = [change, ...earlier]
    try {
      const saved = await send(change)
      unanswered.current = []
      return saved
    } catch (error) {
      if (!isRefusal(error)) throw error
      unanswered.current = earlier
      // Refused for its revision: the fence changed, by one of the earlier changes or by someone else.
      if (!isRefusal(error, 409) || !earlier.length || (await api.geofence(organizationUuid, uuid)).revision === expected_revision) throw error
      const stored = await firstKnown(earlier, send)
      unanswered.current = []
      if (!stored) throw error
      if (isSame(stored.sent.content)) return stored.saved
      const { geofence_revision } = stored.saved.activation
      // The form's edits are over that one from here on, whatever becomes of this save.
      setBase((base) => base && { ...base, revision: geofence_revision })
      return update(uuid, geofence_revision, content)
    }
  }
  // A new fence is made under one ID however often it is edited and sent, so that it is made once.
  const making = useRef<{ id: string; sent: Content[] }>({ id: clientId(), sent: [] })
  async function create(content: Content) {
    const { id, sent } = making.current
    const send = (as: Content) => api.createGeofence(organizationUuid, { operation_uuid: id, expected_revision: 0, ...as })
    const earlier = sent.filter((one) => JSON.stringify(one) !== JSON.stringify(content))
    making.current = { id, sent: [...earlier, content] }
    try {
      return await send(content)
    } catch (error) {
      if (!isRefusal(error, 409) || !earlier.length) throw error
      // The ID is taken: an earlier request made the fence, though its answer never came. Only the
      // same content gets that fence back, and with the ID taken no other makes anything.
      const made = (await firstKnown(earlier, send))?.saved
      if (!made) throw error
      try {
        return await update(made.data.uuid, made.activation.geofence_revision, content)
      } catch (refused) {
        if (mounted.current) goOnAs(made)
        void keep(made)
        throw refused
      }
    }
  }
  const addressOf = ({ data, activation }: Saved) =>
    `/organizations/${encodeURIComponent(organizationUuid)}/geofences/${encodeURIComponent(data.uuid)}?activation=${encodeURIComponent(activation.uuid)}`
  /** The form stays as it is, and is from here on the saved fence's: what differs is unsaved. */
  function goOnAs(result: Saved) {
    setBase({ revision: result.activation.geofence_revision, form: textOf(formOf(result.data)) })
    if (!geofenceUuid) onBecoming(result.data.uuid)
    navigate(addressOf(result), { replace: true, state: { keepsPage: true } })
  }
  /** What was read of the fence and of the list before is replaced. */
  function keep({ data }: Saved) {
    cache.setQueryData(["geofence", organizationUuid, data.uuid], data)
    return Promise.all([
      cache.invalidateQueries({ queryKey: ["geofences", organizationUuid] }),
      cache.invalidateQueries({ queryKey: ["geofence", organizationUuid] }),
    ])
  }
  const save = useMutation({
    // The form as it is sent, to tell what was edited while it was saving.
    mutationFn: async (_sent: string) => {
      const content: Content = {
        name: name.trim(),
        geometry: { type: "Polygon", coordinates: [[...vertices.map((point) => [...point]), [...vertices[0]]]] },
        assignments: devices.map((device_uuid) => ({ device_uuid, policy: policyOf(device_uuid) })),
      }
      return existing.data ? update(existing.data.uuid, base?.revision ?? 0, content) : create(content)
    },
    onError: () => {
      if (geofenceUuid) void existing.refetch()
    },
    onSuccess: async (result, sent) => {
      toast.success("Geofence saved and activation started")
      if (!mounted.current) {
        // They stay where they went; what was read about this fence is still replaced below.
      } else if (latest.current === sent) {
        fill(result.data)
        // Saved: opening the saved fence is not leaving unsaved work behind.
        setDirty(false)
        navigate(addressOf(result))
      } else {
        // Edits made while it was saving stay, and stay unsaved.
        goOnAs(result)
      }
      await keep(result)
    },
  })

  const back = { to: `/organizations/${organizationUuid}/geofences`, label: "Geofences" }
  const unread = !access.data ? access : geofenceUuid && !existing.data ? existing : null
  if (unread)
    return (
      <WorkspacePage title={geofenceUuid ? "Geofence" : "New geofence"} back={back}>
        {unread.error ? (
          <LoadError error={unread.error} what="this geofence" onRetry={() => unread.refetch()} busy={unread.isFetching} />
        ) : (
          <Skeleton className="h-96 w-full" />
        )}
      </WorkspacePage>
    )
  if (!existing.data && !mayChange)
    return (
      <WorkspacePage title="New geofence" back={back}>
        <EmptyState
          icon={<MapPinIcon />}
          title="You cannot add geofences"
          description="Adding one needs permission to manage and activate devices in this organization."
        />
      </WorkspacePage>
    )
  const policyField = (key: keyof GeofencePolicy) => ({
    type: "number",
    value: policy[key],
    onChange: (event: ChangeEvent<HTMLInputElement>) => setPolicy({ ...policy, [key]: Number(event.target.value) }),
  })
  return (
    <WorkspacePage
      title={existing.data ? existing.data.name : "New geofence"}
      back={back}
      tools={
        mayChange && (
          <p className="text-body text-muted-foreground">
            {/* Touch screens have no right-click; the panel's buttons do the same there. */}
            <span className="pointer-coarse:hidden">Right-click the map to add a point. Drag points to move them; right-click a point to delete it.</span>
            <span className="hidden pointer-coarse:inline">Tap Add point, then drag points to move them. Tap a point, then Delete point to remove it.</span>
          </p>
        )
      }
      draft={
        <DraftBar
          tone={existing.data ? "good" : "info"}
          status={existing.data ? "Active" : "Not saved yet"}
          revision={existing.data ? `Revision ${existing.data.revision}` : undefined}
          dirty={dirty}
        />
      }
      notices={
        <>
          <RequestError error={existing.error ?? save.error} />
          {/* After a lost answer the newer one may be this form's own; saving again tells. */}
          {newer && dirty && !unanswered.current.length && (
            <Alert>
              <AlertTitle>This geofence was changed since you opened it</AlertTitle>
              <AlertDescription>Your edits are still here and cannot be saved over the newer version. Reload discards them.</AlertDescription>
              <AlertAction>
                <Button variant="outline" size="sm" onClick={() => { save.reset(); fill(existing.data) }}>
                  Reload
                </Button>
              </AlertAction>
            </Alert>
          )}
        </>
      }
    >
      <div className="grid min-h-[42rem] gap-(--panel-gap) xl:grid-cols-[minmax(0,1fr)_22rem]">
        <Suspense fallback={<Skeleton className="h-full w-full max-xl:h-80" />}>
          <LocationMap
            className="rounded-panel max-xl:h-80"
            devices={NO_DEVICES}
            editable={mayChange}
            polygon={existing.data?.geometry.coordinates}
            vertices={vertices}
            selectedVertex={selectedVertex}
            onSelectedVertex={setSelectedVertex}
            onVerticesChange={changeVertices}
          />
        </Suspense>
        <Panel aria-labelledby="geofence-form">
          <PanelHeader>
            <PanelTitle id="geofence-form">Fence and automation</PanelTitle>
            <PanelDescription>
              {mayChange
                ? "Saving immediately deploys one independent rule per assigned device."
                : "Changing it needs permission to manage and activate devices."}
            </PanelDescription>
          </PanelHeader>
          <PanelContent>
            <FieldGroup>
              {mayChange ? (
                <>
                  <Field data-invalid={!name.trim()}>
                    <FieldLabel htmlFor="fence-name">Name</FieldLabel>
                    <Input id="fence-name" value={name} maxLength={255} aria-invalid={!name.trim()} onChange={(event) => setName(event.target.value)} />
                  </Field>
                  {bindings.error ? (
                    <LoadError error={bindings.error} what="the GPS devices" onRetry={() => bindings.refetch()} busy={bindings.isFetching} />
                  ) : (
                    <SearchableMultiSelect
                      label="Assigned GPS devices"
                      values={devices}
                      options={(bindings.data?.data ?? []).map((binding) => ({ value: binding.device_uuid, label: binding.device_name }))}
                      onChange={setDevices}
                      maximum={100}
                    />
                  )}
                  <div role="group" aria-label="Boundary" className="flex flex-col gap-2">
                    <div className="flex flex-wrap gap-2">
                      <Button variant="outline" size="sm" disabled={!history.length} onClick={undo}>
                        <Undo2Icon data-icon="inline-start" />
                        Undo
                      </Button>
                      <Button variant="outline" size="sm" disabled={!future.length} onClick={redo}>
                        <Redo2Icon data-icon="inline-start" />
                        Redo
                      </Button>
                      <Button variant="outline" size="sm" onClick={() => changeVertices([...vertices, defaultPoint(vertices)])}>
                        <PlusIcon data-icon="inline-start" />
                        Add point
                      </Button>
                      <Button
                        variant="destructive"
                        size="sm"
                        disabled={selectedVertex === null}
                        onClick={() => changeVertices(vertices.filter((_, index) => index !== selectedVertex))}
                      >
                        <Trash2Icon data-icon="inline-start" />
                        Delete point
                      </Button>
                    </div>
                    {validation ? (
                      <Alert variant="destructive">
                        <AlertTitle>Polygon needs attention</AlertTitle>
                        <AlertDescription>{validation}</AlertDescription>
                      </Alert>
                    ) : (
                      <FieldDescription>{vertices.length} points · ring closes automatically when saved.</FieldDescription>
                    )}
                  </div>
                  {own ? (
                    <div role="group" aria-label="Rules" className="flex flex-col items-start gap-3">
                      <FieldDescription>These devices have rules of their own, and saving keeps them. A device you add gets the rule shown with it.</FieldDescription>
                      <DeviceRules
                        org={organizationUuid}
                        rules={devices.map((uuid) => ({
                          uuid,
                          name: existing.data?.assignments.find((assignment) => assignment.device.uuid === uuid)?.device.name ?? deviceName(uuid),
                          policy: policyOf(uuid),
                        }))}
                      />
                      <Button variant="outline" size="sm" onClick={() => setOwn(undefined)}>
                        Use one rule for all
                      </Button>
                    </div>
                  ) : (
                    <>
                      <TextField label="Outside duration" unit="seconds" min={0} max={86400} {...policyField("outside_for_seconds")} />
                      <TextField label="Minimum samples" min={1} max={1000} {...policyField("minimum_samples")} />
                      <TextField label="Maximum report gap" unit="seconds" min={1} max={86400} {...policyField("max_gap_seconds")} />
                      <TextField label="Boundary uncertainty" unit="metres" min={0} max={100000} step="any" {...policyField("uncertainty_metres")} />
                    </>
                  )}
                </>
              ) : (
                existing.data && <GeofenceSummary org={organizationUuid} fence={existing.data} />
              )}
              <div className="flex flex-col gap-2">
                <Button variant="outline" disabled={Boolean(validation)} onClick={copyGeometry}>
                  Copy geometry JSON
                </Button>
                <FieldDescription>Copies the current boundary{mayChange && ", including unsaved map edits,"} for an automation node.</FieldDescription>
              </div>
            </FieldGroup>
          </PanelContent>
          {mayChange && (
            <PanelFooter>
              <Button className="w-full" disabled={Boolean(validation) || !name.trim() || !devices.length || save.isPending} onClick={() => save.mutate(form)}>
                <SaveIcon data-icon="inline-start" />
                {save.isPending ? "Saving and activating…" : "Save and activate"}
              </Button>
            </PanelFooter>
          )}
        </Panel>
      </div>
      {geofenceUuid && activationUuid && (
        <GeofenceActivation key={activationUuid} org={organizationUuid} fence={geofenceUuid} batch={activationUuid} deviceName={deviceName} mayRetry={mayChange} />
      )}
      {geofenceUuid && <GeofenceEvents org={organizationUuid} fence={geofenceUuid} deviceName={deviceName} />}
    </WorkspacePage>
  )
}

/** The API answered, and stored nothing. */
const isRefusal = (error: unknown, status?: number) => error instanceof ApiError && (status ? error.status === status : error.status >= 400 && error.status < 500)

/** The request that the API knows, with its answer; undefined when it knows none of them. */
async function firstKnown<Sent>(requests: Sent[], send: (request: Sent) => Promise<Saved>) {
  for (const sent of requests) {
    try {
      return { sent, saved: await send(sent) }
    } catch (error) {
      if (!isRefusal(error)) throw error
    }
  }
}

/** The editor shows the fence alone; one array, so the map does not redraw for a new one on every render. */
const NO_DEVICES: never[] = []

function defaultPoint(vertices: number[][]): number[] {
  if (!vertices.length) return [-114, 51]
  if (vertices.length === 1) return [vertices[0][0] + 0.001, vertices[0][1]]
  const first = vertices[0]
  const last = vertices.at(-1)!
  return [(first[0] + last[0]) / 2, (first[1] + last[1]) / 2]
}
