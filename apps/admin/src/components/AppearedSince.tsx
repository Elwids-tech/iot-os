import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { formatMoney } from "@iot-os/ui/lib/money"
import { AlertCircleIcon } from "lucide-react"
import type { Entry } from "../lib/lost-answer"

/**
 * What appeared on the invoice after a lost answer, when none of it is clearly what was
 * sent: the person reads it and decides whether to send again.
 */
export function AppearedSince({ entries, currency, again }: { entries: Entry[]; currency: string; again: string }) {
  return (
    <Alert>
      <AlertCircleIcon />
      <AlertDescription>
        <p>The answer was lost. These have appeared on the invoice, and none is clearly yours:</p>
        <ul className="list-disc pl-4">
          {entries.map((entry) => (
            <li key={entry.uuid} className="break-words">
              {[entry.name, formatMoney(entry.amount, currency), entry.text].filter(Boolean).join(" · ")} ·{" "}
              <RelativeTime at={entry.at} />
            </li>
          ))}
        </ul>
        <p>If yours is not there, {again}. If it is, cancel.</p>
      </AlertDescription>
    </Alert>
  )
}
