import { useEffect, useRef, useState, type ReactNode } from "react"
import type { ReportComponent, ReportContent } from "@iot-os/api-client"
import { cn } from "@iot-os/ui/lib/utils"
import { COMPONENTS } from "./model"
import { PageThumb } from "./pages/PageThumb"

export type RailPage = { id: string; component: ReportComponent["component"]; message?: string | null; /** What it waits for. */ note?: ReactNode }

/**
 * The pages of a report as small pictures, to go from one to another. In the editor they are also
 * dragged into another order; the buttons over the page do the same by keyboard. The last page,
 * about the data, keeps its place.
 */
export function PageRail({ label, pages, current, content, logo, draft, onOpen, onMove }: { label: string; pages: RailPage[]; current: number; content: ReportContent | null; logo?: string; draft?: boolean; onOpen: (id: string) => void; onMove?: (from: number, to: number) => void }) {
  const list = useRef<HTMLOListElement>(null)
  const [dragged, setDragged] = useState<number | null>(null)
  /** Before which page it would come. */
  const [place, setPlace] = useState<number | null>(null)
  const last = pages.length - 1
  const movable = (i: number) => Boolean(onMove) && pages[i].component !== "about"
  const drop = () => {
    if (dragged !== null && place !== null) {
      const to = place > dragged ? place - 1 : place
      if (to !== dragged) onMove?.(dragged, to)
    }
    setDragged(null)
    setPlace(null)
  }
  // The open page stays in sight here, without moving the page around it.
  useEffect(() => {
    const [item, box] = [list.current?.children[current] as HTMLElement | undefined, list.current?.closest<HTMLElement>("[data-rail-scroll]")]
    if (!item || !box) return
    const [inner, outer] = [item.getBoundingClientRect(), box.getBoundingClientRect()]
    if (inner.top < outer.top) box.scrollTop -= outer.top - inner.top + 8
    else if (inner.bottom > outer.bottom) box.scrollTop += inner.bottom - outer.bottom + 8
  }, [current, pages.length])
  return (
    <nav aria-label={label}>
      <ol ref={list} className="flex flex-col p-1.5" onDragOver={(event) => dragged !== null && event.preventDefault()} onDrop={drop}>
        {pages.map((page, i) => (
          <li
            key={page.id}
            draggable={movable(i)}
            onDragStart={(event) => {
              event.dataTransfer.effectAllowed = "move"
              event.dataTransfer.setData("text/plain", page.id)
              setDragged(i)
            }}
            onDragEnd={() => {
              setDragged(null)
              setPlace(null)
            }}
            onDragOver={(event) => {
              if (dragged === null) return
              const box = event.currentTarget.getBoundingClientRect()
              const after = event.clientY > box.top + box.height / 2
              setPlace(Math.min(i + (after ? 1 : 0), pages[last].component === "about" ? last : last + 1))
            }}
            className={cn(
              "group relative flex gap-1.5 rounded-box py-2 pr-2 pl-1 hover:bg-muted has-focus-visible:ring-3 has-focus-visible:ring-ring/50",
              i === current && "bg-accent hover:bg-accent",
              dragged === i && "opacity-40",
            )}
          >
            {place === i && dragged !== null && <span aria-hidden className="absolute inset-x-1 -top-px h-0.5 rounded-full bg-primary" />}
            {place === i + 1 && i === last && dragged !== null && <span aria-hidden className="absolute inset-x-1 -bottom-px h-0.5 rounded-full bg-primary" />}
            <span aria-hidden className={cn("w-4 shrink-0 pt-px text-right text-meta tabular-nums", i === current ? "font-semibold text-accent-foreground" : "text-muted-foreground")}>
              {i + 1}
            </span>
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <PageThumb content={content} page={content?.pages.find((one) => one.id === page.id)} component={page.component} logo={logo} draft={draft} className={cn(i === current && "ring-2 ring-primary")} />
              {/* The whole row opens it. */}
              <button type="button" aria-current={i === current ? "page" : undefined} className="min-w-0 text-left text-meta outline-none after:absolute after:inset-0" title={page.message ?? undefined} onClick={() => onOpen(page.id)}>
                <span className="sr-only">
                  {i + 1}. {COMPONENTS[page.component].name}:{" "}
                </span>
                <span className={cn("line-clamp-2 text-pretty wrap-anywhere", i === current ? "text-accent-foreground" : "text-muted-foreground group-hover:text-foreground")}>{page.message || COMPONENTS[page.component].name}</span>
                {page.note}
              </button>
            </div>
          </li>
        ))}
      </ol>
    </nav>
  )
}
