import { useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { BellIcon, BellRingIcon } from "lucide-react";
import { toast } from "sonner";
import type { AlertNotificationPage } from "@iot-os/api-client";
import { Button } from "@iot-os/ui/components/button";
import { EmptyState } from "@iot-os/ui/components/empty-state";
import { Label } from "@iot-os/ui/components/label";
import { NotificationBell, type NotificationBellItem } from "@iot-os/ui/components/notification-bell";
import { Switch } from "@iot-os/ui/components/switch";
import { errorMessage } from "../../components/forms";
import { api } from "../../lib/api";
import { usePushOffer } from "../../pwa/usePush";
import { useAlertBell } from "./AlertBellProvider";
import { refreshAlerts } from "../shared";
import { alertBellKeys, canAcknowledge, conditionNow, notificationNames } from "./model";
import { useNotifications } from "./useNotifications";

/**
 * The alert bell in every page header (spec 022): the alerts this person received as
 * a recipient in this organization. The list loads only while open.
 */
export function AlertBell() {
  const bell = useAlertBell();
  const cache = useQueryClient();
  const [open, setOpen] = useState(false);
  const org = bell?.org ?? "";
  // Push on this browser (spec 033, FR-017): offered here until this browser has a device.
  const user = bell?.userId;
  const push = usePushOffer(user, Boolean(bell) && open);
  const { list, notifications, markRead } = useNotifications(org, Boolean(bell) && open);
  const acknowledge = useMutation({
    mutationFn: (uuid: string) => api.acknowledgeAlert(org, uuid),
    onSuccess: (alert) => {
      cache.setQueryData<InfiniteData<AlertNotificationPage>>(alertBellKeys.list(org), (pages) =>
        pages && {
          ...pages,
          pages: pages.pages.map((page) => ({
            ...page,
            data: page.data.map((item) =>
              item.alert.uuid === alert.uuid ? { ...item, alert: { ...item.alert, acknowledged_at: alert.acknowledged_at } } : item,
            ),
          })),
        },
      );
      const told = new Set(notifications.filter((item) => item.alert.uuid === alert.uuid).map((item) => item.id));
      markRead({ alert_uuid: alert.uuid }, (id) => told.has(id));
      toast.success("Alert acknowledged.");
      // The same alert may be open behind the bell, in the list, its page or a dashboard.
      void refreshAlerts(cache, org);
      void cache.invalidateQueries({ queryKey: ["dashboard-alerts", org] });
    },
    onError: (error) => toast.error(errorMessage(error)),
  });
  if (!bell) return null;

  const items: NotificationBellItem[] = notifications.map((item) => ({
    id: item.id,
    title: notificationNames(item).title,
    description: notificationNames(item).device,
    status: item.transition,
    domain: "alert",
    detail: conditionNow(item),
    time: item.occurred_at,
    to: `/organizations/${org}/alerts/${item.alert.uuid}`,
    unread: !item.read_at,
    action: canAcknowledge(item) && (
      <Button
        variant="outline"
        size="xs"
        aria-label={`Acknowledge ${notificationNames(item).title}`}
        disabled={acknowledge.isPending && acknowledge.variables === item.alert.uuid}
        onClick={() => acknowledge.mutate(item.alert.uuid)}
      >
        Acknowledge
      </Button>
    ),
  }));
  const newest = notifications[0];
  const unread = bell.summary?.unread;

  return (
    <NotificationBell
      count={unread}
      open={open}
      onOpenChange={setOpen}
      items={items}
      loading={list.isPending}
      error={list.isError && !list.data ? "Notifications could not load. They will retry while this list is open." : undefined}
      hasOlder={list.hasNextPage}
      loadingOlder={list.isFetchingNextPage}
      onShowOlder={() => void list.fetchNextPage()}
      onSelect={(item) => item.unread && markRead({ ids: [item.id] }, (id) => id === item.id)}
      actions={
        <Button
          variant="ghost"
          size="xs"
          disabled={!newest || !unread}
          onClick={() => newest && markRead({ up_to: newest.id }, (id) => id <= newest.id)}
        >
          Mark all read
        </Button>
      }
      toolbar={
        <div className="flex items-center justify-between gap-2 text-meta">
          <Label htmlFor="alert-bell-sound" className="font-normal">Sound for new alerts in this browser</Label>
          <Switch id="alert-bell-sound" size="sm" checked={bell.sound} onCheckedChange={bell.setSound} />
        </div>
      }
      empty={
        <EmptyState
          inset
          icon={<BellIcon />}
          title="No alert notifications"
          description={
            bell.manage
              ? "Alerts appear here when an automation lists you as a recipient."
              : "Alerts appear here when an automation lists you as a recipient. Ask someone who manages automations to add you."
          }
          action={
            bell.manage ? (
              <Button asChild variant="outline" size="sm">
                <Link to={`/organizations/${org}/settings/notifications`} onClick={() => setOpen(false)}>
                  Choose recipients
                </Link>
              </Button>
            ) : undefined
          }
        />
      }
      footer={
        <>
          <Link to={`/organizations/${org}/alerts`} onClick={() => setOpen(false)} className="text-primary underline-offset-4 hover:underline">
            All alerts
          </Link>
          {push.offered &&
            (push.supported ? (
              <Button variant="outline" size="xs" disabled={push.pending} onClick={push.turnOn}>
                <BellRingIcon data-icon="inline-start" />
                {push.pending ? "Turning on…" : "Turn on push on this device"}
              </Button>
            ) : (
              <Link
                to={`/organizations/${org}/settings/my-notifications`}
                onClick={() => setOpen(false)}
                className="text-primary underline-offset-4 hover:underline"
              >
                Get alerts on your phone
              </Link>
            ))}
        </>
      }
    />
  );
}
