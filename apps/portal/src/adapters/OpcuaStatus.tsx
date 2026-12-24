import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { AdapterOpcuaStatus, DeviceAdapter, OpcuaRefusedPoint } from "@iot-os/api-client";
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert";
import { Button } from "@iot-os/ui/components/button";
import { DataTable, type DataColumn } from "@iot-os/ui/components/data-table";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog";
import { RelativeTime } from "@iot-os/ui/components/freshness";
import { Panel, PanelActions, PanelContent, PanelDescription, PanelHeader, PanelTitle } from "@iot-os/ui/components/panel";
import { Status } from "@iot-os/ui/components/status-mark";
import { formatDateTime } from "@iot-os/ui/lib/format";
import { PropertyList } from "@iot-os/ui/templates/entity-page";
import { ShieldAlertIcon } from "lucide-react";
import { toast } from "sonner";
import { RequestError } from "../components/forms";
import { api } from "../lib/api";
import { CertificateFacts } from "./sources/OpcuaConnection";
import { failureTitle } from "./sources/opcua";

const count = (value: number | null | undefined) => (value == null ? "—" : value.toLocaleString());

/**
 * An OPC UA data source's connection at a glance (spec 038 US5, T081): connected or not
 * and since when, the security in use, what this source reads, values in the last hour,
 * certificates to review or about to expire, and the last problems.
 */
export function OpcuaConnectionPanel({
  org,
  adapter,
  status,
  canAccept,
}: {
  org: string;
  adapter: DeviceAdapter;
  status: AdapterOpcuaStatus;
  /** Accepting a certificate needs Device.manage. */
  canAccept: boolean;
}) {
  const { connection, source } = status;
  const pending = connection.pending_server_certificate;
  const shared = connection.data_sources > 1;
  return (
    <Panel>
      <PanelHeader>
        <PanelTitle>Connection</PanelTitle>
        <PanelDescription>
          {connection.name}, {connection.endpoint_url}
          {shared ? `. Shared by ${connection.data_sources} data sources.` : "."}
        </PanelDescription>
        <PanelActions>
          <Status value={connection.state} domain="opcua_connection" />
        </PanelActions>
      </PanelHeader>
      <PanelContent className="flex flex-col gap-4">
        {pending && <CertificateChanged org={org} adapter={adapter} status={status} canAccept={canAccept} />}
        {!pending && connection.status?.reason && connection.state !== "connected" && (
          <Alert variant={connection.state === "stopped" ? "destructive" : "default"}>
            <AlertTitle>{failureTitle(connection.status.reason)}</AlertTitle>
            <AlertDescription className="flex flex-col gap-1">
              {connection.status.message && <span>{connection.status.message}</span>}
              {connection.status.fix && <span className="font-medium">{connection.status.fix}</span>}
            </AlertDescription>
          </Alert>
        )}
        {connection.certificate_notices.map((notice) => (
          <Alert key={notice.certificate}>
            <ShieldAlertIcon />
            <AlertTitle>
              {notice.certificate === "server" ? "The server’s certificate" : "The platform’s certificate"}{" "}
              {Date.parse(notice.expires_at) < Date.now() ? "has expired" : "expires soon"}
            </AlertTitle>
            <AlertDescription>
              {Date.parse(notice.expires_at) < Date.now() ? "It expired on " : "It expires on "}
              {formatDateTime(notice.expires_at)}.{" "}
              {notice.certificate === "server"
                ? "Ask the site to renew it. When the server presents the new one, collecting stops until it is accepted here."
                : "The server will refuse the connection once it expires. Ask your platform operator for a new one."}
            </AlertDescription>
          </Alert>
        ))}
        <PropertyList
          items={[
            {
              label: connection.state === "connected" ? "Connected since" : "Since",
              value: connection.status?.since ? <RelativeTime at={connection.status.since} /> : "—",
            },
            { label: "Security", value: connection.status?.security?.label ?? connection.security_label },
            { label: "Points read", value: count(source.points_read) },
            { label: "Points bad now", value: count(source.points_bad) },
            { label: "Values in the last hour", value: count(source.values_last_hour) },
            ...(shared
              ? [{ label: "All data sources on it", value: `${count(connection.status?.points_read)} points, ${count(connection.status?.values_last_hour)} values in the last hour` }]
              : []),
          ]}
        />
        <Problems problems={connection.status?.problems ?? []} />
      </PanelContent>
    </Panel>
  );
}

