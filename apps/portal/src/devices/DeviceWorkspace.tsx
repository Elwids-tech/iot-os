import { statusOf } from "@iot-os/ui/lib/status"
import { Status } from "@iot-os/ui/components/status-mark"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { lazy, Suspense, useCallback, useEffect, useRef, useState } from "react"
import { Link, useNavigate, useParams } from "react-router-dom"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { configurationProfile, type DeviceDetail } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { CopyButton } from "@iot-os/ui/components/copy-text"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@iot-os/ui/components/dropdown-menu"
import { PageHeader } from "@iot-os/ui/components/page-header"
import { EntityPage } from "@iot-os/ui/templates/entity-page"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import {
  Tabs,
  TabsList,
  TabsTrigger,
  TabsContent,
} from "@iot-os/ui/components/tabs"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import {
  Alert,
  AlertTitle,
  AlertDescription,
} from "@iot-os/ui/components/alert"
import { CpuIcon, EllipsisIcon, MoveRightIcon, PlusIcon } from "lucide-react"
import { usePageContext } from "../assistant/pageContext"
import { api } from "../lib/api"
import { RequestError, Confirm } from "../components/forms"
import {
  configurationRevision,
  devicePath,
  Section,
  useDeviceOrganization,
} from "./shared"
import { useDeviceLifecycle } from "./DeviceLifecycleAction"
import { deviceConnection, recentDataMs } from "./model"
import { lifecycleStorageKey, newerDevice, reconcileDevice } from "./lifecycle"
import { ConfigurationSection } from "./ConfigurationSection"
import { MeasurementsSection } from "./MeasurementsSection"
import { CommandsSection } from "./CommandsSection"
import { MuteDialog } from "../connectivity/Mutes"
import { ConnectivitySection, DeviceMuteNotice, OfflineNotice } from "./ConnectivitySection"
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile"
import { DeviceFacts } from "./DeviceFacts"
import { DeviceOverview } from "./DeviceOverview"
import { AddToDashboard, EditDetails, FirmwareKitDialog, downloadDeviceSettings } from "./DeviceActions"
import { toast } from "sonner"
import { DeviceControls } from "../controls/DeviceControls"
import { DeviceConnectivity } from "./DeviceOnboarding"
import { MoveDialog, useCanMove } from "./moves/MoveDialog"

const HistorySection = lazy(() => import("./HistorySection"))
/** Five tabs. Data answers "what did it report", Control "what did we tell it". */
const sections = {
  overview: "Overview",
  data: "Data",
  control: "Control",
  configuration: "Configuration",
  connectivity: "Connectivity",
} as const
/** Older links keep working: they open the tab that now holds their content. */
const aliases: Record<string, keyof typeof sections> = {
  measurements: "data",
  history: "data",
  controls: "control",
  commands: "control",
}
export const deviceTab = (section: string): keyof typeof sections =>
  aliases[section] ?? (section in sections ? (section as keyof typeof sections) : "overview")
