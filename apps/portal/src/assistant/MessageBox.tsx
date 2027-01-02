import { useEffect, useId, useImperativeHandle, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode, type Ref } from "react"
import { keepPreviousData, useQueries, useQuery } from "@tanstack/react-query"
import { InputGroup } from "@iot-os/ui/components/input-group"
import { MentionTextarea } from "@iot-os/ui/components/mention"
import { MentionMenu, mentionOptionId } from "@iot-os/ui/components/mention-menu"
import { mentionable } from "./mentionable"
import { endOf, follow, looseIn, mayMention, mentionAt, named, offered, plain, tagsIn, withName } from "./mentions"
import { MENTION_LIMIT, thingKey } from "./pageContext"
import { useAssistant } from "./session"
import { thingIcons } from "./things"

export type MessageBoxHandle = {
  focus: () => void
  /** Begins a name at the caret, as typing "@" does. */
  mention: () => void
}

/** Where the message is written. "@" offers what the person can name in it (FR-011). */
export function MessageBox({ ref, placeholder, rows, onSend, children }: { ref: Ref<MessageBoxHandle>; placeholder: string; rows: number; onSend: () => void; children: ReactNode }) {
  const { org, draft, updateDraft } = useAssistant()
  const tags = tagsIn(draft.text, draft.mentions)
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

  const at = mentionAt(draft.text, caret, tags)
  useEffect(() => {
    if (!at) setClosed(null)
  }, [!at])
  // A name ends with the sentence: "Is it @Pump 1?"
  const naming = focused && at !== null && closed !== at.start && plain(at.query) === at.query.trim()
  const query = at?.query ?? ""
  const [words, setWords] = useState("")
  useEffect(() => {
    if (!naming) return
    const timer = setTimeout(() => setWords(plain(query)), 120)
    return () => clearTimeout(timer)
  }, [naming, query])

  const full = !mayMention(tags)
  const found = useQuery({
    queryKey: ["assistant-mention", org, words],
    queryFn: () => mentionable(org, words),
    enabled: naming && !full,
    placeholderData: keepPreviousData,
    staleTime: 15000,
  })
  const looking = found.isPending || found.isPlaceholderData || words !== plain(query)
  const groups = naming && !full ? offered(found.data ?? [], plain(query), looking) : []
  const things = groups.flatMap((group) => group.things)
  // Words after "@" that name nothing are the message going on.
  const open = naming && (things.length > 0 || looking || full || !/\s/.test(query.trim()))
  const chosen = things.find((thing) => thingKey(thing) === active) ?? things[0]
  const on = chosen ? thingKey(chosen) : null

  // Enter before the names are there takes the first one once they are, or sends when there is none.
  const [hurried, setHurried] = useState(false)
  useEffect(() => {
    if (!hurried || (open && looking)) return
    setHurried(false)
    if (open && on) pick(on)
    else onSend()
  }, [hurried, open, looking, on])

  function pick(key: string) {
    const thing = things.find((one) => thingKey(one) === key)
    if (!thing || !at) return
    const { kind, uuid, name } = thing
    const written = withName(draft.text, at.start, caret, name)
    next.current = written.caret
    setCaret(written.caret)
    setActive(null)
    updateDraft({ text: written.text, mentions: [...follow(tags, draft.text, written.text, written.caret), { kind, uuid, name, at: at.start }] })
  }

  // A name written out by hand, or pasted, is a tag too once it is known what it names. One
  // still being typed at the end is the list's.
  const [settled, setSettled] = useState("")
  useEffect(() => {
    const timer = setTimeout(() => setSettled(draft.text), 300)
    return () => clearTimeout(timer)
  }, [draft.text])
  const loose = settled === draft.text && !full ? looseIn(settled, tags).filter((one) => at?.start !== one.at || closed !== one.at && (!open || caret < draft.text.length)) : []
  const sought = useQueries({
    queries: [...new Set(loose.flatMap((one) => one.words))].map((search) => ({
      queryKey: ["assistant-mention", org, search],
      queryFn: () => mentionable(org, search),
      staleTime: 15000,
    })),
  })
  const known = sought.every((one) => !one.isPending) ? sought.flatMap((one) => one.data ?? []).flatMap((group) => group.things) : []
  const written = loose.flatMap((one) => {
    const thing = named(one, known)
    return thing ? [{ kind: thing.kind, uuid: thing.uuid, name: thing.name, at: one.at }] : []
  })
  useEffect(() => {
    if (!written.length) return
    // As it is called: "@pump 1" becomes "@Pump 1".
    const text = written.reduce((text, tag) => text.slice(0, tag.at) + `@${tag.name}` + text.slice(endOf(tag)), draft.text)
    if (text !== draft.text && focused) next.current = Math.min(caret, text.length)
    updateDraft({ text, mentions: [...tags, ...written] })
  }, [JSON.stringify(written)])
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
      const text = before + mark + draft.text.slice(from)
      updateDraft({ text, mentions: follow(tags, draft.text, text, from + mark.length) })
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
    // A tag goes as a whole. The browser deletes what is selected, so undo brings it back.
    const { selectionStart, selectionEnd } = event.currentTarget
    const tag = event.key === "Backspace" && selectionStart === selectionEnd && tags.find((one) => endOf(one) === selectionStart)
    if (tag) event.currentTarget.setSelectionRange(tag.at, selectionEnd)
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
        const Icon = thingIcons[group.kind]
        return { label: group.label, options: group.things.map((thing) => ({ id: thingKey(thing), name: thing.name, detail: thing.detail, icon: <Icon /> })) }
      })}
      active={on}
      onActive={setActive}
      onPick={pick}
      onClose={() => at && setClosed(at.start)}
      status={status}
    >
      <InputGroup className="rounded-panel">
        <MentionTextarea
          ref={box}
          aria-label="Message the assistant"
          aria-haspopup="listbox"
          aria-autocomplete="list"
          aria-controls={open ? menu : undefined}
          aria-activedescendant={open && on ? mentionOptionId(menu, on) : undefined}
          placeholder={placeholder}
          value={draft.text}
          mentions={tags.map((tag) => ({ start: tag.at, end: endOf(tag) }))}
          rows={rows}
          className="max-md:min-h-11"
          maxLength={8000}
          onChange={(event) => {
            const text = event.target.value
            setCaret(event.target.selectionStart)
            updateDraft({ text, mentions: follow(tags, draft.text, text, event.target.selectionStart) })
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
