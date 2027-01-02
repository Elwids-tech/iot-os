import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react"
import { matchPath, useLocation, useNavigate } from "react-router-dom"
import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query"
import type {
  AssistantAnswer,
  AssistantAvailability,
  AssistantDetail,
  AssistantEvent,
  AssistantMessageInput,
  AssistantNamedThing,
  AssistantPanelChanges,
} from "@iot-os/api-client"
import { ApiError } from "@iot-os/api-client"
import { api } from "../lib/api"
import { usePanel } from "../panel/context"
import { useAvailability } from "./availability"
import { standing, tagsIn, thingsOf, type Tag } from "./mentions"
import { PageStoreContext, pageStore, thingKey, toPageContext, visible as seenOf, type PageView } from "./pageContext"
import { applyTextEvents } from "./state"
import { followsPage, latestSubject, pageWork, type Evidence, type OpenEditor, type Work } from "./work"
import { clientId } from "../lib/client-id"

/*
 * The person's conversation with the assistant (spec 045). It lives in the shell, above the
 * page and the panel, so it is the same one docked beside a page and open on its own: its
 * messages, what is typed, the files chosen and a reply still being written.
 */

type Draft = {
  text: string
  sources: string[]
  /** The work a started task is about. */
  work?: Work
  evidence?: Evidence
  /** What the page would add to this conversation's messages, which the person took away. */
  dropped: string[]
  /** What the person named with "@" in the text, and where. */
  mentions: Tag[]
  /** Stopped, or allowed again, and not yet saved with the conversation. */
  sharing?: boolean
}
const emptyDraft: Draft = { text: "", sources: [], dropped: [], mentions: [] }
const NEW = "new"

/** Work to start: in a new conversation, unless it only continues one. */
export type Task = {
  work?: Work
  /** Waits in the message box, or is sent at once with `send`. */
  text?: string
  /** What `text` names with "@", such as an alert on a page that shows several. */
  things?: AssistantNamedThing[]
  evidence?: Evidence
  send?: boolean
}

type Sending = { prompt: string; things: AssistantNamedThing[]; runs: number }
/** A message that waits for the reply, with what is named in it. */
type Queued = { text: string; things: AssistantNamedThing[] }
const join = (first: Queued | null, then: Queued): Queued => (first ? { text: `${first.text}\n\n${then.text}`, things: [...first.things, ...then.things] } : then)
type SendInput = { text: string; things?: AssistantNamedThing[]; answers?: AssistantAnswer[]; subject?: string }

export type AssistantSession = {
  org: string
  organizationName: string
  /** Undefined until the server answered. */
  availability?: AssistantAvailability
  availabilityError: unknown
  selected: string | null
  detail: AssistantDetail | null
  loading: boolean
  draft: Draft
  updateDraft: (change: Partial<Draft>) => void
  /** What the next message is about, when it is not simply the conversation going on. */
  about: Work | null
  dropAbout: () => void
  /** The run or sample the next message asks about. */
  evidence: Evidence | null
  dropEvidence: () => void
  /** The open editor's automation, which goes with the next message. */
  attached: OpenEditor | null
  dropAttached: () => void
  /** Whether it may look up readings, which then go to the AI provider. */
  readings: boolean
  /** What the next message says the page shows; nothing while it is not shared. */
  seen: PageView
  /** Leaves one part of the page out of this conversation. */
  leaveOut: (key: string) => void
  /** Whether this conversation sees the page beside it. */
  sharing: boolean
  share: (on: boolean) => Promise<void>
  busy: boolean
  uploading: boolean
  /** A reply is being written. */
  active: boolean
  /** What the reply is doing now, in words for people. */
  activity: string | null
  sending: Sending | null
  queued: Queued | null
  editQueued: () => void
  error: unknown
  connectionError: unknown
  /** Whether the conversation has a page of its own open. */
  fullPage: boolean
  /** Opens a conversation, or an empty one. */
  open: (id: string | null) => void
  send: (input?: Partial<SendInput>) => Promise<void>
  stop: () => Promise<void>
  upload: (files: File[]) => Promise<void>
  refresh: () => Promise<void>
  /** Runs one change at a time and shows what went wrong. */
  perform: (action: () => Promise<void>) => Promise<void>
  /** The same id for the same decision, so a retry is not a second one. */
  requestId: (key: string) => string
  start: (task: Task) => void
  /** Opens the panel on the latest conversation about the page's own item. */
  continueHere: (work: Work) => void
  /** Follows a link out of the conversation, which stays beside the page where there is room. */
  visit: (to: string, state?: unknown) => void
  leave: () => void
  dock: () => void
  /** Proposals whose graph is already in an editor's draft. */
  used: string[]
  markUsed: (proposal: string) => void
  rename: (id: string, title: string) => Promise<void>
  remove: (id: string) => Promise<void>
}