export type DeviceOperation = <T>(operation: () => Promise<T>) => Promise<T>
export function DeviceWorkspace() {
  const { org, capabilities } = useDeviceOrganization(),
    { deviceUuid = "", section = "overview" } = useParams(),
    navigate = useNavigate()
  const cache = useQueryClient(),
    lock = useRef(false)
  const [busy, setBusy] = useState(false),
    [error, setError] = useState<unknown>(null),
    [unconfirmed, setUnconfirmed] = useState(() =>
      Boolean(sessionStorage.getItem(lifecycleStorageKey(org, deviceUuid))),
    )
  const key = ["device", org, deviceUuid]
  const query = useQuery({
    queryKey: key,
    queryFn: async () => {
      const incoming = await api.device(org, deviceUuid)
      return newerDevice(cache.getQueryData<DeviceDetail>(key), incoming)
    },
    refetchInterval: (query) =>
      unconfirmed || query.state.data?.deployment_status === "pending"
        ? 1000
        : 5000,
    refetchOnWindowFocus: "always",
    refetchOnReconnect: "always",
    refetchIntervalInBackground: false,
  })
  const pendingRequest = (() => {
    try {
      return JSON.parse(
        sessionStorage.getItem(lifecycleStorageKey(org, deviceUuid)) ?? "null",
      ) as { operation_uuid: string } | null
    } catch {
      return null
    }
  })()
  const recovery = useQuery({
    queryKey: [
      "device-operation",
      org,
      deviceUuid,
      pendingRequest?.operation_uuid,
    ],
    enabled: Boolean(pendingRequest),
    queryFn: () =>
      api.deviceOperation(org, deviceUuid, pendingRequest!.operation_uuid),
    retry: false,
    refetchInterval: 1000,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: "always",
    refetchOnReconnect: "always",
  })
  useEffect(() => {
    if (!recovery.data) return
    reconcileDevice(cache, org, recovery.data.data)
    if (recovery.data.operation.status !== "pending") {
      sessionStorage.removeItem(lifecycleStorageKey(org, deviceUuid))
      setUnconfirmed(false)
    }
  }, [recovery.data, cache, org, deviceUuid])
  const lastState = useRef("")
  useEffect(() => {
    if (!query.data) return
    const stamp =
      query.data.deployment_generation + ":" + query.data.state_revision
    if (stamp !== lastState.current) {
      lastState.current = stamp
      reconcileDevice(cache, org, query.data)
    }
  }, [query.data, cache, org])
  const run: DeviceOperation = useCallback(
    async (operation) => {
      if (lock.current || unconfirmed)
        throw new Error("Wait for the current request to be confirmed.")
      lock.current = true
      setBusy(true)
      setError(null)
      await cache.cancelQueries({ queryKey: ["device", org, deviceUuid] })
      try {
        const result = await operation()
        if (
          result &&
          typeof result === "object" &&
          "draft_revision" in result &&
          "uuid" in result
        ) {
          reconcileDevice(cache, org, result as unknown as DeviceDetail)
        }
        void cache.invalidateQueries({ queryKey: ["device", org, deviceUuid] })
        return result
      } catch (reason) {
        setError(reason)
        throw reason
      } finally {
        lock.current = false
        setBusy(false)
      }
    },
    [org, deviceUuid, cache, unconfirmed],
  )
  usePageContext(query.data ? { item: { kind: "device", uuid: query.data.uuid, name: query.data.name } } : null)
  const back = { to: devicePath(org), label: "Devices" }
  if (query.isPending)
    return (
      <>
        <PageHeader title="Device" back={back} />
        <div className="p-4 md:p-(--page-gutter)">
          <Skeleton className="h-80 w-full" />
        </div>
      </>
    )
  if (!query.data)
    return (
      <>
        <PageHeader title="Device" back={back} />
        <div className="flex flex-col items-start gap-3 p-4 md:p-(--page-gutter)">
          <RequestError error={query.error} />
          <div className="flex gap-2">
            <Button variant="outline" onClick={() => void query.refetch()}>
              Try again
            </Button>
            <Button asChild variant="ghost">
              <Link to={back.to}>Back to devices</Link>
            </Button>
          </div>
        </div>
      </>
    )
  return (
    <Workspace
      org={org}
      device={query.data}
      section={deviceTab(section)}
      anchor={section}
      onSection={(value) => navigate(devicePath(org, deviceUuid) + "/" + value)}
      capabilities={capabilities}
      run={run}
      busy={busy}
      unconfirmed={unconfirmed}
      onUnconfirmed={setUnconfirmed}
      error={error ?? query.error}
    />
  )
}

