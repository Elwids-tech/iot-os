import { ApiError } from "@iot-os/api-client"

// Recording a payment and issuing a credit note have no idempotency key: the API
// carries out the same request again. So after a lost answer the invoice is read
// before anything more is sent.

/**
 * No answer, a server failure, or a successful answer that could not be read (a status under
 * 400): the request may have been carried out all the same. Only a 4xx says it was not.
 */
export function answerLost(error: unknown): boolean {
  return !(error instanceof ApiError) || error.status < 400 || error.status >= 500
}

/** A payment or a credit note on an invoice. `text` is the payment's note or the note's reason. */
export type Entry = { uuid: string; name?: string; amount: number; text: string; at: string }

/** What a request whose answer was lost sent, and the entries the invoice had before it. */
export type Sent = { amount: number; text: string; at: number; known: Set<string> }

/** The server's clock and this one need not agree. */
const CLOCK_SLACK_MS = 5 * 60_000

/**
 * The entries that have appeared, and the one among them that is clearly what was sent:
 * the same amount and text, recorded no earlier than it was sent.
 */
export function appearedSince(entries: Entry[], sent: Sent) {
  const found = entries.filter((entry) => !sent.known.has(entry.uuid))
  const mine = found.find(
    (entry) => entry.amount === sent.amount && entry.text.trim() === sent.text && Date.parse(entry.at) >= sent.at - CLOCK_SLACK_MS,
  )
  return { found, mine }
}
