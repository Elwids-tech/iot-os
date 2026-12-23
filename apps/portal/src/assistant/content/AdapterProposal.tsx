import { cn } from "@iot-os/ui/lib/utils"
import type { DeviceAdapter, OnboardingProposal, PointMap } from "@iot-os/api-client";
import { Alert, AlertDescription } from "@iot-os/ui/components/alert";
import { ActionCard } from "@iot-os/ui/components/action-card";
import { Badge } from "@iot-os/ui/components/badge";
import { Button } from "@iot-os/ui/components/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog";
import { JsonEditor } from "@iot-os/ui/components/json-editor";
import { FileCodeIcon, PlugIcon } from "lucide-react";
import { PointMapProposal, pointMapSummary } from "../../adapters/pointmap/PointMapProposal";
import { evidenceLabel } from "../ProposalReview";
import { WorkLink } from "./WorkLink";

/** An OPC UA source's point map, when a proposal or adapter has one. */
const pointMapOf = (source: unknown): PointMap | null => {
  const s = source as { type?: string; point_map?: PointMap | null } | null | undefined;
  return s?.type === "opcua" && s.point_map ? s.point_map : null;
};
export const SOURCE_LABELS: Record<string, string> = {
  platform: "Devices publish to our broker",
  vendor: "Vendor MQTT broker",
  webhook: "Vendor cloud sends webhooks",
  poll: "Poll a vendor API",
  opcua: "OPC UA server",
};

const proposalTitle = (proposal: OnboardingProposal) =>
  proposal.kind === "reuse"
    ? `Use the adapter “${proposal.adapter_name ?? proposal.name}”`
    : proposal.kind === "create"
      ? `Create the adapter “${proposal.name}”`
      : "Change the adapter draft";
const applyLabel = (proposal: OnboardingProposal) =>
  proposal.kind === "reuse" ? "Use this adapter" : proposal.kind === "create" ? "Create draft" : "Apply to draft";

/** A proposal in the chat: what it changes, with the code and settings one click away. */
export function AdapterProposalCard({
  org,
  proposal,
  disabled,
  blocked,
  onReview,
  onDecide,
  onRenew,
}: {
  org: string;
  proposal: OnboardingProposal;
  /** Turns off both Apply and Dismiss. */
  disabled: boolean;
  /** Why Apply alone is off: unsaved edits on the page, or a draft that moved on since the proposal. */
  blocked: "dirty" | "stale" | null;
  onReview: () => void;
  onDecide: (action: "apply" | "reject") => void;
  /** Makes an outdated change again against the current draft. */
  onRenew: () => void;
}) {
  const sourceType = (proposal.source?.type as string | undefined) ?? null;
  const map = pointMapOf(proposal.source);
  const parts = [
    proposal.code && "Decoder",
    map ? `Point map: ${pointMapSummary(map)}` : proposal.source && "Source settings",
    proposal.fixtures?.length &&
      `${proposal.fixtures.length} test ${proposal.fixtures.length === 1 ? "sample" : "samples"}`,
    proposal.removed_fixtures?.length &&
      `${proposal.removed_fixtures.length} saved ${proposal.removed_fixtures.length === 1 ? "sample" : "samples"} removed`,
  ].filter(Boolean) as string[];
  return (
    <ActionCard
      icon={proposal.kind === "change" ? FileCodeIcon : PlugIcon}
      label="Adapter proposal"
      title={proposalTitle(proposal)}
      description={proposal.summary}
    >
      {(sourceType || parts.length > 0 || proposal.kind === "reuse") && (
        <div className="flex w-full flex-wrap items-center gap-1.5">
          {sourceType && <Badge variant="outline">{SOURCE_LABELS[sourceType] ?? sourceType}</Badge>}
          {parts.map((part) => (
            <Badge key={part} variant="secondary">
              {part}
            </Badge>
          ))}
          {proposal.kind === "reuse" && proposal.adapter_uuid && (
            <WorkLink
              className="text-meta text-primary hover:underline"
              to={`/organizations/${encodeURIComponent(org)}/device-adapters/${encodeURIComponent(proposal.adapter_uuid)}`}
            >
              See the adapter
            </WorkLink>
          )}
        </div>
      )}
      {parts.length > 0 ? (
        <Button size="sm" onClick={onReview}>
          Review
        </Button>
      ) : (
        <Button size="sm" disabled={disabled || blocked !== null} onClick={() => onDecide("apply")}>
          {applyLabel(proposal)}
        </Button>
      )}
      <Button size="sm" variant="ghost" disabled={disabled} onClick={() => onDecide("reject")}>
        Dismiss
      </Button>
      {blocked === "stale" && (
        <>
          <Button size="sm" variant="outline" disabled={disabled} onClick={onRenew}>
            Make it for the current draft
          </Button>
          <p className="w-full text-meta text-muted-foreground">
            The adapter draft changed after this proposal. Make it again for the current draft, or dismiss it.
          </p>
        </>
      )}
    </ActionCard>
  );
}

