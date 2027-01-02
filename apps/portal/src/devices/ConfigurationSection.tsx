import { RelativeTime } from "@iot-os/ui/components/freshness"
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useSearchParams } from "react-router-dom"
import {
  type DeviceCandidate,
  type DeviceDetail,
  type DeviceMapping,
  type DeviceDraft,
  type DeviceProfileArtifact,
  type DeviceProfileParameter,
  type DeviceValidation,
} from "@iot-os/api-client"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { Button } from "@iot-os/ui/components/button"
import {
  Alert,
  AlertTitle,
  AlertDescription,
} from "@iot-os/ui/components/alert"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@iot-os/ui/components/dropdown-menu"
import { FieldGroup } from "@iot-os/ui/components/field"
import { Panel, PanelTitle } from "@iot-os/ui/components/panel"
import { keepToastsAbove } from "@iot-os/ui/components/sonner"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { ChevronDownIcon, CircleAlertIcon, Loader2Icon } from "lucide-react"
import { api } from "../lib/api"
import { useUnsaved } from "../lib/unsaved"
import { Choice, RequestError, Confirm } from "../components/forms"
import {
  configurationRevision,
  DevicePages,
  discoveryPath,
  formatTime,
  metricCount,
  profilePath,
  Section,
  via,
} from "./shared"
import {
  autoMatches,
  configurationChanges,
  configured,
  draftProblems,
  sameConfiguration,
  type DraftProblems,
} from "./mapping"
import { MeasurementTable } from "./MeasurementsSection"
import { ConfigurationHistory, storedConfiguration } from "./ConfigurationHistory"
import { ConfigurationReadings } from "./ConfigurationReadings"
import type { DeviceOperation } from "./DeviceWorkspace"

const emptyDraft: DeviceDraft = {
  artifact_uuid: "",
  candidate_uuid: null,
  birth_revision: null,
  mappings: [],
}
// A device adapter's source goes by the manufacturer serial it decoded.
const sourceName = (c: { source_device_id: string; adapter?: { serial: string | null } | null }) =>
  c.adapter?.serial || c.source_device_id || "Gateway measurements"
const announced = (
  <abbr title="Sparkplug birth certificate revision" className="cursor-help">
    Announced revision
  </abbr>
)
function Step({ number, children }: { number: number; children: ReactNode }) {
  return (
    <>
      <span className="mr-2 font-normal text-muted-foreground">{number}</span>
      {children}
    </>
  )
}
/** Changes named on the bar before "and n more". */
const NAMED = 3
const stages = {
  draft: "Saving draft…",
  saving: "Saving…",
  checking: "Checking…",
  applying: "Applying…",
}

