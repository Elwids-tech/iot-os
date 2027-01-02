import { useEffect, useRef, useState } from "react"
import type { ReportComponent, ReportContent, ReportContentPage } from "@iot-os/api-client"
import { cn } from "@iot-os/ui/lib/utils"
import { PageGlyph } from "./PageGlyph"
import { FittedPage, ReportPageView } from "./ReportPageView"

/** True once the element has come near the part of the page that is in view. */
export function useSeen() {
  const ref = useRef<HTMLDivElement>(null)
  const [seen, setSeen] = useState(false)
  useEffect(() => {
    if (seen || !ref.current) return
    const observer = new IntersectionObserver((entries) => entries.some((entry) => entry.isIntersecting) && setSeen(true), { rootMargin: "300px" })
    observer.observe(ref.current)
    return () => observer.disconnect()
  }, [seen])
  return [ref, seen] as const
}

/**
 * A page made small: the real one, drawn once it is near. It is a picture only. What is beside it
 * names the page, and nothing in it takes the focus.
 */
export function PageThumb({ content, page, component, logo, draft, className }: { content: ReportContent | null; page: ReportContentPage | undefined; component: ReportComponent["component"]; logo?: string; draft?: boolean; className?: string }) {
  const [ref, seen] = useSeen()
  return (
    <div ref={ref} inert aria-hidden data-slot="report-thumb" className={cn("pointer-events-none aspect-video overflow-hidden rounded-xs bg-card ring-1 ring-border select-none", className)}>
      {seen && content && page && page.component === component ? (
        <FittedPage stacked={false}>
          <ReportPageView picture content={content} page={page} number={content.pages.indexOf(page) + 1} total={content.pages.length} draft={draft} logo={logo} />
        </FittedPage>
      ) : (
        <PageGlyph component={component} className="size-full rounded-none ring-0" />
      )}
    </div>
  )
}