/** The proposal's code, settings and samples, beside the current draft for a change. */
export function AdapterProposalReview({
  org,
  proposal,
  adapter,
  busy,
  disabled,
  blocked,
  onClose,
  onDecide,
  onRenew,
}: {
  org: string;
  proposal: OnboardingProposal;
  adapter?: DeviceAdapter;
  busy: boolean;
  /** Turns off both Apply and Dismiss. */
  disabled: boolean;
  /** Why Apply alone is off. */
  blocked: "dirty" | "stale" | null;
  onClose: () => void;
  onDecide: (action: "apply" | "reject") => void;
  onRenew: () => void;
}) {
  const change = proposal.kind === "change" && adapter;
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="flex max-h-[92svh] flex-col sm:max-w-5xl">
        <DialogHeader>
          <DialogTitle>{proposalTitle(proposal)}</DialogTitle>
          <DialogDescription>{proposal.summary}</DialogDescription>
        </DialogHeader>
        <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto pr-1">
          {proposal.code && (
            <div className={cn("grid gap-3", change && "lg:grid-cols-2")}>
              {change && <JsonEditor label="Current decoder" language="javascript" value={adapter.code} readOnly />}
              <JsonEditor label="Proposed decoder" language="javascript" value={proposal.code} readOnly />
            </div>
          )}
          {pointMapOf(proposal.source) ? (
            <PointMapProposal map={pointMapOf(proposal.source)!} current={change ? pointMapOf(adapter.source) : null} />
          ) : proposal.source && (
            <div className={cn("grid gap-3", change && "lg:grid-cols-2")}>
              {change && (
                <JsonEditor label="Current source settings" value={JSON.stringify(adapter.source, null, 2)} readOnly />
              )}
              <JsonEditor label="Proposed source settings" value={JSON.stringify(proposal.source, null, 2)} readOnly />
            </div>
          )}
          {proposal.fixtures?.length ? (
            <JsonEditor
              label={`${proposal.fixtures.length} test ${proposal.fixtures.length === 1 ? "sample" : "samples"} to add`}
              value={JSON.stringify(proposal.fixtures, null, 2)}
              readOnly
            />
          ) : null}
          {proposal.removed_fixtures?.length ? (
            <JsonEditor
              label={`${proposal.removed_fixtures.length} saved ${proposal.removed_fixtures.length === 1 ? "sample" : "samples"} to remove`}
              value={JSON.stringify(proposal.removed_fixtures, null, 2)}
              readOnly
            />
          ) : null}
          {proposal.evidence.map((evidence, index) => (
            <p key={index} className="text-meta text-muted-foreground">
              {evidenceLabel(evidence.origin)}
              {evidence.location ? ` · ${evidence.location}` : ""}
              {evidence.note ? ` · ${evidence.note}` : ""}
            </p>
          ))}
          {blocked && (
            <Alert>
              <AlertDescription>
                {blocked === "dirty"
                  ? "Save or discard your edits on the adapter before applying this change."
                  : "The adapter draft changed after this proposal. Make it again for the current draft, or dismiss it."}
              </AlertDescription>
            </Alert>
          )}
          <p className="text-meta text-muted-foreground">
            {pointMapOf(proposal.source) ? (
              "Applying saves a draft. Review it against the server, then deploy it and activate the equipment yourself."
            ) : proposal.kind === "create" ? (
              "Applying creates a draft adapter without credentials. Enter them in its Source tab."
            ) : proposal.kind === "change" ? (
              "Applying saves a new draft revision. Tests and deployment stay with you."
            ) : (
              <>
                Applying points this conversation at{" "}
                <WorkLink className="underline" to={`/organizations/${encodeURIComponent(org)}/device-adapters/${proposal.adapter_uuid}`}>
                  the adapter
                </WorkLink>
                . Nothing changes in it.
              </>
            )}
          </p>
        </div>
        <DialogFooter>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            Keep reviewing later
          </Button>
          <Button variant="outline" disabled={disabled} onClick={() => onDecide("reject")}>
            Dismiss proposal
          </Button>
          {blocked === "stale" && (
            <Button variant="outline" disabled={disabled} onClick={onRenew}>
              Make it for the current draft
            </Button>
          )}
          <Button disabled={disabled || blocked !== null} onClick={() => onDecide("apply")}>
            {applyLabel(proposal)}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
