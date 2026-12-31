import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BellIcon, MailXIcon } from "lucide-react";
import {
  ApiError,
  type NotificationLevel,
  type NotificationPreferences,
  type NotificationSource,
} from "@iot-os/api-client";
import { Alert, AlertDescription, AlertTitle } from "@iot-os/ui/components/alert";
import { Badge } from "@iot-os/ui/components/badge";
import { Button } from "@iot-os/ui/components/button";
import { FieldTitle } from "@iot-os/ui/components/field";
import {
  Panel,
  PanelActions,
  PanelContent,
  PanelDescription,
  PanelHeader,
  PanelTitle,
} from "@iot-os/ui/components/panel";
import { SwitchField } from "@iot-os/ui/components/form-fields";
import { Skeleton } from "@iot-os/ui/components/skeleton";
import { StatusMark } from "@iot-os/ui/components/status-mark";
import { Switch } from "@iot-os/ui/components/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@iot-os/ui/components/table";
import { api } from "../lib/api";
import { RequestError } from "../components/forms";

export const sources: Record<NotificationSource, { label: string; description: string }> = {
  workflow: { label: "Workflow alerts", description: "Device and automation conditions in your organizations." },
  service: { label: "Service monitoring", description: "Grafana / Prometheus service, resource, and log alerts." },
  watchdog: { label: "Host watchdog", description: "Independent checks of the application host, API, and MQTT." },
};
export const levels: NotificationLevel[] = ["critical", "warning", "info", "recovery"];
/** "recovery" stays the stored key; people read it as the alert clearing. */
export const labels: Record<NotificationLevel, string> = {
  critical: "Critical",
  warning: "Warning",
  info: "Information",
  recovery: "Cleared",
};
export const variants = { critical: "destructive", warning: "warning", info: "info", recovery: "success" } as const;
export const tones = { critical: "critical", warning: "warning", info: "info", recovery: "good" } as const;
const preferenceKey = ["notification-preferences"];