/** The server presented a different certificate: collecting stopped until a person accepts it (FR-012). */
function CertificateChanged({ org, adapter, status, canAccept }: { org: string; adapter: DeviceAdapter; status: AdapterOpcuaStatus; canAccept: boolean }) {
  const cache = useQueryClient();
  const [open, setOpen] = useState(false);
  const { connection } = status;
  const pending = connection.pending_server_certificate!;
  const accept = useMutation({
    mutationFn: () => api.acceptServerCertificate(org, connection.uuid, pending.fingerprint),
    onSuccess: async () => {
      setOpen(false);
      toast.success(status.connection.data_sources > 1 ? "Certificate trusted. Collecting starts again on every data source using it." : "Certificate trusted. Collecting starts again.");
      await cache.invalidateQueries({ queryKey: ["adapter", org, adapter.uuid] });
    },
  });
  return (
    <Alert variant="destructive">
      <ShieldAlertIcon />
      <AlertTitle>{connection.server_certificate ? "Server certificate changed" : "Review the server’s certificate"}</AlertTitle>
      <AlertDescription className="flex flex-col gap-3">
        <span>
          {connection.server_certificate
            ? "The server presented a different certificate from the one accepted, so collecting stopped and nothing is sent to it. Check the new fingerprint with the building’s integrator, then accept it to resume."
            : "Check the server’s certificate fingerprint with the building’s integrator before collecting starts."}
        </span>
        {canAccept ? (
          <div>
            <Button size="sm" onClick={() => setOpen(true)}>Review certificate</Button>
          </div>
        ) : (
          <span>Someone who can manage devices accepts it.</span>
        )}
      </AlertDescription>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Review the server’s certificate</DialogTitle>
            <DialogDescription>
              Trust it only when the fingerprint matches the one the site gives you. Accepting it is recorded in the activity log.
            </DialogDescription>
          </DialogHeader>
          <CertificateFacts certificate={pending} />
          {connection.server_certificate && (
            <p className="text-meta text-muted-foreground">
              It replaces the certificate accepted {connection.server_certificate.accepted_at ? <RelativeTime at={connection.server_certificate.accepted_at} /> : "earlier"}, fingerprint{" "}
              <span className="font-mono">{connection.server_certificate.fingerprint.slice(0, 16)}…</span>
            </p>
          )}
          <RequestError error={accept.error} />
          <DialogFooter>
            <Button variant="outline" onClick={() => setOpen(false)}>Cancel</Button>
            <Button disabled={accept.isPending} onClick={() => accept.mutate()}>
              {accept.isPending ? "Trusting…" : "Trust this certificate"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Alert>
  );
}

function Problems({ problems }: { problems: { at: string; reason: Parameters<typeof failureTitle>[0] }[] }) {
  if (!problems.length) return <p className="text-body text-muted-foreground">No problems so far.</p>;
  return (
    <div className="flex flex-col gap-2">
      <h3 className="text-heading">Last problems</h3>
      <ul className="flex flex-col divide-y rounded-box border text-body">
        {problems.map((p, i) => (
          <li key={`${p.at}-${i}`} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 px-3 py-2">
            <span>{failureTitle(p.reason)}</span>
            <span className="text-meta text-muted-foreground">
              <RelativeTime at={p.at} />
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}

/**
 * Points the server refuses this data source (FR-036), by equipment and reading with the
 * server's reason. The rest are collected; refused points are tried again at each reconnection.
 */
export function RefusedPoints({ adapter, rows }: { adapter: DeviceAdapter; rows: OpcuaRefusedPoint[] }) {
  const map = adapter.source.type === "opcua" ? adapter.source.point_map : null;
  const equipment = new Map((map?.equipment ?? []).map((e) => [e.source_id, e.display_name]));
  const readings = new Map((map?.readings ?? []).map((r) => [r.key, r.name]));
  const columns: DataColumn<OpcuaRefusedPoint>[] = [
    {
      id: "equipment",
      header: "Equipment",
      cell: (r) => (
        <span className="flex flex-col">
          <span className="font-medium">{equipment.get(r.source_id) || r.source_id.split("/").pop()}</span>
          <span className="text-meta text-muted-foreground">{r.source_id.split("/").slice(0, -1).join(" / ")}</span>
        </span>
      ),
      value: (r) => equipment.get(r.source_id) || r.source_id,
      sortable: true,
      searchable: true,
      mobile: "title",
    },
    { id: "reading", header: "Reading", cell: (r) => readings.get(r.key) ?? r.key, value: (r) => readings.get(r.key) ?? r.key, sortable: true, searchable: true },
    {
      id: "reason",
      header: "Server’s reason",
      cell: (r) => (
        <span className="flex flex-col">
          <span>{r.reason}</span>
          {r.polled && <span className="text-meta text-muted-foreground">Read on the rhythm instead</span>}
        </span>
      ),
      value: (r) => r.reason,
      searchable: true,
    },
    { id: "first_seen", header: "Since", cell: (r) => <RelativeTime at={r.first_seen} />, value: (r) => r.first_seen, sortable: true },
  ];
  return (
    <Panel>
      <PanelHeader>
        <PanelTitle>Points the server refuses</PanelTitle>
        <PanelDescription>The rest are collected. These are tried again each time the connection is made.</PanelDescription>
      </PanelHeader>
      <PanelContent>
        <DataTable
          id="opcua-refused"
          label="Refused points"
          noun={["refused point", "refused points"]}
          rows={rows}
          rowKey={(r) => `${r.source_id}|${r.key}`}
          rowLabel={(r) => `${equipment.get(r.source_id) || r.source_id} ${readings.get(r.key) ?? r.key}`}
          columns={columns}
          empty="The server accepts every point."
        />
      </PanelContent>
    </Panel>
  );
}
