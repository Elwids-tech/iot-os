import { useQuery } from "@tanstack/react-query"
import type { Organization } from "@iot-os/api-client"
import { api } from "../lib/api"

/** What needs attention in the organization. Home, the side menu's counts, the top bar and the phone's menu share one request. */
export const useOverview = (organization?: Organization, wanted = true) =>
  useQuery({
    queryKey: ["overview", organization?.uuid],
    queryFn: () => api.overview(organization?.uuid ?? ""),
    enabled: wanted && Boolean(organization) && organization?.capabilities?.devices?.view !== false,
    refetchInterval: 30000,
  })
