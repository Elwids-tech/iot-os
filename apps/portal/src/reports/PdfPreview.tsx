import { useEffect, useState } from "react"
import { Button } from "@iot-os/ui/components/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@iot-os/ui/components/dialog"
import { Skeleton } from "@iot-os/ui/components/skeleton"
import { cn } from "@iot-os/ui/lib/utils"
import { ExternalLinkIcon } from "lucide-react"
import { LoadError } from "../components/forms"
import { api } from "../lib/api"

/** Whether the browser shows a PDF inside a page. Most phones do not. */
const showsPdf = () => navigator.pdfViewerEnabled !== false

/**
 * The PDF's own pages in the browser's viewer (research R7), from a file fetched with the
 * person's session. Where a browser shows no PDF inside a page, the button opens the file.
 */
export function PdfPreview({ org, report, edition, title, onClose }: { org: string; report: string; edition: string; title: string; onClose: () => void }) {
  const [file, setFile] = useState<string | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [tries, setTries] = useState(0)
  useEffect(() => {
    const request = new AbortController()
    let url: string | null = null
    setError(null)
    api.reportEditionPdf(org, report, edition, request.signal).then(
      (blob) => {
        if (request.signal.aborted) return
        url = URL.createObjectURL(blob)
        setFile(url)
      },
      (reason) => !request.signal.aborted && setError(reason),
    )
    return () => {
      request.abort()
      if (url) URL.revokeObjectURL(url)
      setFile(null)
    }
  }, [org, report, edition, tries])
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className={cn("flex flex-col sm:max-w-6xl", showsPdf() && "h-[92dvh]")}>
        <DialogHeader>
          <DialogTitle className="pr-6">{title}</DialogTitle>
          <DialogDescription>The pages as they are printed.</DialogDescription>
        </DialogHeader>
        {error ? (
          <LoadError error={error} what="the PDF" onRetry={() => setTries(tries + 1)} />
        ) : !file ? (
          <Skeleton className="min-h-24 flex-1" aria-label="Drawing the pages" />
        ) : showsPdf() ? (
          <iframe src={`${file}#view=FitH`} title={title} className="min-h-0 w-full flex-1 rounded-box border" />
        ) : (
          <p className="text-body text-muted-foreground">This browser shows no PDF inside a page.</p>
        )}
        {file && (
          <Button asChild variant="outline" className="self-start">
            <a href={file} target="_blank" rel="noreferrer">
              <ExternalLinkIcon data-icon="inline-start" />
              Open in its own tab
            </a>
          </Button>
        )}
      </DialogContent>
    </Dialog>
  )
}