const SessionContext = createContext<AssistantSession | null>(null)

export function useAssistant() {
  const session = useContext(SessionContext)
  if (!session) throw new Error("useAssistant must be used within an organization.")
  return session
}

/** What pages do with the assistant. It never changes, so a page is not drawn again while a reply is written. */
type Actions = Pick<AssistantSession, "start" | "continueHere" | "leave" | "visit" | "markUsed"> & { editors: EditorStore; dashboards: Store<OpenDashboard> }
const ActionsContext = createContext<Actions | null>(null)

export function useAssistantActions() {
  const actions = useContext(ActionsContext)
  if (!actions) throw new Error("useAssistantActions must be used within an organization.")
  return actions
}

/* ------------------------------------------------------------ the open editor */

type Store<T> = {
  get: () => T | null
  set: (value: T | null) => void
  subscribe: (listener: () => void) => () => void
}
type EditorStore = Store<OpenEditor>
function openStore<T>(): Store<T> {
  let value: T | null = null
  const listeners = new Set<() => void>()
  return {
    get: () => value,
    set: (next) => {
      value = next
      listeners.forEach((listener) => listener())
    },
    subscribe: (listener) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
  }
}

/** The automation in the open editor, if one is open. */
export function useOpenEditor() {
  const { editors } = useAssistantActions()
  return useSyncExternalStore(editors.subscribe, editors.get)
}

/** Lets the assistant work on the automation being edited, for as long as its editor is open. */
export function useAssistantEditor(editor: OpenEditor) {
  const { editors } = useAssistantActions()
  const latest = useRef(editor)
  latest.current = editor
  useEffect(() => {
    editors.set({
      ...editor,
      apply: (graph) => latest.current.apply(graph),
      showEvidence: (target) => latest.current.showEvidence(target),
    })
  }, [editors, editor.uuid, editor.name, editor.graph, editor.revision, editor.registry, editor.disabled])
  useEffect(() => () => editors.set(null), [editors])
}

/** The dashboard on the page, when the person may edit it here. */
export type OpenDashboard = {
  uuid: string
  /** Puts panels in the draft, which it starts when there is none; the person can take them back. */
  take: (changes: AssistantPanelChanges) => void
}

/** The dashboard that can take panels, if one is open. */
export function useOpenDashboard() {
  const { dashboards } = useAssistantActions()
  return useSyncExternalStore(dashboards.subscribe, dashboards.get)
}

/** Lets the assistant's panels into the dashboard on the page, for as long as it is open. */
export function useAssistantDashboard(open: OpenDashboard | null) {
  const { dashboards } = useAssistantActions()
  const latest = useRef(open)
  latest.current = open
  useEffect(() => {
    dashboards.set(open && { uuid: open.uuid, take: (changes) => latest.current?.take(changes) })
    return () => dashboards.set(null)
  }, [dashboards, open?.uuid])
}

/* ----------------------------------------------------------------- the session */

export const assistantPath = (org: string, conversation?: string | null) =>
  `/organizations/${encodeURIComponent(org)}/assistant${conversation ? `/${encodeURIComponent(conversation)}` : ""}`
export const conversationsKey = (org: string) => ["assistant", org, "conversations"]
const isActive = (detail: AssistantDetail | null) =>
  detail?.runs.some((run) => run.status === "queued" || run.status === "running") ?? false
const workKey = (work: Omit<Work, "label">) => `${work.kind}:${work.uuid ?? ""}`
/** Below xl the panel covers the page, so a link out of it closes it. */
const covers = () => !window.matchMedia("(min-width: 1280px)").matches

