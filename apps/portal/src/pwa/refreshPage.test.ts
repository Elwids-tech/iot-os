import { QueryClient, QueryObserver } from "@tanstack/react-query"
import { toast } from "sonner"
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { refreshPage } from "./refreshPage"

vi.mock("sonner", () => ({ toast: { error: vi.fn(), dismiss: vi.fn() } }))
let cache: QueryClient
beforeEach(() => {
  cache = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})
afterEach(() => {
  cache.clear()
  vi.clearAllMocks()
})
const show = async (key: string, queryFn: () => Promise<unknown>) => {
  const stop = new QueryObserver(cache, { queryKey: [key], queryFn }).subscribe(() => {})
  await vi.waitFor(() => expect(cache.isFetching()).toBe(0))
  return stop
}

it("asks again for what the page shows, and for nothing else", async () => {
  const shown = vi.fn(async () => 1)
  const left = vi.fn(async () => 1)
  await show("shown", shown)
  ;(await show("left", left))()
  await refreshPage(cache, () => true)
  expect(shown).toHaveBeenCalledTimes(2)
  expect(left).toHaveBeenCalledTimes(1)
  expect(toast.error).not.toHaveBeenCalled()
})

it("says when something kept its old value", async () => {
  const flaky = vi.fn(async () => 1)
  await show("flaky", flaky)
  flaky.mockRejectedValueOnce(new Error("down"))
  await refreshPage(cache, () => true)
  expect(cache.getQueryData(["flaky"])).toBe(1)
  expect(toast.error).toHaveBeenCalledWith("Some of this page could not be refreshed.", { id: "refresh" })
})

it("asks nothing while offline, and says so", async () => {
  const shown = vi.fn(async () => 1)
  await show("shown", shown)
  await refreshPage(cache, () => false)
  expect(shown).toHaveBeenCalledTimes(1)
  expect(toast.error).toHaveBeenCalledWith("You're offline. This is what was loaded last.", { id: "refresh" })
})
