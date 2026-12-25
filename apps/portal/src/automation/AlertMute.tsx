import { useMutation, useQueryClient } from "@tanstack/react-query";
import { BellIcon, BellOffIcon } from "lucide-react";
import { useNavigate } from "react-router-dom";
import { toast } from "sonner";
import { ApiError, type AlertMute } from "@iot-os/api-client";
import { Button } from "@iot-os/ui/components/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@iot-os/ui/components/dropdown-menu";
import type { NodeExtra } from "@iot-os/workflow-editor";
import { errorMessage } from "../components/forms";
import { api } from "../lib/api";
import { muteLabel, muteTimes } from "./alert-mute";

type Target = { org: string; workflowId: string; mute: AlertMute | null };

/** The bell on an automation's alert node, and the line that says it is muted. Everybody sees the line. */
export function alertNodeExtras({ canMute, ...target }: Target & { canMute: boolean }): NodeExtra {
  return {
    control: canMute ? <AlertMuteMenu {...target} /> : undefined,
    note: target.mute ? (
      <>
        <BellOffIcon className="size-3 shrink-0" aria-hidden="true" />
        {muteLabel(target.mute.muted_until, "Muted")}
      </>
    ) : undefined,
  };
}

/** A conflict here is an archived automation, which the API says; there is no form that another change could affect. */
function refusal(error: unknown): string {
  const said = error instanceof ApiError && error.status === 409 ? (error.payload as { message?: string } | null)?.message : undefined;
  return said ?? errorMessage(error);
}

/** Mutes the automation's alert at once: it saves and activates nothing, and leaves unsaved edits alone (spec 047). */
function AlertMuteMenu({ org, workflowId, mute }: Target) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const change = useMutation({
    mutationFn: (to: { minutes?: number } | null) => api.muteWorkflowAlert(org, workflowId, to),
    onSuccess: async (now) => {
      toast.success(now ? `${muteLabel(now.muted_until)}. Nobody is notified; its other actions keep running.` : "Alert unmuted.");
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["automation", org, workflowId] }),
        queryClient.invalidateQueries({ queryKey: ["automation-directory", org] }),
      ]);
    },
    onError: (error) => toast.error(refusal(error)),
  });
  const Icon = mute ? BellOffIcon : BellIcon;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon-xs"
          disabled={change.isPending}
          aria-label={mute ? `${muteLabel(mute.muted_until)}. Change` : "Mute this alert"}
          title={mute ? "Change or end the mute" : "Mute this alert"}
        >
          <Icon />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-64">
        <DropdownMenuLabel>{mute ? "Alert muted" : "Mute this alert"}</DropdownMenuLabel>
        <p className="px-1.5 pb-1.5 text-meta text-muted-foreground">
          Nobody gets an email, a push or a bell notification. The alert still shows under Alerts, and the automation’s other actions keep running.
        </p>
        {mute && (
          <>
            <DropdownMenuItem onSelect={() => change.mutate(null)}>Unmute</DropdownMenuItem>
            <DropdownMenuSeparator />
          </>
        )}
        <DropdownMenuGroup>
          {muteTimes.map(({ label, minutes }) => (
            <DropdownMenuItem key={label} onSelect={() => change.mutate(minutes ? { minutes } : {})}>
              {label}
            </DropdownMenuItem>
          ))}
        </DropdownMenuGroup>
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => navigate(`/organizations/${org}/settings/notifications/${workflowId}`)}>
          Choose who is notified
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
