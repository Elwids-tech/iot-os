import { useEffect, useRef, useState } from "react"
import { useInfiniteQuery } from "@tanstack/react-query"
import type { AssistantConversationRow } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@iot-os/ui/components/dropdown-menu"
import { Field, FieldLabel } from "@iot-os/ui/components/field"
import { Input } from "@iot-os/ui/components/input"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { cn } from "@iot-os/ui/lib/utils"
import { EllipsisIcon, PencilIcon, PlusIcon, Trash2Icon } from "lucide-react"
import { api } from "../lib/api"
import { Confirm, RequestError } from "../components/forms"
import { conversationsKey, useAssistant } from "./session"
import { dayGroup, kindLabels, kindOfScope } from "./work"

/** The person's conversations, latest first, whatever they are about; the words match a title or a message. */
export function useConversations(org: string, search: string) {
  const [words, setWords] = useState(search.trim())
  useEffect(() => {
    const timer = window.setTimeout(() => setWords(search.trim()), 250)
    return () => window.clearTimeout(timer)
  }, [search])
  const query = useInfiniteQuery({
    queryKey: [...conversationsKey(org), words],
    queryFn: ({ pageParam, signal }) =>
      api.allAssistantConversations(org, { query: words || undefined, cursor: pageParam }, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.meta.next_cursor ?? undefined,
    placeholderData: (previous) => previous,
  })
  return { ...query, rows: query.data?.pages.flatMap((page) => page.data) ?? [], words }
}

function when(row: AssistantConversationRow) {
  const at = new Date(row.updated_at)
  const recent = ["Today", "Yesterday"].includes(dayGroup(row.updated_at))
  return recent
    ? at.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : at.toLocaleDateString([], { day: "numeric", month: "short" })
}

/** Every conversation with search, in the column beside the open one; a phone's header has the title and **New conversation**. */
export function History({ onOpen, className, phone = false }: { onOpen: (id: string | null) => void; className?: string; phone?: boolean }) {
  const { org, selected } = useAssistant()
  const [search, setSearch] = useState("")
  const list = useConversations(org, search)
  const groups = new Map<string, AssistantConversationRow[]>()
  for (const row of list.rows) {
    const day = dayGroup(row.updated_at)
    groups.set(day, [...(groups.get(day) ?? []), row])
  }
  return (
    <nav aria-label="Conversations" className={cn("min-h-0 flex-col", className)}>
      {!phone && (
        <div className="flex items-center justify-between gap-2 px-4 pt-3">
          <h2 className="text-heading">Conversations</h2>
          <Button variant="outline" size="icon-sm" aria-label="New conversation" title="New conversation" onClick={() => onOpen(null)}>
            <PlusIcon />
          </Button>
        </div>
      )}
      <Field className="px-2.5 py-2.5">
        <FieldLabel htmlFor="conversation-search" className="sr-only">
          Search conversations
        </FieldLabel>
        <Input
          id="conversation-search"
          type="search"
          placeholder="Search conversations"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
      </Field>
      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-2 pb-4">
        <RequestError error={list.error} />
        {list.isPending && <Skeleton className="mx-2 h-40" />}
        {[...groups].map(([day, rows]) => (
          <section key={day} aria-label={day}>
            <h3 className="px-2 pb-1 text-meta font-medium text-muted-foreground">{day}</h3>
            <ul className="flex flex-col gap-0.5">
              {rows.map((row) => (
                <li key={row.id}>
                  <Button
                    variant="ghost"
                    aria-current={row.id === selected ? "true" : undefined}
                    className="h-auto w-full flex-col items-start gap-0 px-2 py-1.5 text-left aria-[current=true]:bg-primary/10"
                    onClick={() => onOpen(row.id)}
                  >
                    <span className="w-full truncate text-body font-medium">{row.title}</span>
                    <span className="w-full truncate text-meta font-normal text-muted-foreground">
                      {kindLabels[kindOfScope(row.scope)]} · {when(row)}
                    </span>
                  </Button>
                </li>
              ))}
            </ul>
          </section>
        ))}
        {list.isSuccess && !list.rows.length && (
          <p className="px-2 text-meta text-muted-foreground">
            {list.words ? "No conversation has these words." : "What you ask stays here, private to you."}
          </p>
        )}
        {list.hasNextPage && (
          <Button variant="outline" size="sm" className="mx-2" disabled={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>
            Show older conversations
          </Button>
        )}
      </div>
    </nav>
  )
}

/** Renaming and deleting the open conversation, for a menu of its own or a phone's **More actions**. */
export function useConversationChanges() {
  const { selected, detail, active, busy, rename, remove } = useAssistant()
  const [naming, setNaming] = useState(false)
  const [deleting, setDeleting] = useState(false)
  if (!selected || !detail) return null
  return {
    rename: () => setNaming(true),
    remove: () => setDeleting(true),
    removable: !active && !busy,
    dialogs: (
      <>
        {naming && <Rename title={detail.title} onClose={() => setNaming(false)} onSave={(title) => rename(selected, title)} />}
        <Confirm
          open={deleting}
          title="Delete this conversation?"
          description="This permanently deletes the conversation and its uploaded files. Adapters, saved profile sections and automations it helped with are kept."
          action="Delete conversation"
          onClose={() => setDeleting(false)}
          onConfirm={() => remove(selected)}
        />
      </>
    ),
  }
}

/** Renames or deletes the open conversation. */
export function ConversationMenu() {
  const changes = useConversationChanges()
  if (!changes) return null
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon-sm" aria-label="Conversation actions" title="Conversation actions">
            <EllipsisIcon />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem onSelect={changes.rename}>
            <PencilIcon />
            Rename
          </DropdownMenuItem>
          <DropdownMenuItem variant="destructive" disabled={!changes.removable} onSelect={changes.remove}>
            <Trash2Icon />
            Delete
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {changes.dialogs}
    </>
  )
}

function Rename({ title, onClose, onSave }: { title: string; onClose: () => void; onSave: (title: string) => Promise<void> }) {
  const [name, setName] = useState(title)
  const [error, setError] = useState<unknown>(null)
  const saving = useRef(false)
  async function save() {
    if (saving.current || !name.trim()) return
    saving.current = true
    try {
      await onSave(name.trim())
      onClose()
    } catch (reason) {
      setError(reason)
    } finally {
      saving.current = false
    }
  }
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form
          className="contents"
          onSubmit={(event) => {
            event.preventDefault()
            void save()
          }}
        >
          <DialogHeader>
            <DialogTitle>Rename conversation</DialogTitle>
            <DialogDescription>Only you see it.</DialogDescription>
          </DialogHeader>
          <RequestError error={error} />
          <Field>
            <FieldLabel htmlFor="conversation-title">Name</FieldLabel>
            <Input id="conversation-title" value={name} maxLength={120} onChange={(event) => setName(event.target.value)} />
          </Field>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" disabled={!name.trim()}>
              Rename
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