function Workspace({
  org,
  device,
  section,
  anchor,
  onSection,
  capabilities,
  run,
  busy,
  unconfirmed,
  onUnconfirmed,
  error,
}: {
  org: string
  device: DeviceDetail
  section: string
  /** The section named in the URL; older links scroll to their part of a merged tab. */
  anchor: string
  onSection: (value: string) => void
  capabilities: ReturnType<typeof useDeviceOrganization>["capabilities"]
  run: DeviceOperation
  busy: boolean
  unconfirmed: boolean
  onUnconfirmed: (value: boolean) => void
  error: unknown
}) {
  const locked = busy || unconfirmed || device.deployment_status === "pending"
  const lifecycle = useDeviceLifecycle({
    org,
    device,
    disabled: locked,
    onUnconfirmed,
  })
  const [dialog, setDialog] = useState<"details" | "dashboard" | "archive" | "firmware" | "move" | "mute" | null>(
    null,
  )
  const organization = useDeviceOrganization().query.data
  // Firmware settings and kits are for devices that connect directly, and carry credentials (spec 027).
  const onboarding = useQuery({
    queryKey: ["device-onboarding", org, device.uuid],
    queryFn: () => api.deviceOnboarding(org, device.uuid),
    enabled: capabilities.connections && device.lifecycle !== "archived",
  })
  const firmware = capabilities.connections && device.lifecycle !== "archived" && onboarding.data?.mode === "direct"
  const [settingsBusy, setSettingsBusy] = useState(false)
  const [dashboardParameters, setDashboardParameters] = useState<string[]>([])
  const phone = useIsMobile()
  const archived = device.lifecycle === "archived"
  // Moving to another organization of the billing account (spec 031).
  const canMove = useCanMove(org, capabilities.move && !archived)
  const addParameter =
    capabilities.manage && !archived
      ? (parameter: string) => {
          setDashboardParameters([parameter])
          setDialog("dashboard")
        }
      : undefined
  const archiveReason = locked
    ? "Wait for the current request to finish."
    : device.applied_configuration_uuid || device.desired_configuration_uuid
      ? "Deactivate the device and wait for the runtime to confirm first."
      : undefined
  const menu = [
    canMove,
    capabilities.manage && !archived,
    capabilities.activate && lifecycle.action,
    firmware,
  ].some(Boolean)
  // /history and /commands open the merged tab and bring their panel into view.
  useEffect(() => {
    if (anchor !== "history" && anchor !== "commands") return
    const frame = requestAnimationFrame(() =>
      document.getElementById("device-" + anchor)?.scrollIntoView({ block: "start" }),
    )
    return () => cancelAnimationFrame(frame)
  }, [anchor])
  return (
    <Tabs value={section} onValueChange={onSection} className="gap-0">
      <EntityPage
        title={device.name}
        icon={<CpuIcon />}
        code={
          phone ? (
            <span className="flex items-center gap-1">
              <span className="min-w-0 break-all">{device.code}</span>
              <CopyButton value={device.code} label="device code" onCopied={() => toast.success("Device code copied")} className="shrink-0" />
            </span>
          ) : (
            device.code
          )
        }
        back={{ to: devicePath(org), label: "Devices" }}
        actions={
          <>
            {capabilities.manage && !archived && (
              <Button variant="outline" size="sm" onClick={() => { setDashboardParameters([]); setDialog("dashboard") }}>
                <PlusIcon data-icon="inline-start" />
                <span className="max-sm:sr-only">Add to dashboard</span>
              </Button>
            )}
            {menu && (
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="outline" size="icon-sm" aria-label="Device actions">
                    <EllipsisIcon />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="w-64">
                  {capabilities.manage && !archived && (
                    <DropdownMenuItem onSelect={() => setDialog("details")}>
                      Edit details
                    </DropdownMenuItem>
                  )}
                  {capabilities.manage && device.lifecycle === "active" && (
                    <DropdownMenuItem onSelect={() => setDialog("mute")}>Mute offline alerts…</DropdownMenuItem>
                  )}
                  {firmware && (
                    <>
                      <DropdownMenuLabel>Firmware</DropdownMenuLabel>
                      <DropdownMenuItem
                        disabled={settingsBusy}
                        onSelect={() => {
                          setSettingsBusy(true)
                          void downloadDeviceSettings(org, device)
                            .catch((reason: unknown) => toast.error(reason instanceof Error ? reason.message : "The settings could not be downloaded."))
                            .finally(() => setSettingsBusy(false))
                        }}
                      >
                        Download settings
                      </DropdownMenuItem>
                      <DropdownMenuItem onSelect={() => setDialog("firmware")}>Download firmware kit…</DropdownMenuItem>
                      <DropdownMenuSeparator />
                    </>
                  )}
                  {capabilities.activate && lifecycle.action && (
                    <MenuAction
                      label={lifecycle.action.label}
                      reason={lifecycle.action.reason}
                      destructive={lifecycle.action.destructive}
                      onSelect={lifecycle.action.open}
                    />
                  )}
                  {canMove && (
                    <>
                      <DropdownMenuSeparator />
                      <MenuAction
                        label="Move to organization…"
                        reason={locked ? "Wait for the current request to finish." : undefined}
                        onSelect={() => setDialog("move")}
                      />
                    </>
                  )}
                  {capabilities.manage && !archived && (
                    <>
                      <DropdownMenuSeparator />
                      <MenuAction
                        label="Archive device"
                        reason={archiveReason}
                        destructive
                        onSelect={() => setDialog("archive")}
                      />
                    </>
                  )}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
          </>
        }
        status={
          <>
            <StateLine device={device} />
            {/* Phones show them on the Overview, after the readings. */}
            {!phone && <DeviceFacts org={org} device={device} />}
          </>
        }
        tabs={
          <TabsList variant="boxed">
            {Object.entries(sections).map(([value, label]) => (
              <TabsTrigger key={value} value={value} className="flex-none">
                {label}
              </TabsTrigger>
            ))}
          </TabsList>
        }
        notices={
          <>
            <RequestError error={error} />
            {device.link && <MovedNotice org={org} device={device.uuid} link={device.link} canStop={capabilities.move} />}
            {device.offline_alert && (
              <OfflineNotice org={org} device={device} alert={device.offline_alert} explained={section === "connectivity"} />
            )}
            {device.diagnostic && !(device.offline_alert && device.diagnostic.startsWith("Offline")) && (
              <Alert>
                <AlertTitle>Device needs attention</AlertTitle>
                <AlertDescription>{device.diagnostic}</AlertDescription>
              </Alert>
            )}
            {device.lifecycle === "active" && <DeviceMuteNotice org={org} device={device} canManage={capabilities.manage} />}
            {lifecycle.status}
          </>
        }
      >
        <TabsContent value="overview">
          <DeviceOverview org={org} device={device} editable={capabilities.manage} onAddToDashboard={addParameter} />
        </TabsContent>
        <TabsContent value="data" className="flex flex-col gap-(--panel-gap)">
          <MeasurementsSection org={org} device={device} onAddToDashboard={addParameter} />
          <div id="device-history" className="scroll-mt-4">
            <Suspense fallback={<Skeleton className="h-80 w-full" />}>
              <HistorySection org={org} device={device} />
            </Suspense>
          </div>
        </TabsContent>
        <TabsContent value="control" className="flex flex-col gap-(--panel-gap)">
          <Section title="Controls">
            <DeviceControls
              org={org}
              deviceUuid={device.uuid}
              allowed={capabilities.command && !unconfirmed && !busy}
            />
          </Section>
          <div id="device-commands" className="scroll-mt-4">
            <CommandsSection
              org={org}
              device={device}
              allowed={capabilities.command && !unconfirmed}
              run={run}
              busy={locked}
            />
          </div>
        </TabsContent>
        <TabsContent value="configuration">
          <ConfigurationSection
            org={org}
            device={device}
            editable={capabilities.manage}
            canActivate={capabilities.activate}
            run={run}
            busy={locked}
          />
        </TabsContent>
        <TabsContent value="connectivity" className="flex flex-col gap-(--panel-gap)">
          {device.lifecycle === "active" && (
            <div className="max-w-3xl">
              <ConnectivitySection org={org} device={device} canManage={capabilities.manage} />
            </div>
          )}
          <DeviceConnectivity org={org} deviceUuid={device.uuid} />
        </TabsContent>
      </EntityPage>
      {lifecycle.dialog}
      {dialog === "mute" && (
        <MuteDialog org={org} target={{ type: "device", uuid: device.uuid, name: device.name }} onClose={() => setDialog(null)} />
      )}
      {dialog === "details" && (
        <EditDetails
          org={org}
          device={device}
          run={run}
          busy={locked}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog === "move" && (
        <MoveDialog
          org={org}
          organizationName={organization?.name ?? "this organization"}
          devices={[device]}
          origin="device"
          onClose={() => setDialog(null)}
        />
      )}
      {dialog === "firmware" && <FirmwareKitDialog org={org} device={device} onClose={() => setDialog(null)} />}
      {dialog === "dashboard" && (
        <AddToDashboard org={org} device={device} initialParameters={dashboardParameters} onClose={() => setDialog(null)} />
      )}
      <Confirm
        open={dialog === "archive"}
        title="Archive this device?"
        description="The record becomes read-only. Configuration and command history remain available."
        action="Archive device"
        onClose={() => setDialog(null)}
        onConfirm={async () => {
          await run(() =>
            api.deviceAction(org, device.uuid, "archive", device.draft_revision),
          )
        }}
      />
    </Tabs>
  )
}

/**
 * Where the device moved to, or came from, and when (spec 031), and whether the readings
 * from before the move are shared with the organization it moved to. On the archived
 * device, a member who can move devices stops sharing them.
 */
function MovedNotice({
  org,
  device,
  link,
  canStop,
}: {
  org: string
  device: string
  link: NonNullable<DeviceDetail["link"]>
  canStop: boolean
}) {
  const cache = useQueryClient()
  const [confirming, setConfirming] = useState(false)
  const away = link.direction === "moved_to"
  const other = link.organization_name ?? "another organization"
  const history = link.history ?? { included: false, stopped_at: null, stopped_reason: null }
  const shared = history.included && !history.stopped_at
  const stopped = history.included && history.stopped_at
  return (
    <Alert>
      <MoveRightIcon />
      <AlertTitle>{away ? `Moved to ${other}` : `Moved from ${other}`}</AlertTitle>
      <AlertDescription>
        <p>
          {away
            ? `It continues in ${other}. This archived record keeps its readings up to the move`
            : shared
              ? `It continues the device archived in ${other}. Its history includes that device’s readings from before the move, marked as recorded in ${other}`
              : `It continues the device archived in ${other}, which keeps the readings from before the move`}
          {" "}(<RelativeTime at={link.cutover_at} />).
        </p>
        {away && shared && <p>{other} can read these readings in the new device’s history.</p>}
        {stopped && (
          <p>
            {history.stopped_reason === "left_account"
              ? `The readings from before the move stopped being shared when ${away ? other : "an organization"} left the billing account`
              : away
                ? `Sharing the readings from before the move with ${other} stopped`
                : `${other} stopped sharing the readings from before the move`}{" "}
            (<RelativeTime at={history.stopped_at!} />).
          </p>
        )}
        {away && shared && canStop && (
          <div>
            <Button variant="outline" size="sm" onClick={() => setConfirming(true)}>
              Stop sharing history
            </Button>
          </div>
        )}
      </AlertDescription>
      <Confirm
        open={confirming}
        title="Stop sharing history?"
        description={`${other} will no longer see this device’s readings from before the move. They stay here. Sharing can’t be turned back on.`}
        action="Stop sharing"
        onClose={() => setConfirming(false)}
        onConfirm={async () => {
          await api.stopSharingDeviceHistory(org, device)
          await cache.invalidateQueries({ queryKey: ["device", org, device] })
          toast.success(`Readings from before the move are no longer shared with ${other}`)
        }}
      />
    </Alert>
  )
}

/** A menu item that stays visible when unavailable and says why. */
function MenuAction({
  label,
  reason,
  destructive,
  onSelect,
}: {
  label: string
  reason?: string
  destructive?: boolean
  onSelect: () => void
}) {
  return (
    <DropdownMenuItem
      disabled={Boolean(reason)}
      variant={destructive ? "destructive" : "default"}
      className="flex-col items-start gap-0"
      onSelect={onSelect}
    >
      {label}
      {reason && <span className="text-xs text-muted-foreground">{reason}</span>}
    </DropdownMenuItem>
  )
}

function StateLine({ device }: { device: DeviceDetail }) {
  const applied = configurationRevision(device, device.applied_configuration_uuid),
    desired = configurationRevision(device, device.desired_configuration_uuid),
    working = configurationRevision(device, device.last_applied_configuration_uuid)
  const { tone } = statusOf(device.deployment_status)
  const running = device.configurations?.find(
    (c) =>
      c.uuid ===
      (device.applied_configuration_uuid ?? device.last_applied_configuration_uuid),
  )
  // Online sessions with no data for longer than the profile expects read as a warning.
  const connection = deviceConnection(device, {
    recentMs: recentDataMs(running ? configurationProfile(running).parameters : []),
  })
  const configuration =
    device.deployment_status === "applied"
      ? `Configuration applied rev ${applied ?? ""}`
      : device.deployment_status === "pending"
        ? `Configuration rev ${desired ?? ""} pending`
        : device.deployment_status === "failed"
          ? "Configuration failed"
          : working !== undefined
            ? `Last working configuration rev ${working}`
            : "Not configured"
  return (
    <>
      <Status value={device.lifecycle} />
      {device.lifecycle !== "deactivated" && device.lifecycle !== "archived" && (
        <StatusMark tone={connection.tone}>{connection.label}</StatusMark>
      )}
      <StatusMark tone={tone}>{configuration}</StatusMark>
      <span className="text-muted-foreground">
        Last seen <RelativeTime at={device.last_seen_at} never="never" />
      </span>
    </>
  )
}
