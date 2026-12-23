import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import type { AssistantNamedThing } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Popover, PopoverContent, PopoverTrigger } from "@iot-os/ui/components/popover"
import { SearchableSelect } from "@iot-os/ui/components/searchable-select"
import { AtSignIcon, EyeIcon, EyeOffIcon, XIcon } from "lucide-react"
import { api } from "../lib/api"
import { filterKey, inWords, kindName, MENTION_LIMIT, RANGE_KEY, thingKey, type PageView } from "./pageContext"
import { useAssistant } from "./session"

type Part = { key: string; kind: string; name: string }

function partsOf(view: PageView): Part[] {
  return [
    ...(view.item ? [{ key: thingKey(view.item), kind: kindName(view.item), name: view.item.name }] : []),
    ...(view.selected ?? []).map((thing) => ({ key: thingKey(thing), kind: `${kindName(thing)}, ticked`, name: thing.name })),
    ...(view.range ? [{ key: RANGE_KEY, kind: "Period", name: view.range.label }] : []),
    ...Object.entries(view.filters ?? {}).map(([name, value]) => ({ key: filterKey(name), kind: `Filter: ${name}`, name: value })),
  ]
}

/** What the assistant sees of the page, in words, with the way to leave a part out or stop it (FR-010). */
export function PageContextBar() {
  const { fullPage, availability, sharing, share, seen, leaveOut, about, busy } = useAssistant()
  if (fullPage || !availability?.enabled) return null
  if (!sharing)
    return (
      <div className="flex items-center gap-1.5 text-meta text-muted-foreground">
        <EyeOffIcon className="size-3.5 shrink-0" />
        <span>Not sharing this page.</span>
        <Button type="button" variant="link" size="sm" className="h-auto px-0 text-meta" disabled={busy} onClick={() => void share(true)}>
          Share this page
        </Button>
      </div>
    )
  // The item the message is about stands in the message box already.
  const view = seen.item && seen.item.uuid === about?.uuid ? { ...seen, item: undefined } : seen
  const words = inWords(view)
  const parts = partsOf(view)
  const over = (view.selected?.length ?? 0) - 20
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="h-auto min-h-6 max-w-full justify-start gap-1.5 self-start px-1 py-0.5 text-left text-meta font-normal text-muted-foreground"
        >
          <EyeIcon className="size-3.5 shrink-0" />
          <span className="min-w-0 truncate">{words ? `Sees ${words}` : "Sees which page you are on"}</span>
        </Button>
      </PopoverTrigger>
      <PopoverContent align="start" side="top" className="flex w-80 max-w-[calc(100vw-2rem)] flex-col gap-3" aria-label="What the assistant sees">
        <div className="flex flex-col gap-1">
          <h3 className="text-heading">What the assistant sees</h3>
          <p className="text-meta text-muted-foreground">
            It goes with your messages in this conversation. What you type into forms is never included.
          </p>
        </div>
        {parts.length > 0 ? (
          <ul className="flex max-h-60 flex-col overflow-y-auto">
            {parts.map((part) => (
              <li key={part.key} className="flex items-center gap-2 border-b py-1 last:border-0">
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-body" title={part.name}>{part.name}</span>
                  <span className="block text-meta text-muted-foreground">{part.kind}</span>
                </span>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={`Leave out ${part.name}`}
                  title="Leave out"
                  onClick={() => leaveOut(part.key)}
                >
                  <XIcon />
                </Button>
              </li>
            ))}
          </ul>
        ) : (
          <p className="text-body text-muted-foreground">Only which page you are on.</p>
        )}
        {over > 0 && (
          <p className="text-meta text-muted-foreground">
            It takes the first 20 ticked items; the other {over} are counted but not named.
          </p>
        )}
        <Button type="button" variant="outline" size="sm" className="self-start" disabled={busy} onClick={() => void share(false)}>
          Stop sharing this page
        </Button>
      </PopoverContent>
    </Popover>
  )
}

const option = (thing: AssistantNamedThing) => ({ value: thingKey(thing), label: `${thing.name} · ${kindName(thing)}`, thing })

/** Adds a device, place or dashboard to the message by searching for it (FR-011). */
export function AddToMessage() {
  const { org, draft, mention, availability } = useAssistant()
  const [open, setOpen] = useState(false)
  const [search, setSearch] = useState("")
  const words = search.trim()
  // Someone who may not see one kind still finds the others.
  const found = useQuery({
    queryKey: ["assistant-mention", org, words],
    enabled: open,
    queryFn: async () => {
      const [devices, places, dashboards] = await Promise.allSettled([
        api.devices(org, { search: words, lifecycle: "current", per_page: 10 }),
        words ? api.searchEntities(org, words) : api.entities(org),
        api.dashboards(org),
      ])
      const wanted = words.toLowerCase()
      return [
        ...(devices.status === "fulfilled" ? devices.value.data.map(({ uuid, name }) => option({ kind: "device", uuid, name })) : []),
        ...(places.status === "fulfilled" ? places.value.data.slice(0, 10).map(({ uuid, name }) => option({ kind: "entity", uuid, name })) : []),
        ...(dashboards.status === "fulfilled"
          ? dashboards.value
              .filter((one) => one.name.toLowerCase().includes(wanted))
              .slice(0, 10)
              .map(({ uuid, name }) => option({ kind: "dashboard", uuid, name }))
          : []),
      ]
    },
  })
  const taken = draft.mentions.map(thingKey)
  const options = (found.data ?? []).filter((one) => !taken.includes(one.value))
  const full = taken.length >= MENTION_LIMIT
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          variant="outline"
          size="icon-sm"
          aria-label="Add a device, place or dashboard"
          title={full ? `At most ${MENTION_LIMIT} with one message` : "Add a device, place or dashboard"}
          disabled={!availability?.enabled || full}
        >
          <AtSignIcon />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="start" side="top" className="w-80 max-w-[calc(100vw-2rem)]" aria-label="Add to the message">
        <SearchableSelect
          label="Device, place or dashboard"
          value=""
          placeholder="Choose what to ask about"
          options={options}
          search={search}
          onSearchChange={setSearch}
          loading={found.isPending}
          onChange={(value) => {
            const chosen = options.find((one) => one.value === value)
            if (chosen) mention(chosen.thing)
            setOpen(false)
          }}
        />
      </PopoverContent>
    </Popover>
  )
}
