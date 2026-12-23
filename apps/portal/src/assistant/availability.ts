import { useQuery } from "@tanstack/react-query"
import { api } from "../lib/api"

export const availabilityKey = (org: string) => ["assistant", org, "availability"]

/** Whether the assistant answers here, for which kinds of work, and whether it may look up readings. */
export function useAvailability(org: string, enabled = true) {
  return useQuery({
    queryKey: availabilityKey(org),
    queryFn: () => api.assistantAvailability(org),
    enabled,
    staleTime: 60000,
    retry: false,
  })
}
