import { useInfiniteQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import type { AlertNotificationPage, AlertNotificationReadInput } from "@iot-os/api-client";
import { api } from "../../lib/api";
import { alertBellKeys } from "./model";

/** What this person was told in the last 90 days, while `enabled`, and marking it read. */
export function useNotifications(org: string, enabled: boolean) {
  const cache = useQueryClient();
  const list = useInfiniteQuery({
    queryKey: alertBellKeys.list(org),
    queryFn: ({ pageParam, signal }) => api.alertNotifications(org, pageParam, signal),
    initialPageParam: 1,
    getNextPageParam: (last: AlertNotificationPage) =>
      last.meta.current_page < last.meta.last_page ? last.meta.current_page + 1 : undefined,
    enabled,
    refetchInterval: enabled ? 15_000 : false,
  });
  const markRead = (input: AlertNotificationReadInput, read: (id: string) => boolean) => {
    const at = new Date().toISOString();
    cache.setQueryData<InfiniteData<AlertNotificationPage>>(alertBellKeys.list(org), (data) =>
      data && {
        ...data,
        pages: data.pages.map((page) => ({
          ...page,
          data: page.data.map((item) => (!item.read_at && read(item.id) ? { ...item, read_at: at } : item)),
        })),
      },
    );
    void api
      .markAlertNotificationsRead(org, input)
      .then((summary) => cache.setQueryData(alertBellKeys.summary(org), summary))
      .catch(() => undefined)
      .finally(() => void cache.invalidateQueries({ queryKey: alertBellKeys.list(org) }));
  };
  return { list, notifications: list.data?.pages.flatMap((page) => page.data) ?? [], markRead };
}
