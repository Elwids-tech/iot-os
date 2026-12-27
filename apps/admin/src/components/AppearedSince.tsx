import type { ReactNode } from "react"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { formatMoney } from "@iot-os/ui/lib/money"
import { AlertCircleIcon } from "lucide-react"
import type { Entry } from "../lib/lost-answer"

function Item({ entry, currency }: { entry: Entry; currency: string }) {
  return (
    <>
      {[entry.name, formatMoney(entry.amount, currency), entry.text].filter(Boolean).join(" · ")} · <RelativeTime at={entry.at} />
    </>
  )
}

/**
 * What appeared on the invoice after a lost answer, when none of it is clearly what was
 * sent: the person reads it and decides whether to send again. `children` says what they can do.
 */
export function AppearedSince({ entries, currency, children }: { entries: Entry[]; currency: string; children: ReactNode }) {
  return (
    <Alert>
      <AlertCircleIcon />
      <AlertDescription>
        <p>The answer was lost. These have appeared on the invoice, and none is clearly yours:</p>
        <ul className="list-disc pl-4">
          {entries.map((entry) => (
            <li key={entry.uuid} className="break-words">
              <Item entry={entry} currency={currency} />
            </li>
          ))}
        </ul>
        <p>{children}</p>
      </AlertDescription>
    </Alert>
  )
}

/**
 * What was sent did arrive, though its answer was lost, and the form now asks for something
 * else. `children` says what they can do.
 */
export function SentBefore({ entry, currency, children }: { entry: Entry; currency: string; children: ReactNode }) {
  return (
    <Alert>
      <AlertCircleIcon />
      <AlertDescription>
        <p className="break-words">
          What you sent before is on the invoice: <Item entry={entry} currency={currency} />. Nothing more was sent.
        </p>
        <p>{children}</p>
      </AlertDescription>
    </Alert>
  )
}