export function AssistantProvider({
  org,
  organizationName,
  page,
  children,
}: {
  org: string
  organizationName: string
  /** The page's identifier for guides, never what is typed on it. */
  page: string
  children: ReactNode
}) {
  const cache = useQueryClient()
  const navigate = useNavigate()
  const location = useLocation()
  const panel = usePanel()
  const fullPage = !!matchPath("/organizations/:organization/assistant/:conversation?", location.pathname)
  const visible = fullPage || (panel.open && panel.tab === "ask")
  const [editors] = useState(openStore<OpenEditor>)
  const editor = useSyncExternalStore(editors.subscribe, editors.get)
  const [pages] = useState(pageStore)
  const shown = useSyncExternalStore(pages.subscribe, pages.get)

  // Kept in the query cache, so an organization visited again still has them.
  const remembered = cache.getQueryData<{ selected: string | null; drafts: Record<string, Draft> }>(["assistant-session", org])
  const [selected, setSelected] = useState<string | null>(remembered?.selected ?? null)
  const [drafts, setDrafts] = useState<Record<string, Draft>>(remembered?.drafts ?? {})
  useEffect(() => {
    cache.setQueryDefaults(["assistant-session"], { gcTime: Infinity })
    cache.setQueryDefaults(["assistant-review-draft"], { gcTime: Infinity })
    cache.setQueryData(["assistant-session", org], { selected, drafts })
    cache.setQueryData(["assistant-session", org, "explanations"], explanations.current)
  }, [cache, org, selected, drafts])

  const [detail, setDetail] = useState<AssistantDetail | null>(null)
  const [loading, setLoading] = useState(false)
  const [activity, setActivity] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [uploading, setUploading] = useState(false)
  const [sending, setSending] = useState<Sending | null>(null)
  const [queued, setQueued] = useState<Queued | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [connectionError, setConnectionError] = useState<unknown>(null)
  const [epoch, setEpoch] = useState(0)
  const [used, setUsed] = useState<string[]>([])

  const availabilityQuery = useAvailability(org, visible)
  const availability = availabilityQuery.data

  const active = isActive(detail)
  const draft = drafts[selected ?? NEW] ?? emptyDraft
  const latest = latestSubject(detail)

  // The page's own item, when the conversation is not already about it.
  const suggested = pageWork(location.pathname)
  const suggestedName = useQuery<{ name: string }>({
    queryKey: [suggested?.kind === "profile" ? "profile" : "adapter", org, suggested?.uuid],
    queryFn: skipToken,
    enabled: !!suggested?.uuid,
  }).data?.name
  const fromPage: Work | null =
    suggested &&
    !editor &&
    availability?.kinds[suggested.kind] &&
    !draft.dropped.includes(workKey(suggested)) &&
    followsPage(suggested, latest)
      ? {
          ...suggested,
          label:
            suggestedName ??
            (suggested.kind === "profile" ? "This profile" : suggested.uuid ? "This adapter" : "Device onboarding"),
        }
      : null
  const about = draft.work ?? fromPage
  const attached =
    editor && availability?.kinds.automation && !draft.dropped.includes("editor") && (!about || about.kind === "automation") ? editor : null

  // A question about a run goes on about it until the person says otherwise.
  const explained = detail?.runs.at(-1)?.execution
  const evidence: Evidence | null =
    draft.evidence ??
    (explained && !draft.dropped.includes("evidence") && (!about || about.kind === "automation")
      ? { value: { kind: "execution", id: Number(explained.evaluation_id) }, label: `Evaluation ${explained.evaluation_id}` }
      : null)

  const sharing = draft.sharing ?? detail?.share_page ?? true
  const readings = Boolean(availability?.enabled && availability.readings.enabled)
  const seen = sharing && !fullPage ? seenOf(shown, { dropped: draft.dropped, readings }) : {}

  // What the callbacks below read, so one that waited for the server sees what is true then.
  const now = { selected, detail, drafts, draft, about, attached, evidence, seen, busy, uploading, active, queued, availability, fullPage, page, pathname: location.pathname }
  const current = useRef(now)
  current.current = now
  const operation = useRef(false)
  const requests = useRef(new Map<string, string>())
  // The conversation each run was explained in, so asking again goes back to it.
  const explanations = useRef(cache.getQueryData<Map<string, string>>(["assistant-session", org, "explanations"]) ?? new Map<string, string>())

  const setDraft = useCallback((key: string, change: (draft: Draft) => Draft) => {
    setDrafts((all) => ({ ...all, [key]: change(all[key] ?? emptyDraft) }))
  }, [])
  /** Gives an unsent message back to the message box, ahead of anything written since. */
  const restore = useCallback(
    (key: string, { text, things }: Queued) =>
      setDraft(key, (draft) => {
        const all = draft.text.trim() ? `${text}\n\n${draft.text}` : text
        const written = tagsIn(draft.text, draft.mentions).map((tag) => ({ ...tag, at: tag.at + all.length - draft.text.length }))
        return { ...draft, text: all, mentions: [...standing(text, things), ...written] }
      }),
    [setDraft],
  )

  function select(id: string | null, replace = false) {
    const before = current.current
    if (id !== before.selected) {
      // A waiting message belongs to its conversation, unless that one was only just made.
      if (before.queued && !replace) {
        restore(before.selected ?? NEW, before.queued)
        setQueued(null)
      }
      current.current = { ...before, selected: id, detail: null }
      setSelected(id)
      setDetail(null)
      setActivity(null)
    }
    if (!replace) setError(null)
    if (current.current.fullPage && current.current.pathname !== assistantPath(org, id)) navigate(assistantPath(org, id), { replace })
  }

  useEffect(() => {
    const restored = () => setEpoch((value) => value + 1)
    window.addEventListener("iot-session-restored", restored)
    return () => window.removeEventListener("iot-session-restored", restored)
  }, [])

  // Follows the open conversation. A reply is followed with the panel closed too, so it is
  // there when the panel opens again; an idle conversation only while it can be seen.
  const follow = visible || active || sending !== null
  useEffect(() => {
    if (!selected || !follow) return
    let stopped = false
    let timer: ReturnType<typeof setTimeout>
    const id = selected
    const known = () => (current.current.detail?.id === id ? current.current.detail : null)
    async function snapshot() {
      const next = await api.assistantConversation(org, id)
      if (stopped) return
      setDetail(next)
      if (!isActive(next)) setActivity(null)
      setLoading(false)
      setConnectionError(null)
    }
    function apply(events: AssistantEvent[]) {
      const tool = events.filter((event) => event.type === "tool").at(-1)
      if (tool) setActivity(tool.payload.label ?? null)
      if (events.some((event) => event.type === "text_delta")) setActivity(null)
      setDetail((previous) => previous && applyTextEvents(previous, events))
    }
    async function poll() {
      try {
        const before = known()
        if (!before) {
          await snapshot()
          if (!stopped) timer = setTimeout(poll, 500)
          return
        }
        const result = await api.assistantEvents(org, id, before.cursor)
        if (stopped) return
        setConnectionError(null)
        if (result.events.length) {
          apply(result.events)
          for (const { type, payload } of result.events)
            if (type === "dashboard") {
              void cache.invalidateQueries({ queryKey: ["dashboards", org] })
              void cache.invalidateQueries({ queryKey: ["dashboard", org, payload.uuid] })
            } else if (type === "report") {
              void cache.invalidateQueries({ queryKey: ["reports", org] })
              void cache.invalidateQueries({ queryKey: ["report", org, payload.uuid] })
            }
          // Everything else changes cards, questions or what the conversation is about.
          if (result.events.some((event) => event.type !== "text_delta" && event.type !== "tool")) await snapshot()
        }
        if (!stopped) timer = setTimeout(poll, result.active ? 500 : 3000)
      } catch (reason) {
        if (stopped) return
        setConnectionError(reason)
        setLoading(false)
        if (!(reason instanceof ApiError && [401, 403, 404, 419].includes(reason.status))) timer = setTimeout(poll, 5000)
      }
    }
    if (!known()) setLoading(true)
    void poll()
    return () => {
      stopped = true
      clearTimeout(timer)
    }
  }, [org, selected, follow, active, epoch])

  async function refresh() {
    const id = current.current.selected
    if (!id) return
    const next = await api.assistantConversation(org, id)
    if (current.current.selected === id) setDetail(next)
    await cache.invalidateQueries({ queryKey: conversationsKey(org) })
  }
  async function perform(action: () => Promise<void>) {
    if (operation.current) return
    operation.current = true
    setBusy(true)
    setError(null)
    try {
      await action()
    } catch (reason) {
      setError(reason)
    } finally {
      operation.current = false
      setBusy(false)
    }
  }
  function requestId(key: string) {
    const known = requests.current.get(key) ?? clientId()
    requests.current.set(key, known)
    return known
  }

  /** The open conversation, or a new one that keeps what is typed. */
  async function target(work?: Work | null) {
    const { selected } = current.current
    if (selected) return selected
    const made = await api.startAssistantConversation(org, work ? { kind: work.kind, uuid: work.uuid } : { kind: "general" })
    setDrafts(({ [NEW]: typed = emptyDraft, ...all }) => ({ ...all, [made.id]: typed }))
    select(made.id, true)
    void cache.invalidateQueries({ queryKey: conversationsKey(org) })
    return made.id
  }

  async function send(input: Partial<SendInput> = {}) {
    const at = current.current
    const typed = input.text === undefined
    const text = (input.text ?? at.draft.text).trim()
    const things = typed ? thingsOf(tagsIn(at.draft.text, at.draft.mentions)) : (input.things ?? [])
    const answers = input.answers ?? []
    if (!text || !at.availability?.enabled) return
    if (operation.current || at.busy || at.uploading || at.active) {
      // Written while the assistant answers: it waits here and goes out when the answer ends.
      if (answers.length) return
      if (typed) setDraft(at.selected ?? NEW, (draft) => ({ ...draft, text: "", mentions: [] }))
      setQueued((waiting) => join(waiting, { text, things }))
      return
    }
    const body: Omit<AssistantMessageInput, "request_id"> = {
      text,
      // This portal shows a drafted report with its pages.
      page_context: { ...toPageContext(at.page, at.seen, things), can_show: ["reports"] },
      source_ids: at.draft.sources,
      ...(answers.length
        ? { answers, subject_id: input.subject }
        : {
            work: at.about ? { kind: at.about.kind, uuid: at.about.uuid } : undefined,
            draft: at.attached
              ? { name: at.attached.name, workflow: at.attached.graph, draft_revision: at.attached.revision ?? null }
              : undefined,
            evidence: at.evidence?.value,
          }),
    }
    const signature = JSON.stringify([at.selected, body])
    setSending({ prompt: text, things, runs: at.detail?.runs.length ?? 0 })
    if (typed) setDraft(at.selected ?? NEW, (draft) => ({ ...draft, text: "", mentions: [] }))
    let conversation = at.selected
    await perform(async () => {
      try {
        conversation = await target(at.about)
        if (at.draft.sharing !== undefined) {
          // Saved before the message, so the server holds to it as well.
          await api.shareAssistantPage(org, conversation, at.draft.sharing)
          setDetail((detail) => (detail?.id === conversation ? { ...detail, share_page: at.draft.sharing! } : detail))
          setDraft(conversation, (draft) => ({ ...draft, sharing: undefined }))
        }
        await api.askAssistant(org, conversation, { request_id: requestId(signature), ...body })
        requests.current.delete(signature)
        if (at.draft.evidence) explanations.current.set(JSON.stringify(at.draft.evidence.value), conversation)
        setDraft(conversation, (draft) => ({ ...draft, sources: [], work: undefined, evidence: undefined }))
        await refresh()
      } catch (reason) {
        if (reason instanceof ApiError && reason.status === 409 && !answers.length) {
          // Another reply started first, as a decision starts one: this waits for it.
          setQueued((waiting) => (waiting ? join({ text, things }, waiting) : { text, things }))
          await refresh()
          return
        }
        if (!answers.length) restore(conversation ?? NEW, { text, things })
        throw reason
      }
    })
    setSending(null)
  }
  useEffect(() => {
    if (!queued || busy || uploading || active || sending || (selected && !detail)) return
    setQueued(null)
    void send(queued)
  }, [queued, busy, uploading, active, sending, selected, detail])

  // A task sent as soon as it starts waits for its conversation to be the open one.
  const [asking, setAsking] = useState<string | null>(null)
  useEffect(() => {
    if (!asking || !availability || operation.current) return
    setAsking(null)
    // Switched off here: the question stays in the message box, beside the reason.
    if (availability.enabled) void send()
  }, [asking, availability, busy])

  // The adapter whose conversation was looked for since the panel opened, or "" for none.
  const continued = useRef<string | null>(null)
  function start(task: Task) {
    continued.current = ""
    const explained = task.send && task.evidence && explanations.current.get(JSON.stringify(task.evidence.value))
    if (explained && task.evidence?.value.kind === "execution") {
      select(explained)
      if (!current.current.fullPage) panel.openPanel("ask")
      return
    }
    select(null)
    setDraft(NEW, (draft) => ({
      ...emptyDraft,
      text: task.text || draft.text,
      mentions: task.text ? standing(task.text, task.things ?? []) : [],
      work: task.work,
      evidence: task.evidence,
    }))
    if (task.send) setAsking(clientId())
    if (!current.current.fullPage) panel.openPanel("ask")
  }

  // Opening the assistant on an adapter's page continues that adapter's latest conversation,
  // unless the open one is about it or sets something up that has no adapter yet. Once open,
  // the conversation follows the person from page to page and is not replaced.
  async function continueWith(work: Omit<Work, "label">, force: boolean) {
    if (!work.uuid) return
    continued.current = work.uuid
    const at = current.current
    if (at.selected) {
      const detail = at.detail ?? (await api.assistantConversation(org, at.selected).catch(() => null))
      const setups = detail?.subjects.filter((subject) => subject.kind === "onboarding" && !subject.removed) ?? []
      if (setups.some((subject) => subject.target?.uuid === work.uuid)) return
      if (!force && detail?.runs.length && setups.some((subject) => !subject.target)) return
    }
    const known = await api.allAssistantConversations(org, { subject_kind: work.kind, subject_uuid: work.uuid }).catch(() => null)
    if (current.current.selected === at.selected && continued.current === work.uuid) select(known?.data[0]?.id ?? null)
  }
  const docked = panel.open && panel.tab === "ask" && !fullPage
  useEffect(() => {
    if (!docked) {
      continued.current = null
      return
    }
    if (suggested?.kind === "onboarding" && suggested.uuid && continued.current === null) void continueWith(suggested, false)
    else continued.current ??= ""
  }, [docked])

  function continueHere(work: Work) {
    void continueWith(work, true)
    panel.openPanel("ask")
  }

  // Where the conversation was before it had a page of its own, to go back to.
  const before = useRef(`/organizations/${encodeURIComponent(org)}/home`)
  if (!fullPage) before.current = location.pathname + location.search

  const drop = (what: string) =>
    setDraft(selected ?? NEW, (draft) => ({
      ...draft,
      evidence: what === "evidence" ? undefined : draft.evidence,
      dropped: [...draft.dropped, what],
    }))
  /** Shows the conversation beside the page that opens, as it is. */
  const beside = () => {
    continued.current = ""
    panel.openPanel("ask")
  }
  const session: AssistantSession = {
    org,
    organizationName,
    availability,
    availabilityError: availabilityQuery.error,
    selected,
    detail,
    loading,
    draft,
    updateDraft: (change) => setDraft(selected ?? NEW, (draft) => ({ ...draft, ...change })),
    about,
    dropAbout: () =>
      setDraft(selected ?? NEW, (draft) => ({
        ...draft,
        work: undefined,
        // The page's own item goes with it: it is the same thing.
        dropped: [
          ...draft.dropped,
          ...(suggested ? [workKey(suggested)] : []),
          ...(shown.item && shown.item.uuid === about?.uuid ? [thingKey(shown.item)] : []),
        ],
      })),
    evidence,
    dropEvidence: () => drop("evidence"),
    attached,
    dropAttached: () => drop("editor"),
    readings,
    seen,
    leaveOut: (key) => setDraft(selected ?? NEW, (draft) => ({ ...draft, dropped: [...draft.dropped, key] })),
    sharing,
    share: async (on) => {
      // At once here; a conversation that is not made yet keeps it for its first message.
      const key = selected ?? NEW
      setDraft(key, (draft) => ({ ...draft, sharing: on }))
      if (!selected) return
      await perform(async () => {
        await api.shareAssistantPage(org, selected, on)
        setDetail((detail) => (detail?.id === selected ? { ...detail, share_page: on } : detail))
        setDraft(key, (draft) => ({ ...draft, sharing: undefined }))
      })
    },
    busy,
    uploading,
    active,
    activity,
    sending,
    queued,
    editQueued: () => {
      if (queued) restore(selected ?? NEW, queued)
      setQueued(null)
    },
    error,
    connectionError: selected ? connectionError : null,
    fullPage,
    open: (id) => select(id),
    send,
    stop: () =>
      perform(async () => {
        const run = current.current.detail?.runs.find((item) => item.status === "queued" || item.status === "running")
        if (!run || !current.current.selected) return
        await api.assistantCancel(org, current.current.selected, run.id)
        await refresh()
      }),
    upload: async (files) => {
      const at = current.current
      if (!files.length) return
      if (files.length + at.draft.sources.length > 5) return setError(new Error("Choose up to five files per message."))
      if (files.some((file) => file.size > (at.availability?.max_file_bytes ?? 10485760)))
        return setError(new Error("Each file must be 10 MiB or smaller."))
      setUploading(true)
      await perform(async () => {
        const id = await target(at.about)
        for (const file of files) {
          const source = await api.assistantUpload(org, id, file)
          setDraft(id, (draft) => ({ ...draft, sources: [...draft.sources, source.id] }))
        }
        await refresh()
      })
      setUploading(false)
    },
    refresh,
    perform,
    requestId,
    start,
    continueHere,
    visit: (to, state) => {
      navigate(to, { state })
      if (covers()) panel.closePanel()
      else beside()
    },
    leave: () => (covers() ? panel.closePanel() : beside()),
    dock: () => {
      navigate(before.current)
      beside()
    },
    used,
    markUsed: (proposal) => setUsed((all) => [...all, proposal]),
    rename: async (id, title) => {
      await api.renameConversation(org, id, title)
      setDetail((detail) => (detail?.id === id ? { ...detail, title } : detail))
      await cache.invalidateQueries({ queryKey: conversationsKey(org) })
    },
    remove: async (id) => {
      const gone = current.current.detail?.id === id ? current.current.detail : null
      await api.deleteAssistantConversation(org, id)
      for (const proposal of gone?.proposals ?? []) cache.removeQueries({ queryKey: ["assistant-review-draft", org, proposal.id] })
      for (const [key, conversation] of explanations.current) if (conversation === id) explanations.current.delete(key)
      if (current.current.selected === id) {
        setQueued(null)
        current.current.queued = null
        select(null)
      }
      setDrafts(({ [id]: _, ...rest }) => rest)
      await cache.invalidateQueries({ queryKey: conversationsKey(org) })
    },
  }
  const live = useRef(session)
  live.current = session
  const [actions] = useState<Actions>(() => ({
    editors,
    dashboards: openStore<OpenDashboard>(),
    start: (task) => live.current.start(task),
    continueHere: (work) => live.current.continueHere(work),
    leave: () => live.current.leave(),
    visit: (to, state) => live.current.visit(to, state),
    markUsed: (proposal) => live.current.markUsed(proposal),
  }))
  // The conversation is on the page now, so the panel does not repeat it. Only on arriving:
  // on leaving, the panel opens before the address changes.
  useEffect(() => {
    if (fullPage && panel.open && panel.tab === "ask") panel.closePanel()
  }, [fullPage])
  return (
    <ActionsContext.Provider value={actions}>
      <PageStoreContext.Provider value={pages}>
        <SessionContext.Provider value={session}>{children}</SessionContext.Provider>
      </PageStoreContext.Provider>
    </ActionsContext.Provider>
  )
}