export function ConfigurationSection({
  org,
  device,
  editable,
  canActivate,
  run,
  busy,
}: {
  org: string
  device: DeviceDetail
  editable: boolean
  canActivate: boolean
  run: DeviceOperation
  busy: boolean
}) {
  const cache = useQueryClient()
  const [params] = useSearchParams()
  const [sourceSearch, setSourceSearch] = useState(""),
    [sourcePage, setSourcePage] = useState(1),
    [artifactPage, setArtifactPage] = useState(1),
    [profilePage, setProfilePage] = useState(1)
  const [draft, setDraft] = useState<DeviceDraft>(() => ({
    ...(device.draft ?? emptyDraft),
    ...(params.get("candidate")
      ? { candidate_uuid: params.get("candidate"), birth_revision: null }
      : {}),
  }))
  const [base, setBase] = useState(() =>
      JSON.stringify(device.draft ?? emptyDraft),
    ),
    [revision, setRevision] = useState(device.draft_revision)
  const [profileUuid, setProfileUuid] = useState(
      device.draft_artifact?.profile_uuid ?? "",
    ),
    [artifact, setArtifact] = useState<DeviceProfileArtifact | null>(
      device.draft_artifact,
    )
  const [profileSearch, setProfileSearch] = useState(""),
    [error, setError] = useState<unknown>(null),
    [loading, setLoading] = useState(false),
    [confirmApply, setConfirmApply] = useState(false),
    [stage, setStage] = useState<keyof typeof stages | null>(null),
    [problems, setProblems] = useState<DraftProblems | null>(null),
    [openReading, setOpenReading] = useState<string | null>(null),
    [choosing, setChoosing] = useState(false),
    [showHistory, setShowHistory] = useState(false),
    [showCheck, setShowCheck] = useState(false),
    [rollback, setRollback] = useState<string | null>(null),
    [replace, setReplace] = useState<{
      title: string
      action: string
      apply: () => void
    } | null>(null)
  const dirty = JSON.stringify(draft) !== base
  useUnsaved(dirty)
  const writable = editable && device.lifecycle !== "archived"
  // The last check against captured samples lives in the query cache, so it survives tab switches.
  const validationKey = ["device-validation", org, device.uuid]
  const validationQuery = useQuery({
    queryKey: validationKey,
    queryFn: () => api.validateDevice(org, device.uuid, revision),
    enabled: false,
    staleTime: Infinity,
    gcTime: 30 * 60_000,
  })
  const validation = validationQuery.data ?? null
  const profiles = useQuery({
    queryKey: ["device-profile-options", org, profileSearch, profilePage],
    queryFn: () =>
      api.deviceProfiles(org, {
        search: profileSearch,
        perPage: 25,
        page: profilePage,
      }),
  })
  const artifacts = useQuery({
    queryKey: ["device-artifact-options", org, profileUuid, artifactPage],
    queryFn: () => api.profileArtifacts(org, profileUuid, artifactPage),
    enabled: Boolean(profileUuid),
  })
  const candidates = useQuery({
    queryKey: ["discovery-options", org, sourceSearch, sourcePage],
    queryFn: () =>
      api.discoveryPage(org, {
        search: sourceSearch,
        page: sourcePage,
        per_page: 25,
      }),
    refetchInterval: 5000,
    refetchIntervalInBackground: false,
  })
  const selectedSource = useQuery({
    queryKey: ["discovery-candidate", org, draft.candidate_uuid],
    queryFn: () => api.discoveryCandidate(org, draft.candidate_uuid!),
    enabled: Boolean(draft.candidate_uuid),
    refetchInterval: 5000,
  })
  const suggestions = useQuery({
    queryKey: ["device-mapping-suggestions", org, device.uuid, artifact?.uuid],
    queryFn: () =>
      api.deviceMappingSuggestions(org, device.uuid, artifact!.uuid),
    enabled: Boolean(artifact && editable),
  })
  const sources: DeviceCandidate[] = [...(candidates.data?.data ?? [])]
  if (
    selectedSource.data &&
    !sources.some((c) => c.uuid === selectedSource.data!.uuid)
  )
    sources.unshift(selectedSource.data)
  if (
    device.candidate &&
    !sources.some((c) => c.uuid === device.candidate!.uuid)
  )
    sources.unshift(device.candidate)
  const candidate = sources.find((c) => c.uuid === draft.candidate_uuid)
  useEffect(() => {
    if (candidate && draft.birth_revision === null)
      setDraft((current) => ({
        ...current,
        birth_revision: candidate.birth_revision,
      }))
  }, [candidate?.uuid, candidate?.birth_revision, draft.birth_revision])
  const parameters =
    artifact?.definition.parameters.filter(
      (p) => p.reports_state && p.kind !== "derived",
    ) ?? []
  const mapped = useMemo(
    () => new Map(draft.mappings.map((m) => [m.parameter_uuid, m])),
    [draft.mappings],
  )
  const mappedCount = parameters.filter((p) => mapped.has(p.uuid)).length
  // An installed device's adapter announces only the readings its decoder has seen, so a
  // reading this source has never reported (a second probe that is not fitted) may stay
  // unmapped, as the API allows; it can be mapped once the source reports it.
  const installed = device.installations?.some((i) => !i.ended_at) ?? false
  const isRequired = (p: DeviceProfileParameter) =>
    mapped.has(p.uuid) ||
    !installed ||
    (candidate?.metrics ?? []).some((m) => m.name === p.key)
  const required = parameters.filter(isRequired).length
  const matches = useMemo(
    () => autoMatches(parameters, candidate?.metrics ?? []),
    // parameters is rebuilt from the artifact on every render, so key on the artifact.
    [artifact, candidate?.metrics],
  )
  const automatic = new Map(matches.map((m) => [m.parameter_uuid, m]))
  const everyMatched = parameters.length > 0 && matches.length === parameters.length
  // Fill an empty draft once per profile revision and source when every parameter has a match.
  const filled = useRef("")
  useEffect(() => {
    const key = `${artifact?.uuid}:${candidate?.uuid}`
    if (!writable || !everyMatched || filled.current === key) return
    filled.current = key
    setDraft((d) => (d.mappings.length ? d : { ...d, mappings: matches }))
  }, [writable, everyMatched, matches, artifact?.uuid, candidate?.uuid])
  // Readings not connected yet that have a metric of the same name.
  const matchable = parameters.filter((p) => !mapped.has(p.uuid) && automatic.has(p.uuid))
  function changeMapping(uuid: string, mapping: DeviceMapping | null) {
    if (problems?.rows[uuid]) {
      const rows = { ...problems.rows }
      delete rows[uuid]
      setProblems({ ...problems, rows })
    }
    setDraft((current) => {
      const at = current.mappings.findIndex((m) => m.parameter_uuid === uuid)
      if (!mapping) return { ...current, mappings: current.mappings.filter((m) => m.parameter_uuid !== uuid) }
      return {
        ...current,
        mappings: at < 0 ? [...current.mappings, mapping] : current.mappings.with(at, mapping),
      }
    })
  }
  /** Runs `apply` directly, or after a confirm when it would replace existing mappings. */
  function replacing(title: string, action: string, apply: () => void) {
    if (draft.mappings.length) setReplace({ title, action, apply })
    else apply()
  }
  function useSaved() {
    setDraft(device.draft ?? emptyDraft)
    setBase(JSON.stringify(device.draft ?? emptyDraft))
    setRevision(device.draft_revision)
    setArtifact(device.draft_artifact)
    setProfileUuid(device.draft_artifact?.profile_uuid ?? "")
    setError(null)
  }
  const profileOptions = (profiles.data?.data ?? [])
    .filter((p) => p.revision > 0)
    .map((p) => ({ value: p.uuid, label: p.name }))
  if (
    artifact &&
    !profileSearch &&
    !profileOptions.some((p) => p.value === artifact.profile_uuid)
  )
    profileOptions.unshift({
      value: artifact.profile_uuid,
      label: artifact.definition.profile.name,
    })
  const revisionOptions = (artifacts.data?.data ?? []).map((a) => ({
    value: a.uuid,
    label: `Revision ${a.revision} · ${formatTime(a.compiled_at)}`,
  }))
  if (artifact && !revisionOptions.some((a) => a.value === artifact.uuid))
    revisionOptions.unshift({
      value: artifact.uuid,
      label: `Revision ${artifact.revision} (selected)`,
    })

  const applied = device.configurations.find(
    (c) => c.uuid === device.applied_configuration_uuid,
  )
  const appliedRevision = configurationRevision(device, device.applied_configuration_uuid)
  const upToDate =
    !dirty &&
    device.deployment_status === "applied" &&
    sameConfiguration(draft, applied?.definition)
  const working = busy || loading || stage !== null
  const flagged = problems ? Object.keys(problems.rows).length : 0
  const blocked = Boolean(problems && (problems.general.length || flagged))
  const applyReason = !draft.artifact_uuid
    ? "Choose a profile revision first"
    : !draft.candidate_uuid
      ? "Choose a discovered source first"
      : revision !== device.draft_revision
        ? "Load the newer saved draft first"
        : candidate && draft.birth_revision !== candidate.birth_revision
          ? "Review the source's new metrics first"
          : mappedCount < required
            ? required === parameters.length
              ? `Connect all ${parameters.length} readings first`
              : `Connect the ${required} readings this source reports first`
            : !canActivate
              ? undefined
              : device.deployment_status === "pending"
                ? "Waiting for the runtime to confirm the last request"
                : upToDate
                  ? `Configuration ${appliedRevision} is applied`
                  : undefined
  const pending = device.deployment_status === "pending"
  // Set up once, the choices of the first two steps are a line; until then they are the page.
  const isSetUp = device.configurations.length > 0 && Boolean(draft.artifact_uuid && draft.candidate_uuid)
  const changes =
    applied && artifact && !pending && !upToDate
      ? configurationChanges(
          storedConfiguration(applied),
          {
            ...draft,
            profile: { uuid: artifact.profile_uuid, name: artifact.definition.profile.name, revision: artifact.revision },
            parameters: artifact.definition.parameters,
          },
        )
      : []
  const showProblems = (found: DraftProblems) => {
    setProblems(found)
    // The first row with a problem opens, so what to fix is on screen.
    setOpenReading(parameters.find((p) => found.rows[p.uuid])?.uuid ?? null)
  }
  /**
   * Saves the draft if it changed, checks it against the captured birth and applies it. Each call
   * passes the revision the previous one returned, so a concurrent edit fails with 409. Problems
   * stop the run before apply and show on their rows; the saved draft is kept either way.
   */
  async function apply() {
    setError(null)
    setProblems(null)
    const outcome: { checked?: DeviceValidation; problems?: DraftProblems; failure?: unknown } = {}
    try {
      const result = await run(async () => {
        let saved: DeviceDetail | null = null
        if (dirty) {
          setStage("saving")
          try {
            saved = await api.saveDeviceConfiguration(org, device.uuid, {
              ...draft,
              draft_revision: revision,
            })
          } catch (reason) {
            outcome.problems = draftProblems(reason, draft.mappings) ?? undefined
            if (outcome.problems) return null
            throw reason
          }
        }
        const at = saved?.draft_revision ?? revision
        try {
          setStage("checking")
          outcome.checked = await api.validateDevice(org, device.uuid, at)
          if (!outcome.checked.preview.valid) {
            outcome.problems = {
              rows: {},
              general: ["The captured samples do not fit this configuration."],
            }
            return saved
          }
          if (!canActivate) return saved
          setStage("applying")
          return await api.deviceAction(org, device.uuid, "activate", at)
        } catch (reason) {
          outcome.problems =
            draftProblems(reason, saved?.draft?.mappings ?? draft.mappings) ?? undefined
          if (!outcome.problems) {
            if (!saved) throw reason
            outcome.failure = reason
          }
          return saved
        }
      })
      if (result) {
        setDraft(result.draft ?? emptyDraft)
        setBase(JSON.stringify(result.draft ?? emptyDraft))
        setRevision(result.draft_revision)
      }
    } catch (reason) {
      setError(reason)
    } finally {
      setStage(null)
      if (outcome.checked) cache.setQueryData(validationKey, outcome.checked)
      if (outcome.problems) showProblems(outcome.problems)
      else if (!outcome.failure) {
        setOpenReading(null)
        setChoosing(false)
      }
      if (outcome.failure) setError(outcome.failure)
    }
  }
  async function saveDraft() {
    setError(null)
    setProblems(null)
    setStage("draft")
    let found: DraftProblems | null = null as DraftProblems | null
    try {
      const result = await run(async () => {
        try {
          return await api.saveDeviceConfiguration(org, device.uuid, {
            ...draft,
            draft_revision: revision,
          })
        } catch (reason) {
          found = draftProblems(reason, draft.mappings)
          if (found) return null
          throw reason
        }
      })
      if (result) {
        setDraft(result.draft ?? emptyDraft)
        setBase(JSON.stringify(result.draft ?? emptyDraft))
        setRevision(result.draft_revision)
      }
    } catch (reason) {
      setError(reason)
    } finally {
      setStage(null)
      if (found) showProblems(found)
    }
  }

  return (
    <>
      <div className="flex min-w-0 flex-col gap-(--panel-gap)">
        <RequestError
          error={error ?? profiles.error ?? artifacts.error ?? candidates.error}
        />
        {!writable && (
          <p className="text-sm text-muted-foreground">
            {device.lifecycle === "archived"
              ? "Archived devices are read-only."
              : "View only. Your role cannot change the configuration."}
          </p>
        )}
        {device.draft_revision !== revision && (
          <Alert>
            <AlertTitle>The device has a newer saved revision</AlertTitle>
            <AlertDescription>
              Your local configuration is kept. Review the saved revision before
              retrying.
              <Button variant="outline" size="sm" onClick={useSaved}>
                Load saved configuration
              </Button>
            </AlertDescription>
          </Alert>
        )}
        {isSetUp && !choosing ? (
          <Panel>
            <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 px-4 py-3">
              <div className="flex min-w-0 flex-col gap-1">
                <PanelTitle>
                  {artifact ? (
                    <Link className="hover:underline underline-offset-4" to={profilePath(org, artifact.profile_uuid)}>
                      {artifact.definition.profile.name}
                    </Link>
                  ) : (
                    "Profile"
                  )}
                  {artifact && <span className="font-normal text-muted-foreground"> · revision {artifact.revision}</span>}
                </PanelTitle>
                <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
                  <span className="min-w-0 wrap-anywhere">
                    {candidate ? (
                      <>
                        Fed by <span className="font-mono text-foreground">{sourceName(candidate)}</span> · {via(org, candidate.gateway).label}
                      </>
                    ) : selectedSource.isError ? (
                      "Its source could not be loaded"
                    ) : (
                      "Loading its source…"
                    )}
                  </span>
                  {pending ? (
                    <StatusMark tone="warning">Waiting for the runtime</StatusMark>
                  ) : device.deployment_status === "failed" ? (
                    <StatusMark tone="critical">Last request failed</StatusMark>
                  ) : (
                    applied && (
                      <span className="flex flex-wrap items-center gap-x-1.5">
                        <StatusMark tone="good">Configuration {applied.revision} applied</StatusMark>
                        <span>
                          · made <RelativeTime at={applied.created_at} />
                        </span>
                      </span>
                    )
                  )}
                </p>
              </div>
              <div className="flex flex-wrap gap-2">
                <Button variant="outline" size="sm" onClick={() => setShowHistory(true)}>
                  History
                </Button>
                {writable && (
                  <Button variant="outline" size="sm" disabled={busy} onClick={() => setChoosing(true)}>
                    Change profile or source
                  </Button>
                )}
              </div>
            </div>
          </Panel>
        ) : (
        <Section
          title={isSetUp ? "Profile and source" : <Step number={1}>Profile and source</Step>}
          actions={
            device.configurations.length > 0 && (
              <>
                <Button variant="outline" size="sm" onClick={() => setShowHistory(true)}>
                  History
                </Button>
                {isSetUp && (
                  <Button variant="outline" size="sm" onClick={() => setChoosing(false)}>
                    Done
                  </Button>
                )}
              </>
            )
          }
        >
          <FieldGroup className="grid gap-4 md:grid-cols-3">
            <div className="flex min-w-0 flex-col gap-1">
              <SearchableSelect
                search={profileSearch}
                onSearchChange={(value) => {
                  setProfileSearch(value)
                  setProfilePage(1)
                }}
                loading={profiles.isLoading}
                selectedLabel={
                  artifact?.profile_uuid === profileUuid
                    ? artifact.definition.profile.name
                    : undefined
                }
                page={profilePage}
                hasNextPage={Boolean(
                  profiles.data && profilePage < profiles.data.meta.last_page,
                )}
                onPageChange={setProfilePage}
                label="Device profile"
                value={profileUuid}
                disabled={!writable || busy}
                onChange={(v) =>
                  replacing(
                    "Change the profile and disconnect its readings?",
                    "Change profile",
                    () => {
                      setProfileUuid(v)
                      setArtifactPage(1)
                      setArtifact(null)
                      setDraft((d) => ({ ...d, artifact_uuid: "", mappings: [] }))
                    },
                  )
                }
                options={[
                  { value: "", label: "Choose a published profile" },
                  ...profileOptions,
                ]}
              />
              {artifact && (
                <p className="text-sm text-muted-foreground">
                  <Link
                    className="text-primary underline underline-offset-4"
                    to={profilePath(org, artifact.profile_uuid)}
                  >
                    Open profile
                  </Link>{" "}
                  · {parameters.length} parameters
                </p>
              )}
            </div>
            <div className="flex min-w-0 flex-col gap-1">
              <Choice
                label="Published revision"
                value={draft.artifact_uuid}
                disabled={!writable || busy || loading || !profileUuid}
                help="Publishing a newer revision never changes this device."
                onChange={async (uuid) => {
                  const summary = artifacts.data?.data.find(
                    (a) => a.uuid === uuid,
                  )
                  if (!summary) return
                  setLoading(true)
                  setError(null)
                  try {
                    const result = await api.profileArtifact(
                      org,
                      profileUuid,
                      summary.revision,
                    )
                    setArtifact(result)
                    setDraft((d) => ({
                      ...d,
                      artifact_uuid: uuid,
                      mappings: d.mappings.filter((m) =>
                        result.definition.parameters.some(
                          (p) => p.uuid === m.parameter_uuid,
                        ),
                      ),
                    }))
                  } catch (reason) {
                    setError(reason)
                  } finally {
                    setLoading(false)
                  }
                }}
                options={[
                  { value: "", label: "Choose a revision" },
                  ...revisionOptions,
                ]}
              />
              <DevicePages
                meta={artifacts.data?.meta}
                onPage={setArtifactPage}
                label="Published revisions"
              />
            </div>
            <div className="flex min-w-0 flex-col gap-1">
              <SearchableSelect
                search={sourceSearch}
                onSearchChange={(value) => {
                  setSourceSearch(value)
                  setSourcePage(1)
                }}
                loading={candidates.isLoading}
                selectedLabel={
                  candidate
                    ? sourceName(candidate) +
                      " · " +
                      via(org, candidate.gateway).label
                    : undefined
                }
                page={sourcePage}
                hasNextPage={Boolean(
                  candidates.data && sourcePage < candidates.data.meta.last_page,
                )}
                onPageChange={setSourcePage}
                label="Discovered source"
                value={draft.candidate_uuid ?? ""}
                disabled={!writable || busy}
                onChange={(uuid) => {
                  const next = sources.find((c) => c.uuid === uuid)
                  setDraft((d) => ({
                    ...d,
                    candidate_uuid: uuid || null,
                    birth_revision: next?.birth_revision ?? null,
                  }))
                }}
                options={[
                  { value: "", label: "Not connected yet" },
                  ...(candidates.data?.data ?? [])
                    // Adapter sources are activated through their adapter, never mapped here.
                    .filter(
                      (c) =>
                        c.status !== "rejected" &&
                        !c.in_use_in &&
                        (!c.assigned_device_uuid ||
                          c.assigned_device_uuid === device.uuid) &&
                        (!c.adapter || c.uuid === draft.candidate_uuid),
                    )
                    .map((c) => ({
                      value: c.uuid,
                      label: `${sourceName(c)} · ${via(org, c.gateway).label}`,
                    })),
                ]}
              />
              {candidate && (
                <p className="text-sm text-muted-foreground">
                  {announced} {candidate.birth_revision} ·{" "}
                  {metricCount(candidate.metrics.length)} ·{" "}
                  {candidate.gateway && (
                    <Link
                      className="text-primary underline underline-offset-4"
                      to={discoveryPath(org, candidate.gateway.uuid)}
                    >
                      View in discovery
                    </Link>
                  )}
                </p>
              )}
            </div>
          </FieldGroup>
        </Section>
        )}
        {candidate && draft.birth_revision !== candidate.birth_revision && (
          <Alert>
            <AlertTitle>The source announced new metrics</AlertTitle>
            <AlertDescription>
              It now reports revision {candidate.birth_revision}. Check its
              metric names and types.
              <Button
                variant="outline"
                size="sm"
                disabled={!writable}
                onClick={() =>
                  setDraft((d) => ({
                    ...d,
                    birth_revision: candidate.birth_revision,
                  }))
                }
              >
                Use revision {candidate.birth_revision}
              </Button>
            </AlertDescription>
          </Alert>
        )}
        {blocked && problems && (
          <Alert variant="destructive">
            <CircleAlertIcon />
            <AlertTitle>
              {canActivate ? "Not applied. Fix these first" : "Fix these before applying"}
            </AlertTitle>
            <AlertDescription>
              <ul className="list-disc pl-4">
                {problems.general.map((message) => (
                  <li key={message}>{message}</li>
                ))}
                {flagged > 0 && (
                  <li>
                    {flagged === 1 ? "1 reading needs attention." : `${flagged} readings need attention.`}{" "}
                    {flagged === 1 ? "It is" : "They are"} at the top of the list.
                  </li>
                )}
              </ul>
            </AlertDescription>
          </Alert>
        )}
        {!artifact ? (
          !isSetUp && (
            <Section title={<Step number={2}>Readings</Step>}>
              <p className="text-sm text-muted-foreground">
                Choose a profile revision to see its readings and what feeds them.
              </p>
            </Section>
          )
        ) : (
          <ConfigurationReadings
            parameters={parameters}
            mapped={mapped}
            matches={automatic}
            candidate={candidate}
            required={isRequired}
            problems={problems?.rows ?? {}}
            open={openReading}
            onOpen={setOpenReading}
            writable={writable}
            busy={working}
            onChange={changeMapping}
            step={!isSetUp && <Step number={2}>{null}</Step>}
            actions={
              writable && (
                <>
                  {matchable.length > 0 && (
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={working}
                      onClick={() =>
                        setDraft((d) => ({
                          ...d,
                          mappings: [...d.mappings, ...matchable.map((p) => automatic.get(p.uuid)!)],
                        }))
                      }
                    >
                      Match by name
                    </Button>
                  )}
                  {suggestions.data && suggestions.data.length > 0 && (
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button variant="outline" size="sm" disabled={working}>
                          Copy from a binding
                          <ChevronDownIcon data-icon="inline-end" />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        {suggestions.data.map((s) => (
                          <DropdownMenuItem
                            key={s.binding_uuid}
                            onSelect={() =>
                              replacing(
                                `Replace how the readings are connected with ${s.name}?`,
                                "Replace",
                                () => setDraft((d) => ({ ...d, mappings: s.mappings })),
                              )
                            }
                          >
                            {s.name}
                          </DropdownMenuItem>
                        ))}
                      </DropdownMenuContent>
                    </DropdownMenu>
                  )}
                </>
              )
            }
          />
        )}
        {validation && (
          <Section
            title="Last check"
            meta={
              <>
                <RelativeTime at={new Date(validationQuery.dataUpdatedAt).toISOString()} />
                {dirty && " · Apply checks your changes"}
              </>
            }
            actions={
              <Button
                variant="outline"
                size="sm"
                aria-expanded={showCheck || !validation.preview.valid}
                onClick={() => setShowCheck(!showCheck)}
              >
                {showCheck ? "Hide the values" : "Show the values"}
              </Button>
            }
          >
            <div className="flex flex-col gap-3">
              <p className="flex flex-wrap items-center gap-x-2 text-body">
                <StatusMark tone={validation.preview.valid ? "good" : "warning"}>
                  Draft {validation.draft_revision}{" "}
                  {validation.preview.valid ? "checked" : "has problems"}
                </StatusMark>
                <span className="text-muted-foreground">against samples, not live readings</span>
              </p>
              {(showCheck || !validation.preview.valid) && <MeasurementTable readings={validation.preview.readings} />}
            </div>
          </Section>
        )}
        {writable && !(upToDate && !stage && !blocked) && (
          <div
            ref={keepToastsAbove}
            data-sticky-bar=""
            className="sticky bottom-0 z-10 flex w-full flex-wrap items-center justify-between gap-3 rounded-t-panel border bg-card px-4 py-3"
          >
            <div className="min-w-0 flex-1 basis-72">
            {changes.length > 0 && (
              <>
                <p className="text-heading">
                  {changes.length === 1 ? "1 change not applied" : `${changes.length} changes not applied`}
                </p>
                <ul aria-label="Changes not applied" className="text-sm text-muted-foreground">
                  {changes.slice(0, NAMED).map((change) => (
                    <li key={change} className="wrap-anywhere">
                      {change}
                    </li>
                  ))}
                  {changes.length > NAMED && <li>and {changes.length - NAMED} more</li>}
                </ul>
              </>
            )}
            <span className="text-meta text-muted-foreground" role="status">
              {stage
                ? stages[stage]
                : [
                    dirty && "Unsaved changes",
                    blocked ? "Not applied: fix the problems above" : applyReason,
                    !canActivate && "Your role can check but not apply configurations",
                  ]
                    .filter(Boolean)
                    .join(" · ") ||
                  (device.deployment_status === "failed"
                    ? "The last request failed. Apply to try again"
                    : "Saved draft, not applied yet")}
            </span>
            </div>
            <div className="flex flex-wrap gap-2">
              {dirty && (
                <Button variant="ghost" disabled={working} onClick={useSaved}>
                  Discard
                </Button>
              )}
              {(dirty || stage === "draft") && (
              <Button
                variant="outline"
                disabled={!dirty || working || !draft.artifact_uuid}
                onClick={saveDraft}
              >
                {stage === "draft" && (
                  <Loader2Icon data-icon="inline-start" className="animate-spin" aria-hidden="true" />
                )}
                Save draft
              </Button>
              )}
              <Button
                disabled={working || Boolean(applyReason)}
                onClick={() =>
                  canActivate &&
                  (device.applied_configuration_uuid || device.desired_configuration_uuid)
                    ? setConfirmApply(true)
                    : void apply()
                }
              >
                {stage && stage !== "draft" && (
                  <Loader2Icon data-icon="inline-start" className="animate-spin" aria-hidden="true" />
                )}
                {stage && stage !== "draft"
                  ? stages[stage]
                  : canActivate
                    ? "Apply"
                    : "Save and check"}
              </Button>
            </div>
          </div>
        )}
      </div>
      <ConfigurationHistory
        device={device}
        open={showHistory}
        onClose={() => setShowHistory(false)}
        onRollback={
          canActivate
            ? (uuid) => {
                setShowHistory(false)
                setRollback(uuid)
              }
            : undefined
        }
        blocked={
          device.lifecycle === "archived"
            ? "An archived device cannot be rolled back."
            : dirty
              ? "Save or discard your changes to roll back."
              : pending || busy
                ? "Wait for the last request to finish to roll back."
                : undefined
        }
      />
      <Confirm
        open={Boolean(replace)}
        title={replace?.title ?? ""}
        description={`How ${draft.mappings.length === 1 ? "1 reading is" : `${draft.mappings.length} readings are`} connected in this draft will be replaced. Nothing is saved until you save or apply.`}
        action={replace?.action ?? "Replace"}
        onClose={() => setReplace(null)}
        onConfirm={() => replace?.apply()}
      />
      <Confirm
        open={confirmApply}
        title="Apply these changes?"
        description={`Apply ${artifact?.definition.profile.name ?? "the selected profile"}, revision ${artifact?.revision}, to ${device.name}. The draft is saved and checked against captured samples first; the current configuration stays in use until the runtime accepts the new one.`}
        action="Apply"
        destructive={false}
        onClose={() => setConfirmApply(false)}
        onConfirm={apply}
      />
      <Confirm
        open={Boolean(rollback)}
        title="Restore a historical configuration?"
        description="A new configuration will connect the readings and use the profile revision as they were then, after checking them against the current source."
        action="Request rollback"
        destructive={false}
        onClose={() => setRollback(null)}
        onConfirm={async () => {
          if (rollback) {
            const result = await run(() =>
              api.deviceAction(
                org,
                device.uuid,
                "activate",
                device.draft_revision,
                rollback,
              ),
            )
            setRevision(result.draft_revision)
          }
        }}
      />
    </>
  )
}
