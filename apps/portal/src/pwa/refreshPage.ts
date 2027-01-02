import type { QueryClient } from "@tanstack/react-query"
import { connection } from "@iot-os/api-client"
import { toast } from "sonner"

/** Long enough for a slow answer, short enough that the mark does not turn for ever. */
const LONGEST = 15_000

/**
 * What pulling a page down does (spec 056, FR-045): asks again for everything the page shows.
 * It keeps what was there when an answer fails, and says so, since old values otherwise
 * look new.
 */
export async function refreshPage(cache: QueryClient, online = () => connection.getSnapshot().state !== "offline") {
  if (!online()) {
    toast.error("You're offline. This is what was loaded last.", { id: "refresh" })
    return
  }
  let late = false
  await Promise.race([
    cache.refetchQueries({ type: "active" }),
    new Promise<void>((done) => setTimeout(() => done(void (late = true)), LONGEST)),
  ])
  const kept = cache.getQueryCache().findAll({ type: "active" }).some(({ state }) => state.status === "error" && state.data !== undefined)
  if (late || kept) toast.error("Some of this page could not be refreshed.", { id: "refresh" })
  else toast.dismiss("refresh")
}
