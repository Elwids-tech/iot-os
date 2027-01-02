import { Link, Navigate } from "react-router-dom";
import { Button } from "@iot-os/ui/components/button";
import { ColorMark } from "@iot-os/ui/components/color-mark";
import { EmptyState } from "@iot-os/ui/components/empty-state";
import { Label } from "@iot-os/ui/components/label";
import { PageHeader } from "@iot-os/ui/components/page-header";
import { Panel } from "@iot-os/ui/components/panel";
import { PhoneList } from "@iot-os/ui/components/phone-list";
import { StatusMark } from "@iot-os/ui/components/status-mark";
import { Switch } from "@iot-os/ui/components/switch";
import { useIsMobile } from "@iot-os/ui/hooks/use-mobile";
import { useNow } from "@iot-os/ui/hooks/use-now";
import { formatAge } from "@iot-os/ui/lib/format";
import { statusOf } from "@iot-os/ui/lib/status";
import { BellIcon, BellRingIcon, ChevronRightIcon } from "lucide-react";
import { DeviceEmpty, useDeviceOrganization } from "../devices/shared";
import { usePushOffer } from "../pwa/usePush";
import { useAlertBell } from "./bell/AlertBellProvider";
import { notificationNames } from "./bell/model";
import { useNotifications } from "./bell/useNotifications";
import { byDay, dayOf } from "./model";
import { clock } from "./shared";

/**
 * What the bell lists on a computer, as a phone's page (spec 056, FR-018): every alert this
 * person was told about in the last 90 days with its clears, the sound, and where to choose
 * what reaches them.
 */
export function ToldPage() {
  const { org, capabilities, query: organization } = useDeviceOrganization();
  const phone = useIsMobile();
  const now = useNow();
  const bell = useAlertBell();
  const { list, notifications, markRead } = useNotifications(org, phone && Boolean(bell));
  const push = usePushOffer(bell?.userId, phone && Boolean(bell));
  const alerts = `/organizations/${org}/alerts`;
  // A computer has the bell in every page's header.
  if (!phone) return <Navigate replace to={alerts} />;
  const newest = notifications[0];
  const days = byDay(notifications, (item) => item.occurred_at, now);
  return (
    <>
      <PageHeader
        title="What I was told"
        back={{ to: alerts, label: "Alerts" }}
        actions={
          <Button
            variant="ghost"
            size="sm"
            disabled={!newest || !bell?.summary?.unread}
            onClick={() => newest && markRead({ up_to: newest.id }, (id) => id <= newest.id)}
          >
            Mark all read
          </Button>
        }
      />
      <div className="flex min-w-0 flex-1 flex-col gap-3 px-4 pt-1 pb-4">
        {!organization.isPending && !capabilities.view ? (
          <DeviceEmpty title="Alerts unavailable" description="You need device viewing access in this organization." />
        ) : (
          <>
            {bell && (
              <Panel className="divide-y">
                <Label htmlFor="told-sound" className="flex min-h-12 items-center justify-between gap-3 px-3.5 py-2 text-body font-normal">
                  Sound for new alerts on this device
                  <Switch id="told-sound" checked={bell.sound} onCheckedChange={bell.setSound} />
                </Label>
                <Link
                  to={`/organizations/${org}/settings/my-notifications`}
                  className="flex min-h-12 items-center justify-between gap-3 px-3.5 py-2 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                >
                  My notifications
                  <ChevronRightIcon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                </Link>
                {push.offered && push.supported && (
                  <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-3.5 py-2">
                    Be told when the app is closed
                    <Button variant="outline" size="sm" disabled={push.pending} onClick={push.turnOn}>
                      <BellRingIcon data-icon="inline-start" />
                      {push.pending ? "Turning on…" : "Turn on push"}
                    </Button>
                  </div>
                )}
              </Panel>
            )}
            <PhoneList
              label="What I was told"
              noun={["notification", "notifications"]}
              error={
                list.isError && !list.data ? (
                  <p className="text-body text-muted-foreground">Notifications could not load. They will retry while this page is open.</p>
                ) : undefined
              }
              sections={
                list.data
                  ? days.map((day, index) => ({
                      id: day.title,
                      title: day.title,
                      rows: day.rows,
                      ...(index === days.length - 1 && {
                        hasMore: list.hasNextPage,
                        loadingMore: list.isFetchingNextPage,
                        onMore: () => void list.fetchNextPage(),
                      }),
                    }))
                  : [{ id: "loading", rows: undefined }]
              }
              rowKey={(item) => item.id}
              rowHref={(item) => `${alerts}/${item.alert.uuid}`}
              row={(item) => {
                const { title, device } = notificationNames(item);
                const status = statusOf(item.transition, "alert");
                const today = dayOf(item.occurred_at, now) === "Today";
                return {
                  title,
                  lead: (
                    <StatusMark tone={status.tone}>
                      <span className="sr-only">{status.label}</span>
                    </StatusMark>
                  ),
                  lines: [
                    device,
                    [status.label, item.transition === "activated" && (item.alert.condition === "active" ? "still active" : "cleared since")]
                      .filter(Boolean)
                      .join(", "),
                  ].filter(Boolean),
                  end: (
                    // Words, so a tap on them opens the row like the rest of it.
                    <span className="pointer-events-none flex items-center gap-2 pr-1.5 text-meta text-muted-foreground tabular-nums">
                      {today ? `${formatAge(item.occurred_at, now)} ago` : clock(item.occurred_at)}
                      {!item.read_at && (
                        <>
                          <ColorMark className="size-2 bg-primary" />
                          <span className="sr-only">Unread</span>
                        </>
                      )}
                    </span>
                  ),
                };
              }}
              empty={
                <EmptyState
                  inset
                  icon={<BellIcon />}
                  title="No alert notifications"
                  description={
                    bell?.manage
                      ? "Alerts appear here when an automation lists you as a recipient."
                      : "Alerts appear here when an automation lists you as a recipient. Ask someone who manages automations to add you."
                  }
                  action={
                    bell?.manage && (
                      <Button asChild variant="outline" size="sm">
                        <Link to={`/organizations/${org}/settings/notifications`}>Choose recipients</Link>
                      </Button>
                    )
                  }
                />
              }
            >
              {notifications.length > 0 && !list.hasNextPage && (
                <p className="text-center text-meta text-muted-foreground">The last 90 days</p>
              )}
            </PhoneList>
          </>
        )}
      </div>
    </>
  );
}