/** Personal email preferences across all organizations, saved on every change. */
export function EmailPreferences() {
  const cache = useQueryClient();
  const prefs = useQuery({ queryKey: preferenceKey, queryFn: () => api.notificationPreferences() });
  const save = useMutation({
    mutationFn: (next: NotificationPreferences) => api.updateNotificationPreferences(next),
    onSuccess: (data) => cache.setQueryData(preferenceKey, data),
    onError: (error) => {
      if (error instanceof ApiError && error.status === 409)
        void cache.invalidateQueries({ queryKey: preferenceKey });
    },
  });
  const data = prefs.data;
  return (
    <>
      <RequestError error={prefs.error ?? save.error} />
      {data && (
        <Alert>
          <BellIcon />
          <AlertTitle>
            {data.email_enabled ? "Email delivery follows your preferences" : "All alert emails are off"}
          </AlertTitle>
          <AlertDescription>
            {data.email_enabled
              ? "Choose which alerts reach your inbox below. Alerts and the event log are always available here."
              : "Workflow, service monitoring, watchdog and support ticket emails are muted. Alerts and the event log continue to record them."}
            {save.isPending && <span role="status"> Saving…</span>}
          </AlertDescription>
        </Alert>
      )}
      {prefs.isPending ? (
        <Skeleton className="h-64 w-full" />
      ) : (
        data && (
          <Panel>
            <PanelHeader>
              <PanelTitle>Alert emails</PanelTitle>
              <PanelDescription>
                These settings apply to your account across all organizations. Changes save immediately.
              </PanelDescription>
              <PanelActions>
                <Button
                  variant="outline"
                  disabled={save.isPending || !data.email_enabled}
                  onClick={() => save.mutate({ ...data, email_enabled: false })}
                >
                  <MailXIcon data-icon="inline-start" />
                  Turn off all emails
                </Button>
              </PanelActions>
            </PanelHeader>
            <PanelContent className="flex flex-col gap-6">
              <SwitchField
                align="end"
                id="all-alert-emails"
                label="Allow alert emails"
                description="The master switch overrides every email subscription, including queued alert emails."
                checked={data.email_enabled}
                disabled={save.isPending}
                onCheckedChange={(email_enabled) => save.mutate({ ...data, email_enabled })}
              />
              <Table aria-label="Notification preferences grid">
                <TableHeader>
                  <TableRow>
                    <TableHead>Alert type</TableHead>
                    {levels.map((level) => (
                      <TableHead key={level} className="text-center">
                        <Badge variant={variants[level]}>{labels[level]}</Badge>
                      </TableHead>
                    ))}
                    <TableHead className="text-center">In app</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(Object.keys(sources) as NotificationSource[]).map((source) => {
                    const available = source === "workflow" || data.operations_access;
                    return (
                      <TableRow key={source}>
                        <TableCell className="min-w-52 whitespace-normal">
                          <FieldTitle>{sources[source].label}</FieldTitle>
                          <p className="mt-1 text-meta text-muted-foreground">{sources[source].description}</p>
                          {!available && (
                            <p className="mt-1 text-meta text-muted-foreground">Platform operator access required.</p>
                          )}
                        </TableCell>
                        {levels.map((level) => (
                          <TableCell key={level} className="text-center">
                            <Switch
                              aria-label={`${sources[source].label}: ${labels[level]} emails`}
                              checked={data.grid[source][level]}
                              disabled={save.isPending || !available}
                              onCheckedChange={(enabled) =>
                                save.mutate({
                                  ...data,
                                  grid: { ...data.grid, [source]: { ...data.grid[source], [level]: enabled } },
                                })
                              }
                            />
                          </TableCell>
                        ))}
                        <TableCell className="text-center">
                          <StatusMark tone={available ? "good" : "muted"}>
                            {available ? "Always on" : "Restricted"}
                          </StatusMark>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
              <p className="text-body text-muted-foreground">
                Email choices are retained while the master switch is off. Workflow emails also require the
                workflow to list you as a recipient in Settings → Notifications. Password reset and account
                invitation emails are separate.
              </p>
              <p className="text-meta text-muted-foreground">
                The independent watchdog refreshes these settings every minute and uses its last saved settings
                during an outage.
              </p>
            </PanelContent>
          </Panel>
        )
      )}
      {data && (
        <Panel>
          <PanelHeader>
            <PanelTitle>Support ticket emails</PanelTitle>
            <PanelDescription>
              Replies and status changes on tickets you filed or were tagged on
              {data.operations_access ? ", and new tickets and replies for the platform team" : ""}.
            </PanelDescription>
          </PanelHeader>
          <PanelContent>
            <SwitchField
              align="end"
              id="support-ticket-emails"
              label="Email me about support tickets"
              description={
                data.email_enabled
                  ? "You can always read tickets under Support."
                  : "Off while all emails are turned off above."
              }
              checked={data.email_enabled && data.ticket_email !== false}
              disabled={save.isPending || !data.email_enabled}
              onCheckedChange={(ticket_email) => save.mutate({ ...data, ticket_email })}
            />
          </PanelContent>
        </Panel>
      )}
      {data && (
        <Panel>
          <PanelHeader>
            <PanelTitle>Report emails</PanelTitle>
            <PanelDescription>
              When a report you scheduled is ready to review, still waits after three days, or is no longer prepared.
            </PanelDescription>
          </PanelHeader>
          <PanelContent>
            <SwitchField
              align="end"
              id="report-emails"
              label="Email me about scheduled reports"
              description={
                data.email_enabled ? "Reports are prepared either way." : "Off while all emails are turned off above."
              }
              checked={data.email_enabled && data.report_email !== false}
              disabled={save.isPending || !data.email_enabled}
              onCheckedChange={(report_email) => save.mutate({ ...data, report_email })}
            />
          </PanelContent>
        </Panel>
      )}
    </>
  );
}
