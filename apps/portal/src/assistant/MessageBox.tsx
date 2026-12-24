import { useEffect, useId, useImperativeHandle, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode, type Ref } from "react"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { InputGroup, InputGroupTextarea } from "@iot-os/ui/components/input-group"
import { MentionMenu, mentionOptionId } from "@iot-os/ui/components/mention-menu"
import { CpuIcon, IdCardIcon, LayoutDashboardIcon, MapPinIcon, PlugIcon, RouterIcon, WorkflowIcon, type LucideIcon } from "lucide-react"
import { mentionable } from "./mentionable"
import { mayMention, mentionAt, offered, stillNamed, withName, type MentionableGroup } from "./mentions"
import { MENTION_LIMIT, thingKey } from "./pageContext"
import { useAssistant } from "./session"

const icons: Record<MentionableGroup["kind"], LucideIcon> = {
  device: CpuIcon,
  automation: WorkflowIcon,
  dashboard: LayoutDashboardIcon,
  entity: MapPinIcon,
  profile: IdCardIcon,
  gateway: RouterIcon,
  adapter: PlugIcon,
}

export type MessageBoxHandle = {
  focus: () => void
  /** Begins a name at the caret, as typing "@" does. */
  mention: () => void
}

/** Where the message is written. "@" offers what the person can name in it (FR-011). */
export function MessageBox({ ref, placeholder, rows, onSend, children }: { ref: Ref<MessageBoxHandle>; placeholder: string; rows: number; onSend: () => void; children: ReactNode }) {
  const { org, draft, updateDraft, mention } = useAssistant()
  const menu = useId()
  const box = useRef<HTMLTextAreaElement>(null)
  // Behind the text until the person puts it somewhere.
  const [caret, setCaret] = useState(Infinity)
  const [focused, setFocused] = useState(false)
  /** The "@" whose list the person closed. */
  const [closed, setClosed] = useState<number | null>(null)
  const [active, setActive] = useState<string | null>(null)
  // The caret after a change made here, set once the text is in the box.
  const next = useRef<number | null>(null)
  useLayoutEffect(() => {
    if (next.current === null) return
    box.current?.focus()
    box.current?.setSelectionRange(next.current, next.current)
    next.current = null
  }, [draft.text])

  const at = mentionAt(draft.text, caret, draft.mentions)
  useEffect(() => {
    if (!at) setClosed(null)
  }, [!at])
  const naming = focused && at !== null && closed !== at.start
  const query = at?.query ?? ""
  const [words, setWords] = useState("")
  useEffect(() => {
    if (!naming) return
    const timer = setTimeout(() => setWords(query.trim()), 120)
    return () => clearTimeout(timer)
  }, [naming, query])

  const full = !mayMention(draft.mentions)
  const found = useQuery({
    queryKey: ["assistant-mention", org, words],
    queryFn: () => mentionable(org, words),
    enabled: naming && !full,
    placeholderData: keepPreviousData,
    staleTime: 15000,
  })
  const looking = found.isPending || found.isPlaceholderData || words !== query.trim()
  const groups = naming && !full ? offered(found.data ?? [], query, looking, draft.mentions) : []
  const things = groups.flatMap((group) => group.things)
  // Words after "@" that name nothing are the message going on.
  const open = naming && (things.length > 0 || looking || full || !/\s/.test(query.trim()))
  const chosen = things.find((thing) => thingKey(thing) === active) ?? things[0]
  const on = chosen ? thingKey(chosen) : null

  // Enter before the names are there takes the first one once they are.
  const [hurried, setHurried] = useState(false)
  useEffect(() => {
    if (!hurried || (open && looking)) return
    setHurried(false)
    if (open && on) pick(on)
  }, [hurried, open, looking, on])

  function pick(key: string) {
    const thing = things.find((one) => thingKey(one) === key)
    if (!thing || !at) return
    const { kind, uuid, name } = thing
    const written = withName(draft.text, at.start, caret, name)
    next.current = written.caret
    setCaret(written.caret)
    setActive(null)
    mention({ kind, uuid, name })
    updateDraft({ text: written.text })
  }
  useImperativeHandle(ref, () => ({
    focus: () => box.current?.focus(),
    mention: () => {
      const from = Math.min(caret, draft.text.length)
      const before = draft.text.slice(0, from)
      const mark = !before || /\s$/.test(before) ? "@" : " @"
      next.current = from + mark.length
      setCaret(from + mark.length)
      setClosed(null)
      setFocused(true)
      updateDraft({ text: before + mark + draft.text.slice(from) })
    },
  }))

  function keys(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.nativeEvent.isComposing) return
    setHurried(false)
    if (open) {
      const move = { ArrowDown: 1, ArrowUp: -1 }[event.key]
      if (move && things.length) {
        event.preventDefault()
        setActive(thingKey(things[(things.findIndex((one) => thingKey(one) === on) + move + things.length) % things.length]))
        return
      }
      if (event.key === "Escape") {
        // It closes the list, and not the panel the box is in.
        event.preventDefault()
        event.stopPropagation()
        event.nativeEvent.stopImmediatePropagation()
        setClosed(at.start)
        return
      }
      if ((event.key === "Enter" || event.key === "Tab") && !event.shiftKey && (on || (looking && event.key === "Enter"))) {
        event.preventDefault()
        if (on) pick(on)
        else setHurried(true)
        return
      }
    }
    if (event.key === "Enter" && !event.shiftKey) {
      event.preventDefault()
      onSend()
    }
  }

  const status = full
    ? `At most ${MENTION_LIMIT} with one message.`
    : things.length > 0
      ? undefined
      : looking
        ? "Looking…"
        : query.trim()
          ? "Nothing you can open has that name."
          : "There is nothing to name yet."
  return (
    <MentionMenu
      id={menu}
      open={open}
      label="What to name in the message"
      groups={groups.map((group) => {
        const Icon = icons[group.kind]
        return { label: group.label, options: group.things.map((thing) => ({ id: thingKey(thing), name: thing.name, detail: thing.detail, icon: <Icon /> })) }
      })}
      active={on}
      onActive={setActive}
      onPick={pick}
      onClose={() => at && setClosed(at.start)}
      status={status}
    >
      <InputGroup className="rounded-xl">
        <InputGroupTextarea
          ref={box}
          aria-label="Message the assistant"
          aria-haspopup="listbox"
          aria-autocomplete="list"
          aria-controls={open ? menu : undefined}
          aria-activedescendant={open && on ? mentionOptionId(menu, on) : undefined}
          placeholder={placeholder}
          value={draft.text}
          rows={rows}
          maxLength={8000}
          className="px-3 pt-3"
          onChange={(event) => {
            const text = event.target.value
            setCaret(event.target.selectionStart)
            updateDraft({ text, mentions: stillNamed(draft.mentions, draft.text, text) })
          }}
          onSelect={(event) => setCaret(event.currentTarget.selectionStart)}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
          onKeyDown={keys}
        />
        {children}
      </InputGroup>
    </MentionMenu>
  )
}
