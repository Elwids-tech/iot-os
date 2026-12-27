import { Scenarios } from "./Scenarios";
import { Directory } from "./AutomationDirectory";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, Route, Routes, useLocation, useNavigate, useParams } from "react-router-dom";
import { queryOptions, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { ApiError, type AlertMute, type ArchivedBy, type MovedDevice } from "@iot-os/api-client";
import {
  WorkflowEditor,
  nodeLabel,
  nodeName,
  type Workflow,
  type Layout,
  type NodeCatalog,
  type Diagnostic,
  type Resource,
  type WorkflowNode,
} from "@iot-os/workflow-editor";
import { ArchiveIcon, ArchiveRestoreIcon, MailIcon, Redo2Icon, SparklesIcon, TriangleAlertIcon, Undo2Icon } from "lucide-react";
import { Button } from "@iot-os/ui/components/button";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "@iot-os/ui/components/card";
import { Input } from "@iot-os/ui/components/input";
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "@iot-os/ui/components/field";
import { SwitchField, TextField } from "@iot-os/ui/components/form-fields";
import { DraftBar } from "@iot-os/ui/components/draft-bar";
import { InlineName } from "@iot-os/ui/components/inline-name";
import { WorkspacePage } from "@iot-os/ui/templates/workspace-page";
import { SearchableSelect } from "@iot-os/ui/components/searchable-select";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogFooter,
} from "@iot-os/ui/components/dialog";
import {
  Tabs,
  TabsList,
  TabsTrigger,
  TabsContent,
} from "@iot-os/ui/components/tabs";
import { Skeleton } from "@iot-os/ui/components/skeleton";
import { RelativeTime } from "@iot-os/ui/components/freshness";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@iot-os/ui/components/tooltip";
import {
  Table,
  TableHeader,
  TableHead,
  TableBody,
  TableRow,
  TableCell,
} from "@iot-os/ui/components/table";
import { Panel, PanelContent, PanelDescription, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel";
import { Status } from "@iot-os/ui/components/status-mark";
import reference from "../../../../contracts/rules/v2/workflow.fixture.json";
import { api } from "../lib/api";
import { useUnsavedContribution } from "../lib/unsaved";
import { RequestError } from "../components/forms";
import { GeofenceConfig } from "./GeofenceConfig";
import { DeviceStateConfig, DeviceStateReview } from "./DeviceStateConfig";
import { useResourceNames } from "./resource-names";
import { commandGrants } from "./device-state";
import {
  freshnessHint,
  freshnessWarning,
  suggestedFreshSeconds,
} from "./freshness";
import {
  bindParameter,
  bindingChanged,
  bindingDataType,
  currentBinding,
  nodesUsing,
  pruneBindings,
  refreshBindings,
  staleBindings,
  unusedBindings,
  type StaleBinding,
} from "./bindings";
import { activationUnavailableReason, isRunning, refused, repeatable, unappliedChanges, type DeployOperation } from "./activation";
import { CarriedProposal } from "../assistant/content/AutomationProposal";
import { useAssistantActions, useAssistantEditor } from "../assistant/session";
import { alertNodeExtras } from "./AlertMute";
import { historyKeys, historyShortcut } from "./history-keys";
import { ExecutionTimeline } from "./ExecutionTimeline";
import type { RuntimeState } from "./execution-model";
import { SimulationPanel } from "./SimulationPanel";
import { defaultSamples, nodeOutcomes, simulationSteps, type SimResult } from "./simulation";
import { deploymentState } from "./directory";
import { explanationPrompt, type EvidenceTarget } from "./execution-evidence";
import { clientId } from "../lib/client-id";

type Saved = {
  uuid: string;
  name: string;
  workflow: Workflow;
  draft_revision: number;
  definition_hash: string;
  layout: Layout | null;
  layout_revision: number;
  deployment_generation: number;
  deployment_status: string;
  deployment_diagnostic?: string;
  desired_deployment_uuid?: string | null;
  applied_deployment_uuid?: string;
  pending_operation_uuid?: string;
  /** The draft revision that runs or is being applied; null while inactive. */
  active_revision?: number | null;
  /** Set while archived: off and read-only until restored. */
  archived_at?: string | null;
  archived_by?: ArchivedBy | null;
  /** Archived because it moved: the organization it moved to (spec 031). */
  moved_to?: string | null;
  /** Bound devices that moved to another organization; activation waits until they are removed. */
  moved_devices?: MovedDevice[];
  /** Why its commands are not being sent: writing is off, or the approver lost the permission (spec 040 FR-035). */
  commands_held?: { reason: string; message: string; at: string } | null;
  /** The mute in effect on its alert, if any (spec 047). */
  alert_mute?: AlertMute | null;
};
type Page<T> = {
  data: T[];
  meta: { current_page: number; last_page: number; total: number };
};
const empty = (): Workflow => ({
  schema_version: "automation-workflow.v2",
  bindings: [],
  nodes: [],
  edges: [],
});
const url = (org: string, id = "") =>
  `/organizations/${org}/automation${id ? `/${id}` : ""}`;
/** A device as configured now: deploy refuses a binding to any earlier configuration. */
const boundResource = (org: string, device: string) =>
  queryOptions({
    queryKey: ["automation-resource", org, device],
    queryFn: () =>
      api.automation<Page<Resource>>(
        org,
        `/dag/resources?${new URLSearchParams({ device_uuid: device })}`,
      ),
  });

export default function AutomationRoutes() {
  return (
    <Routes>
      <Route index element={<Directory />} />
      <Route path=":workflowUuid" element={<Workspace />} />
    </Routes>
  );
}
function Workspace() {
  const { organizationUuid: org = "", workflowUuid = "new" } = useParams();
  const navigate = useNavigate();
  // A new editor for every automation opened, but not when a first save gives this one its
  // address: what was typed while it was saving stays on the page.
  const at = `${org}:${workflowUuid}`;
  const [editor, setEditor] = useState({ at, key: 0, moving: "" });
  // Compared with the address the router shows, which follows a moment after the move is asked for.
  if (editor.at !== at) setEditor({ at, key: editor.key + (at === editor.moving ? 0 : 1), moving: "" });
  const moveTo = useCallback(
    (uuid: string) => {
      setEditor((current) => ({ ...current, moving: `${org}:${uuid}` }));
      navigate(url(org, uuid), { replace: true, state: { keepsPage: true } });
    },
    [org, navigate],
  );
  return <Editor key={editor.key} org={org} id={workflowUuid} onCreated={moveTo} />;
}
function Editor({ org, id, onCreated }: { org: string; id: string; onCreated: (uuid: string) => void }) {
  const [tab, setTab] = useState("editor");
  const [evidenceTarget, setEvidenceTarget] = useState<(EvidenceTarget & { sequence: number })>();
  const assistant = useAssistantActions();
  const queryClient = useQueryClient();
  function showEvidence(target: EvidenceTarget) {
    setTab("execution");
    setEvidenceTarget(current => ({ ...target, sequence: (current?.sequence ?? 0) + 1 }));
  }
  // An answer read elsewhere opens this page at the recorded step it is about.
  const location = useLocation();
  const navigate = useNavigate();
  const wanted = (location.state as { evidence?: EvidenceTarget } | null)?.evidence;
  useEffect(() => {
    if (!wanted) return;
    showEvidence(wanted);
    navigate(location.pathname + location.search, { replace: true, state: null });
  }, [wanted]);
  const [saved, setSaved] = useState<Saved>();
  const [graph, setGraph] = useState<Workflow>(empty);
  const [layout, setLayout] = useState<Layout>({ positions: {} });
  const [name, setName] = useState("New automation");
  const [history, setHistory] = useState<Workflow[]>([]);
  const [future, setFuture] = useState<Workflow[]>([]);
  const [diagnostics, setDiagnostics] = useState<Diagnostic[]>([]);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const [simulation, setSimulation] = useState<SimResult>();
  const [simulationStep, setSimulationStep] = useState<number | "summary">("summary");
  const [selectedNode, setSelectedNode] = useState("");
  const [sampleValues, setSampleValues] = useState<Record<string, string>>({});
  const [review, setReview] = useState(false);
  // Command authorization lasts until the automation changes or stops unless the reviewer limits it.
  const [limitGrants, setLimitGrants] = useState(false);
  const [grantDays, setGrantDays] = useState(30);
  const [rateLimit, setRateLimit] = useState(1);
  // How long each setting that takes equipment out of automatic lasts, by binding role (spec 040 FR-034).
  const [overrideDurations, setOverrideDurations] = useState<Record<string, string>>({});
  const chooseDuration = useCallback(
    (role: string, duration: string) => setOverrideDurations((previous) => (previous[role] === duration ? previous : { ...previous, [role]: duration })),
    [],
  );
  const [layoutSaved, setLayoutSaved] = useState(
    JSON.stringify({ positions: {} }),
  );
  const initialized = useRef(false);
  const current = useRef(graph);
  current.current = graph;
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  const [pendingOperation, setPendingOperation] = useState<DeployOperation>();
  const registry = useQuery({
    queryKey: ["automation-registry", org],
    queryFn: () => api.automation<NodeCatalog>(org, "/dag/node-types"),
    retry: 1,
  });
  // Shared with the directory, whose Enable automation preview turns them on.
  const settings = useQuery({
    queryKey: ["automation-settings", org],
    queryFn: () => api.automation<{ data: { enabled: boolean; stopped: boolean; revision: number } }>(org, "/dag/settings"),
  });
  // Viewing works while automations are off (an automation may have moved here, spec 031
  // FR-039); changing, simulating and activating wait until they are on. An API older than
  // that refuses the catalog with 403 too.
  const automationsOff =
    settings.data?.data.enabled === false || (registry.error instanceof ApiError && registry.error.status === 403);
  const nodeTypes = useMemo(
    () => (registry.data?.data ?? []).map((type) => type.type === "action.command.v1" ? { ...type, label: "Set Device State" } : type),
    [registry.data],
  );
  const detail = useQuery({
    queryKey: ["automation", org, saved?.uuid ?? id],
    queryFn: () =>
      api.automation<{ data: Saved }>(org, `/${saved?.uuid ?? id}`),
    enabled: Boolean(saved || id !== "new"),
    refetchInterval: saved?.pending_operation_uuid ? 1500 : 10000,
  });
  useEffect(() => {
    if (detail.data && !initialized.current) {
      const w = detail.data.data;
      initialized.current = true;
      setSaved(w);
      setGraph(w.workflow);
      setName(w.name);
      setLayout(w.layout ?? { positions: {} });
      setLayoutSaved(JSON.stringify(w.layout ?? { positions: {} }));
    }
  }, [detail.data]);
  const live = detail.data?.data ?? saved;
  const dirty = !saved
    ? graph.nodes.length > 0 || name !== "New automation"
    : JSON.stringify(graph) !== JSON.stringify(saved.workflow) ||
      name !== saved.name;
  const layoutDirty = JSON.stringify(layout) !== layoutSaved;
  // Saving drops bindings no node uses; deploy would still check them.
  const orphaned = unusedBindings(graph).length > 0;
  const needsSave = !saved || dirty || layoutDirty || orphaned;
  // Deploy refuses a binding to another device generation or configuration than the current one.
  const boundDevices = [...new Set(pruneBindings(graph).bindings.map((b) => b.device_uuid))].sort();
  const deviceQueries = useQueries({
    queries: boundDevices.map((d) => ({ ...boundResource(org, d), refetchInterval: 30000 })),
  });
  const stale = staleBindings(
    graph,
    Object.fromEntries(boundDevices.map((d, i) => [d, deviceQueries[i]?.data && (deviceQueries[i].data.data[0] ?? null)])),
  );
  const movedAway = new Set((live?.moved_devices ?? []).map((device) => device.device_uuid));
  const activationReason = activationUnavailableReason({ busy, empty: graph.nodes.length === 0, saved, live, stale: stale.length > 0, moved: stale.some((s) => !s.current && movedAway.has(s.binding.device_uuid)), off: automationsOff });
  const saveBlocked = automationsOff ? "Turn on automations in this organization before changing it." : undefined;
  // A running automation applies saves straight away; Save draft keeps them for later.
  const running = isRunning(live);
  // Archived automations are off and read-only until restored.
  const archived = Boolean(live?.archived_at);
  const toApply = unappliedChanges({ dirty: dirty || orphaned, saved, live });
  const commandNodes = graph.nodes.filter((n) => n.type === "action.command.v1");
  const reactivating = live?.deployment_status === "inactive" && live.deployment_generation > 0;
  useUnsavedContribution(dirty || layoutDirty);
  const samples = useMemo(() => ({ ...defaultSamples(graph), ...sampleValues }), [graph, sampleValues]);
  const names = useResourceNames(org, graph);
  const outcomes = useMemo(
    () => (tab === "simulation" && simulation ? nodeOutcomes(simulation, simulationStep) : undefined),
    [tab, simulation, simulationStep],
  );
  const actions = useQuery({
    queryKey: ["automation-actions", org, saved?.uuid],
    queryFn: () =>
      api.automation<
        Page<{
          id: string;
          node_id: string;
          kind: string;
          status: string;
          diagnostic?: string;
        }>
      >(org, `/${saved!.uuid}/actions`),
    enabled: Boolean(saved),
    refetchInterval: 5000,
  });
  const execution = useQuery({
    queryKey: [
      "automation-execution",
      org,
      saved?.uuid,
      live?.applied_deployment_uuid,
    ],
    queryFn: () =>
      api.automation<{
        data: {
          enabled: boolean;
          stopped_reason?: string;
          next_timer?: string;
          consumer_healthy: boolean;
          state?: RuntimeState;
        } | null;
      }>(org, `/${saved!.uuid}/execution`),
    enabled: Boolean(live?.applied_deployment_uuid),
    refetchInterval: 5000,
  });
  const change = (next: Workflow) => {
    setHistory((h) => [...h.slice(-49), graph]);
    setFuture([]);
    setGraph(next);
    setSimulation(undefined);
    setDiagnostics([]);
  };
  const session = useQuery({ queryKey: ["session"], queryFn: () => api.me(), staleTime: 60000 });
  // Older APIs send no automation capabilities; the API's refusal then shows as an error.
  const capabilities = session.data?.organizations.find((o) => o.uuid === org)?.capabilities?.automation;
  const canManage = capabilities?.manage ?? true;
  // Turning automations on is the directory's Enable automation preview: Workflow.activate.
  const canTurnOn = Boolean(capabilities?.activate);
  // The alert node's bell. Stable between renders, as the canvas lays its nodes out again when it changes.
  const alertNode = graph.nodes.find((node) => node.type === "action.alert.v1")?.id;
  const mute = live?.alert_mute ?? null;
  const canMute = canManage && canTurnOn && !live?.archived_at;
  const extras = useMemo(
    () => (alertNode && saved?.uuid ? { [alertNode]: alertNodeExtras({ org, workflowId: saved.uuid, mute, canMute }) } : undefined),
    [alertNode, saved?.uuid, org, canMute, mute?.muted_at, mute?.muted_until],
  );
  async function turnOnAutomations() {
    if (!settings.data) return;
    await api.automation(org, "/dag/settings", "PUT", { ...settings.data.data, enabled: true });
    await queryClient.invalidateQueries({ queryKey: ["automation-settings", org] });
    await registry.refetch();
    toast.success("Automations are on in this organization.");
  }
  async function restore() {
    if (!saved) return;
    await api.restoreWorkflow(org, saved.uuid);
    await detail.refetch();
    void queryClient.invalidateQueries({ queryKey: ["automation-directory", org] });
    toast.success(`Restored ${saved.name}. It stays off until you activate it.`);
  }
  async function run(fn: () => Promise<void>) {
    setBusy(true);
    setError(undefined);
    try {
      await fn();
    } catch (e) {
      setError(e);
      if (e instanceof ApiError && e.status === 409 && saved)
        await detail.refetch();
    } finally {
      setBusy(false);
    }
  }
  /** Saves the draft and layout; resolves to the saved workflow, or undefined when validation fails. */
  async function save(): Promise<Saved | undefined> {
    const workflow = pruneBindings(graph);
    const validation = await api.automation<{
      valid: boolean;
      diagnostics: Diagnostic[];
    }>(org, "/dag/validate", "POST", { workflow });
    setDiagnostics(validation.diagnostics ?? []);
    if (!validation.valid) return undefined;
    let w = saved;
    if (dirty || orphaned || !w) {
      const response = await api.automation<{ data: Saved }>(
        org,
        w ? `/${w.uuid}` : "",
        w ? "PUT" : "POST",
        {
          name,
          workflow,
          ...(w ? { draft_revision: w.draft_revision } : {}),
        },
      );
      w = response.data;
      initialized.current = true;
      setSaved(w);
      // Edits made while it was saving stay, and stay unsaved.
      if (current.current === graph) {
        setGraph(w.workflow);
        setHistory([]);
        setFuture([]);
      }
      // Not after the page was left: that would bring it back.
      if (!saved && mounted.current) onCreated(w.uuid);
    }
    if (layoutDirty) {
      const response = await api.automation<{ data: Saved }>(
        org,
        `/${w.uuid}/layout`,
        "PUT",
        { layout, layout_revision: w.layout_revision },
      );
      w = response.data;
      setSaved(w);
      setLayoutSaved(JSON.stringify(layout));
    }
    // Read again once everything is written: a new automation is first read between its two writes.
    // That first read is dropped if it is still on its way, or reading again would only wait for it.
    await queryClient.cancelQueries({ queryKey: ["automation", org, w.uuid] });
    await queryClient.invalidateQueries({ queryKey: ["automation", org, w.uuid] });
    return w;
  }
  async function simulate() {
    if (!saved || dirty) return;
    const { steps, labels } = simulationSteps(
      graph,
      samples,
      org,
      Date.now(),
      () => clientId(),
    );
    const response = await api.automation<Omit<SimResult, "labels">>(
      org,
      `/${saved.uuid}/simulate`,
      "POST",
      { draft_revision: saved.draft_revision, steps },
    );
    setSimulation({ ...response, labels });
    setSimulationStep("summary");
  }
  /** `base` is a workflow saved just now; otherwise the saved draft with the latest generation. */
  async function deploy(target: "active" | "inactive", base?: Saved) {
    const w = base ?? saved;
    const generation = base ? base.deployment_generation : live?.deployment_generation;
    if (!w || generation === undefined) return;
    const command_grants =
      target === "inactive"
        ? []
        : commandGrants(w.workflow, overrideDurations).map((grant) => ({
            ...grant,
            max_per_minute: limitGrants ? rateLimit : 1,
            expires_at: limitGrants
              ? new Date(Date.now() + grantDays * 86400000).toISOString()
              : null,
          }));
    await submit(
      w.uuid,
      repeatable(pendingOperation, target, w.draft_revision, command_grants) ?? {
        operation_uuid: clientId(),
        target_state: target,
        draft_revision: w.draft_revision,
        expected_generation: generation,
        command_grants,
      },
    );
  }
  async function submit(uuid: string, input: DeployOperation) {
    setPendingOperation(input);
    const response = await api
      .automation<{ data: Saved }>(org, `/${uuid}/deployments`, "POST", input)
      .catch((e) => {
        if (e instanceof ApiError && refused(e.status)) setPendingOperation(undefined);
        throw e;
      });
    setSaved(response.data);
    setPendingOperation(undefined);
    setReview(false);
    await detail.refetch();
  }
  /** Saves pending edits, then runs that revision: one step instead of Save followed by a separate activation. */
  async function apply() {
    // A device may have changed since it was last checked; the alert offers its current configuration.
    const devices = await Promise.all(
      boundDevices.map(async (d) => [d, (await queryClient.fetchQuery({ ...boundResource(org, d), staleTime: 0 })).data[0] ?? null] as const),
    );
    if (staleBindings(graph, Object.fromEntries(devices)).length) {
      setReview(false);
      return;
    }
    const w = needsSave ? await save() : saved;
    if (!w) {
      setReview(false);
      return;
    }
    // Only a fresh save carries a newer generation than the polled one.
    await deploy("active", w === saved ? undefined : w);
    toast.success(`Revision ${w.draft_revision} ${running ? "applied" : "activated"}`);
  }
  const undo = () => {
    setFuture((f) => [graph, ...f]);
    setGraph(history[history.length - 1]);
    setHistory((h) => h.slice(0, -1));
    setSimulation(undefined);
  };
  const redo = () => {
    setHistory((h) => [...h, graph]);
    setGraph(future[0]);
    setFuture((f) => f.slice(1));
    setSimulation(undefined);
  };
  // The latest undo and redo, for one listener that lasts as long as the page.
  const shortcuts = useRef<Record<"undo" | "redo", (() => void) | undefined>>({ undo: undefined, redo: undefined });
  useEffect(() => {
    shortcuts.current = { undo: history.length && !busy ? undo : undefined, redo: future.length && !busy ? redo : undefined };
  });
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const step = historyShortcut(event);
      if (!step || event.defaultPrevented) return;
      const target = event.target instanceof Element ? event.target : null;
      // Text fields undo their own typing, and an open dialog or menu is not the draft, unless it is the expanded editor.
      if (target?.closest('input, textarea, select, [contenteditable="true"], [role="menu"], [role="listbox"]')) return;
      const dialog = target?.closest('[role="dialog"], [role="alertdialog"]');
      if (dialog && !dialog.querySelector(".workflow-editor")) return;
      event.preventDefault();
      shortcuts.current[step]?.();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  useAssistantEditor({
    uuid: saved?.uuid,
    name,
    graph,
    revision: saved?.draft_revision,
    registry: nodeTypes,
    disabled: busy || registry.isLoading || (id !== "new" && !saved),
    apply: change,
    showEvidence,
  });
  if ((id !== "new" && !saved && !detail.error) || registry.isLoading)
    return (
      <div className="p-6">
        <Skeleton className="h-96" />
      </div>
    );
  const status = deploymentState(live?.deployment_status ?? "inactive");
  const nodeTitle = (id: string) => {
    const node = graph.nodes.find((n) => n.id === id);
    return node ? nodeName(node, layout.labels) ?? nodeLabel(node.type, nodeTypes.find((t) => t.type === node.type)?.label) : id;
  };
  // Email is switched on per automation in Settings → Notifications; link there once a saved draft raises alerts.
  const alertEmail =
    saved && graph.nodes.some((node) => node.type === "action.alert.v1")
      ? `/organizations/${org}/settings/notifications/${saved.uuid}`
      : undefined;
  return (
    <>
      <CarriedProposal />
      <WorkspacePage
        title={name || "Automation"}
        name={
          <InlineName
            id="automation-name"
            label="Name"
            value={name}
            placeholder="Untitled automation"
            onChange={(e) => setName(e.target.value)}
          />
        }
        back={{ to: url(org), label: "Automations" }}
        helpContext={`automation.${tab}`}
        actions={<>
            {alertEmail && (
              <Button variant="ghost" size="sm" asChild>
                <Link to={alertEmail}>
                  <MailIcon data-icon="inline-start" />
                  Alert email
                </Link>
              </Button>
            )}
            {live?.applied_deployment_uuid && (
              <Button
                variant="ghost"
                size="sm"
                disabled={busy || Boolean(live.pending_operation_uuid)}
                onClick={() => void run(() => deploy("inactive"))}
              >
                Disable
              </Button>
            )}
            {running ? (
              <>
                <Button data-guide="automation.save" size="sm" variant={dirty || !layoutDirty ? "outline" : "default"} disabled={busy || !needsSave || automationsOff} title={saveBlocked} onClick={() => void run(async () => void (await save()))}>
                  {dirty ? "Save draft" : "Save"}
                </Button>
                <Button
                  data-guide="automation.activate"
                  size="sm"
                  disabled={!toApply || Boolean(activationReason)}
                  title={activationReason ?? (toApply ? undefined : "The running revision is up to date.")}
                  // Commands need the reviewer's approval; other changes apply in one click.
                  onClick={() => (commandNodes.length ? setReview(true) : void run(apply))}
                >
                  Save and apply
                </Button>
              </>
            ) : (
              <>
                <Button
                  data-guide="automation.save"
                  size="sm"
                  variant={needsSave ? "default" : "outline"}
                  disabled={busy || archived || automationsOff}
                  title={archived ? "Restore this automation before changing it." : saveBlocked}
                  onClick={() => void run(async () => void (await save()))}
                >
                  Save
                </Button>
                <Button
                  data-guide="automation.activate"
                  size="sm"
                  variant={needsSave ? "outline" : "default"}
                  disabled={Boolean(activationReason)}
                  title={activationReason}
                  onClick={() => setReview(true)}
                >
                  {reactivating ? "Reactivate" : "Activate"}
                </Button>
              </>
            )}
</>}
        tools={<>          <div role="group" aria-label="Undo and redo" className="flex items-center">
            <Tooltip>
              <TooltipTrigger asChild>
                <Button variant="ghost" size="icon-sm" aria-label="Undo" aria-keyshortcuts="Meta+Z Control+Z" disabled={!history.length || busy} onClick={undo}>
                  <Undo2Icon />
                </Button>
              </TooltipTrigger>
              <TooltipContent>Undo ({historyKeys.undo})</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger asChild>
                <Button variant="ghost" size="icon-sm" aria-label="Redo" aria-keyshortcuts="Meta+Shift+Z Control+Shift+Z Control+Y" disabled={!future.length || busy} onClick={redo}>
                  <Redo2Icon />
                </Button>
              </TooltipTrigger>
              <TooltipContent>Redo ({historyKeys.redo})</TooltipContent>
            </Tooltip>
          </div>
</>}
        draft={
          <DraftBar
            tone={status.tone}
            status={status.label}
            revision={`Draft ${saved?.draft_revision ?? "unsaved"}`}
            dirty={dirty || layoutDirty}
          />
        }
      >
        {activationReason && !busy && !automationsOff && <p className="text-sm text-muted-foreground" role="status">{activationReason}</p>}
        <RequestError error={error ?? detail.error} />
        {automationsOff && (
          <Alert className="border-warning/40 bg-warning/5">
            <TriangleAlertIcon className="text-warning" />
            <AlertTitle>Automations are turned off in this organization</AlertTitle>
            <AlertDescription className="text-foreground">
              <p>
                You can look at this automation, but changing, simulating or turning it on waits until automations are
                turned on.{" "}
                {canTurnOn
                  ? "Turning them on here is the same as Enable automation preview on the Automations page."
                  : "A member who can activate automations, such as an organization admin, turns them on from the Automations page."}
              </p>
              {/* In the flow rather than an AlertAction, which leaves room for a one-word button only. */}
              {canTurnOn && settings.data && (
                <Button className="mt-2" variant="outline" size="sm" disabled={busy} onClick={() => void run(turnOnAutomations)}>
                  Turn on automations
                </Button>
              )}
            </AlertDescription>
          </Alert>
        )}
        {live?.archived_at && (
          <Alert>
            <ArchiveIcon />
            <AlertTitle>{live.moved_to ? `This automation moved to ${live.moved_to}` : "This automation is archived"}</AlertTitle>
            <AlertDescription>
              {live.moved_to ? (
                <p>
                  It continues in {live.moved_to} with the devices that moved there. This copy is off and keeps its run history
                  up to the move <RelativeTime at={live.archived_at} />.
                </p>
              ) : (
                <p>
                  It is off and hidden from the automation list
                  {live.archived_by?.name ? `. ${live.archived_by.name} archived it ` : ". Archived "}
                  <RelativeTime at={live.archived_at} />. Restore it to change or activate it again.
                </p>
              )}
            </AlertDescription>
            {canManage && (
              <AlertAction>
                <Button variant="outline" size="sm" disabled={busy} onClick={() => void run(restore)}>
                  <ArchiveRestoreIcon data-icon="inline-start" />
                  Restore
                </Button>
              </AlertAction>
            )}
          </Alert>
        )}
        {saved &&
          live &&
          (live.draft_revision !== saved.draft_revision ||
            live.layout_revision !== saved.layout_revision) && (
            <Alert>
              <AlertDescription>
                <p>
                  A newer revision was saved elsewhere. Your local edits are
                  preserved.
                </p>
                <details>
                  <summary>Review latest saved graph</summary>
                  <pre className="max-h-64 overflow-auto text-xs">
                    {JSON.stringify(live.workflow, null, 2)}
                  </pre>
                </details>
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="outline"
                    onClick={() => {
                      setSaved(live);
                      setLayoutSaved(
                        JSON.stringify(live.layout ?? { positions: {} }),
                      );
                      setSimulation(undefined);
                      setError(undefined);
                    }}
                  >
                    Keep local edits on latest revision
                  </Button>
                  <Button
                    variant="destructive"
                    onClick={() => {
                      setSaved(live);
                      setGraph(live.workflow);
                      setName(live.name);
                      setLayout(live.layout ?? { positions: {} });
                      setLayoutSaved(
                        JSON.stringify(live.layout ?? { positions: {} }),
                      );
                      setHistory([]);
                      setFuture([]);
                      setSimulation(undefined);
                      setError(undefined);
                    }}
                  >
                    Load latest and discard local edits
                  </Button>
                </div>
              </AlertDescription>
            </Alert>
          )}
        {live?.commands_held && (
          <Alert variant="destructive">
            <AlertTitle>Commands are not being sent</AlertTitle>
            <AlertDescription>
              {live.commands_held.message}{" "}
              Since <RelativeTime at={live.commands_held.at} />.
            </AlertDescription>
          </Alert>
        )}
        {live?.deployment_diagnostic && (
          <Alert variant="destructive">
            <AlertDescription>{live.deployment_diagnostic}</AlertDescription>
          </Alert>
        )}
        {stale.length > 0 && (
          <StaleBindingsAlert
            stale={stale}
            moved={live?.moved_devices ?? []}
            devices={deviceQueries.flatMap((q) => q.data?.data ?? [])}
            nodes={(role) => nodesUsing(graph, role).map((n) => nodeTitle(n.id))}
            onRefresh={() => change(refreshBindings(graph, stale))}
          />
        )}
        {pendingOperation && (
          <Alert>
            <AlertDescription>
              Deployment response was not confirmed. Retry using the same
              operation identity.
            </AlertDescription>
            <AlertAction>
              <Button
                variant="outline"
                size="sm"
                onClick={() => saved && void run(() => submit(saved.uuid, pendingOperation))}
              >
                Retry deployment
              </Button>
            </AlertAction>
          </Alert>
        )}
        {diagnostics
          .filter((d) => !d.node_id)
          .map((d, i) => (
            <Alert key={i} variant="destructive">
              <AlertDescription>{d.message}</AlertDescription>
            </Alert>
          ))}
        <Tabs value={tab} onValueChange={setTab} className="flex-1">
          <TabsList variant="boxed" aria-label="Workflow views">
            <TabsTrigger value="editor">Editor</TabsTrigger>
            <TabsTrigger value="simulation">Simulation</TabsTrigger>
            <TabsTrigger value="execution">Execution</TabsTrigger>
          </TabsList>
          {/* Editor and Simulation share one canvas so the viewport, selection and drafts persist. */}
          <TabsContent
            value={tab === "simulation" ? "simulation" : "editor"}
            forceMount
            className="flex flex-col gap-4 data-[state=inactive]:hidden"
          >
            {graph.nodes.length === 0 && tab === "editor" && (
              <Button
                variant="outline"
                className="w-fit"
                onClick={() =>
                  change({
                    schema_version: "automation-workflow.v2",
                    bindings: [],
                    nodes: reference.nodes,
                    edges: reference.edges,
                  })
                }
              >
                Start with temperature + pressure → pump template
              </Button>
            )}
            <WorkflowEditor
              workflow={graph}
              layout={layout}
              registry={nodeTypes}
              catalog={{
                error: Boolean(registry.error),
                // An API that refuses the catalog while automations are off, rather than a runtime outage.
                message:
                  registry.error instanceof ApiError && registry.error.status === 403
                    ? "Automations are turned off in this organization, so the node catalog isn’t available. Existing nodes can still be viewed."
                    : undefined,
                stale: registry.data?.meta?.stale,
                cachedAt: registry.data?.meta?.cached_at,
              }}
              diagnostics={diagnostics}
              onChange={change}
              onLayoutChange={setLayout}
              onSelectionChange={setSelectedNode}
              outcomes={outcomes}
              extras={extras}
              resourceNames={names}
              palette={tab !== "simulation"}
              panel={
                tab === "simulation"
                  ? {
                      label: "Simulation",
                      description:
                        "Try synthetic readings against the saved revision. Results are highlighted on the canvas.",
                      content: (
                        <SimulationPanel
                          graph={graph}
                          labels={layout.labels}
                          registry={nodeTypes}
                          revision={saved?.draft_revision}
                          dirty={dirty}
                          busy={busy}
                          values={samples}
                          onValuesChange={setSampleValues}
                          result={simulation}
                          step={simulationStep}
                          onStepChange={setSimulationStep}
                          selected={selectedNode}
                          onRun={() => void run(simulate)}
                        />
                      ),
                    }
                  : undefined
              }
              renderConfig={(node, key, update) => node.type === "action.command.v1" && ["settings", "value"].includes(key) ? <span key={key} hidden /> : node.type === "geofence.v1" && key === "geometry" ? <GeofenceConfig key={node.id + key} org={org} node={node} update={update} /> : undefined}
              renderBinding={(node, update) => node.type === "action.command.v1" ? <DeviceStateConfig key={node.id} org={org} node={node} graph={graph} onChange={change} /> : (
                <BindingPicker
                  key={node.id}
                  org={org}
                  node={node}
                  graph={graph}
                  onChange={change}
                />
              )}
            />
            <div hidden={tab !== "simulation"}>
              {saved && <Scenarios org={org} workflowId={saved.uuid} graph={graph} revision={saved.draft_revision} workflowDirty={dirty} />}
            </div>
          </TabsContent>
          <TabsContent value="execution">
            <div className="flex flex-col gap-4">
              <ExecutionTimeline key={saved?.uuid ?? "unsaved"} org={org} workflowId={saved?.uuid} registry={nodeTypes} evidenceTarget={evidenceTarget} execution={execution.data?.data} deployment={live?.deployment_status} titleOf={nodeTitle} renderAssistant={evaluation => <Button variant="outline" size="sm" disabled={busy || !saved} onClick={() => assistant.start({ text: explanationPrompt, evidence: { value: { kind: "execution", id: Number(evaluation.id) }, label: `Evaluation ${evaluation.id}` }, send: true })}><SparklesIcon data-icon="inline-start" />Explain this execution</Button>} />
              <RequestError error={execution.error ?? actions.error} />
              {Boolean(actions.data?.data.length) && (
                <Panel>
                  <PanelHeader>
                    <PanelTitle>Recent actions</PanelTitle>
                    <PanelDescription>What the automation asked for and how it went.</PanelDescription>
                  </PanelHeader>
                  <PanelContent>
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>Step</TableHead>
                          <TableHead>Action</TableHead>
                          <TableHead>Outcome</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {actions.data?.data.map((a) => (
                          <TableRow key={a.id}>
                            <TableCell>{nodeTitle(a.node_id)}</TableCell>
                            <TableCell>{nodeTypes.find((type) => type.type === a.kind)?.label ?? a.kind}</TableCell>
                            <TableCell>
                              <Status value={a.status} />
                              {a.diagnostic && (
                                <p className="text-xs text-muted-foreground">
                                  {a.diagnostic}
                                </p>
                              )}
                            </TableCell>
                          </TableRow>
                        ))}
                      </TableBody>
                    </Table>
                  </PanelContent>
                </Panel>
              )}
            </div>
          </TabsContent>
        </Tabs>
        <Dialog open={review} onOpenChange={setReview}>
          <DialogContent className="flex max-h-[calc(100dvh-2rem)] flex-col sm:max-w-xl">
            <DialogHeader className="shrink-0">
              <DialogTitle>
                {running ? "Apply changes" : reactivating ? "Reactivate" : "Activate"}
                {!needsSave && saved && ` · revision ${saved.draft_revision}`}
              </DialogTitle>
              <DialogDescription>
                {needsSave && "Your changes are saved first. "}
                This replaces the current execution and starts fresh evidence.
                {commandNodes.length > 0 && " Review the device commands this automation may send."}
              </DialogDescription>
            </DialogHeader>
            <FieldGroup className="min-h-0 overflow-y-auto">
              {simulation?.draft_revision !== saved?.draft_revision && (
                <p className="text-sm text-muted-foreground">
                  Simulation is optional and has not been run for this revision in this tab.
                </p>
              )}
              {commandNodes.map((n) => <DeviceStateReview key={n.id} org={org} node={n} graph={graph} durations={overrideDurations} onDuration={chooseDuration} />)}
              {commandNodes.length > 0 && (
                <>
                  <SwitchField
                    id="grant-limits"
                    label="Limit command authorization"
                    description={
                      limitGrants
                        ? "Commands stop after the expiry until the automation is activated again."
                        : "Commands keep running until you change or disable this automation, or the person approving loses permission to control the device. At most 1 command per device setting per minute."
                    }
                    checked={limitGrants}
                    onCheckedChange={setLimitGrants}
                  />
                  {limitGrants && (
                    <>
                      <Field>
                        <FieldLabel htmlFor="grant-days">Expires after (days)</FieldLabel>
                        <Input
                          id="grant-days"
                          type="number"
                          min={1}
                          max={365}
                          value={grantDays}
                          onChange={(e) => setGrantDays(Number(e.target.value))}
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="grant-rate">
                          Maximum commands per device setting per minute
                        </FieldLabel>
                        <Input
                          id="grant-rate"
                          type="number"
                          min={1}
                          max={60}
                          value={rateLimit}
                          onChange={(e) => setRateLimit(Number(e.target.value))}
                        />
                      </Field>
                    </>
                  )}
                </>
              )}
              <p className="text-sm text-muted-foreground">
                Alerts use existing notification preferences. Saving or
                activating does not enable email.
                {alertEmail && (
                  <>
                    {" "}
                    <Link className="text-primary underline" to={alertEmail}>
                      Choose who gets this automation’s alert email
                    </Link>
                    .
                  </>
                )}
              </p>
            </FieldGroup>
            <DialogFooter className="shrink-0">
              <Button variant="outline" onClick={() => setReview(false)}>
                Cancel
              </Button>
              <Button
                disabled={Boolean(activationReason)}
                onClick={() => void run(apply)}
              >
                {confirmLabel({ save: needsSave, approve: commandNodes.length > 0, verb: running ? "apply" : reactivating ? "reactivate" : "activate" })}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      </WorkspacePage>
    </>
  );
}

/** "Save and apply", "Approve and activate" or "Reactivate": what the confirm button will do. */
function confirmLabel({ save, approve, verb }: { save: boolean; approve: boolean; verb: string }) {
  const label = `${save ? "Save and " : approve ? "Approve and " : ""}${verb}`;
  return label[0].toUpperCase() + label.slice(1);
}

/**
 * Deploy refuses bindings to an earlier device configuration; offers each device's current
 * one. A device that moved to another organization is named, with where it went: the
 * automation stays off until it is removed (spec 031 FR-036).
 */
function StaleBindingsAlert({
  stale,
  moved,
  devices,
  nodes,
  onRefresh,
}: {
  stale: StaleBinding[];
  moved: MovedDevice[];
  devices: Resource[];
  nodes: (role: string) => string[];
  onRefresh: () => void;
}) {
  const away = new Map(moved.map((device) => [device.device_uuid, device]));
  const gone = [...new Set(stale.filter((s) => !s.current && away.has(s.binding.device_uuid)).map((s) => s.binding.device_uuid))];
  const changed = [
    ...new Set(
      stale
        .filter((s) => s.current)
        .map((s) => devices.find((d) => d.device_uuid === s.binding.device_uuid)?.name ?? "A bound device"),
    ),
  ];
  const lost = [...new Set(stale.filter((s) => !s.current && !away.has(s.binding.device_uuid)).flatMap((s) => nodes(s.binding.role)))];
  return (
    <Alert variant="destructive">
      <AlertTitle>
        {gone.length > 0 && changed.length === 0 && lost.length === 0
          ? `${gone.length === 1 ? "A device it uses" : "Devices it uses"} moved to another organization`
          : "A device changed since this automation was set up"}
      </AlertTitle>
      <AlertDescription>
        {changed.length > 0 && (
          <p>
            {changed.join(", ")} {changed.length > 1 ? "have" : "has"} a newer
            configuration, so activation fails until the nodes reading{" "}
            {changed.length > 1 ? "them" : "it"} use it. Their parameters and
            reading freshness stay the same.
          </p>
        )}
        {gone.map((uuid) => {
          const device = away.get(uuid)!;
          const using = [...new Set(stale.filter((s) => s.binding.device_uuid === uuid).flatMap((s) => nodes(s.binding.role)))];
          return (
            <p key={uuid}>
              {device.name} moved to {device.organization_name ?? "another organization"}. Remove it from{" "}
              {using.join(", ") || "this automation"} before turning this automation on.
            </p>
          );
        })}
        {lost.length > 0 && (
          <p>
            {lost.join(", ")}: the device or parameter is no longer available.
            Select it again in the node.
          </p>
        )}
        {changed.length > 0 && (
          <Button variant="outline" size="sm" onClick={onRefresh}>
            Use current configuration
          </Button>
        )}
      </AlertDescription>
    </Alert>
  );
}

function BindingPicker({
  org,
  node,
  graph,
  onChange,
}: {
  org: string;
  node: WorkflowNode;
  graph: Workflow;
  onChange: (graph: Workflow) => void;
}) {
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(1);
  const [parameterSearch, setParameterSearch] = useState("");
  const binding = graph.bindings.find((b) => b.role === node.config.binding);
  const [device, setDevice] = useState<Resource>();
  const resources = useQuery({
    queryKey: ["automation-resources", org, search, page],
    queryFn: () =>
      api.automation<Page<Resource>>(
        org,
        `/dag/resources?${new URLSearchParams({ search, page: String(page) })}`,
      ),
  });
  // The bound device as configured now, which may be on another page. Its poll interval drives the
  // freshness warning, and the editor's stale check has usually fetched it already.
  const bound = useQuery({
    ...boundResource(org, binding?.device_uuid ?? ""),
    enabled: Boolean(binding),
  });
  const current = bound.data?.data[0];
  const selectedDevice = device ?? current;
  const boundDevice =
    selectedDevice?.device_uuid === binding?.device_uuid
      ? selectedDevice
      : undefined;
  const warning =
    binding && freshnessWarning(binding.fresh_seconds, boundDevice);
  const hint = warning || freshnessHint(boundDevice);
  const refreshed = binding && current && currentBinding(binding, current);
  // Nothing to say about the bound device while another one is being picked.
  const drift =
    !binding || !bound.isSuccess || (device && !boundDevice)
      ? undefined
      : !current
        ? "device"
        : !refreshed
          ? "parameter"
          : bindingChanged(binding, refreshed)
            ? "configuration"
            : undefined;
  const parameters = selectedDevice?.parameters.filter((p) => p.reports_state) ?? [];
  return (
    <>
      {drift && (
        <Alert variant="destructive">
          <AlertTitle>
            {drift === "configuration"
              ? "Device configuration changed"
              : drift === "device"
                ? "Device unavailable"
                : "Parameter unavailable"}
          </AlertTitle>
          <AlertDescription>
            <p>
              {drift === "configuration"
                ? `This node reads an earlier configuration of ${current!.name}, so activation fails. The parameter and reading freshness stay the same.`
                : drift === "device"
                  ? "This device is no longer available to automations. Select another device and parameter."
                  : `The current configuration of ${current!.name} no longer has this parameter. Select a parameter again.`}
            </p>
            {drift === "configuration" && (
              <Button
                variant="outline"
                size="sm"
                onClick={() =>
                  onChange({
                    ...graph,
                    bindings: graph.bindings.map((b) =>
                      b.role === binding!.role ? refreshed! : b,
                    ),
                  })
                }
              >
                Use current configuration
              </Button>
            )}
          </AlertDescription>
        </Alert>
      )}
      <SearchableSelect
        label="Device"
        value={device?.device_uuid ?? binding?.device_uuid ?? ""}
        selectedLabel={selectedDevice?.name ?? binding?.role}
        options={(resources.data?.data ?? []).map((d) => ({
          value: d.device_uuid,
          label: d.name,
        }))}
        search={search}
        onSearchChange={(s) => {
          setSearch(s);
          setPage(1);
        }}
        onChange={(id) =>
          setDevice(resources.data?.data.find((d) => d.device_uuid === id))
        }
        page={page}
        hasNextPage={Boolean(
          resources.data && page < resources.data.meta.last_page,
        )}
        onPageChange={setPage}
        loading={resources.isLoading}
      />
      <SearchableSelect
        label="Parameter"
        value={binding?.parameter_uuid ?? ""}
        options={parameters
          .filter((p) =>
            (p.name ?? p.key)
              .toLowerCase()
              .includes(parameterSearch.toLowerCase()),
          )
          .map((p) => ({
            value: p.uuid,
            label: `${p.name ?? p.key}${p.unit ? ` (${p.unit})` : ""}`,
          }))}
        search={parameterSearch}
        onSearchChange={setParameterSearch}
        disabled={!selectedDevice}
        onChange={(id) => {
          const p = parameters.find((p) => p.uuid === id)!;
          const d = selectedDevice!;
          onChange(
            bindParameter(graph, node, {
              device_uuid: d.device_uuid,
              configuration_uuid: d.configuration_uuid,
              generation: d.generation,
              parameter_uuid: p.uuid,
              data_type: bindingDataType(p.data_type),
              unit: p.unit ?? "",
              fresh_seconds: suggestedFreshSeconds(d, p),
            }),
          );
        }}
      />
      {binding && (
        <TextField
          id={`fresh-${node.id}`}
          label="Ignore readings older than"
          type="number"
          unit="seconds"
          min={1}
          max={86400}
          value={binding.fresh_seconds}
          help={hint && <span role={warning ? "status" : undefined} className={warning ? "text-warning" : undefined}>{hint}</span>}
          onChange={(e) =>
            onChange({
              ...graph,
              bindings: graph.bindings.map((b) =>
                b.role === binding.role
                  ? { ...b, fresh_seconds: Number(e.target.value) }
                  : b,
              ),
            })
          }
        />
      )}
    </>
  );
}
