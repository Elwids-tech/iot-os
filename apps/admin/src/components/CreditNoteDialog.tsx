import { FormEvent, useEffect, useRef, useState } from "react"
import type { CreditNote, InvoiceDetail } from "@iot-os/api-client"
import { Alert, AlertDescription } from "@iot-os/ui/components/alert"
import { Button } from "@iot-os/ui/components/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@iot-os/ui/components/dialog"
import { FieldGroup } from "@iot-os/ui/components/field"
import { TextareaField, TextField } from "@iot-os/ui/components/form-fields"
import { formatMoney, moneyInput, parseMoney } from "@iot-os/ui/lib/money"
import { AlertCircleIcon } from "lucide-react"
import { toast } from "sonner"
import { useDiscardGuard } from "../hooks/use-discard-guard"
import { apiClient } from "../lib/api-client"
import { errorMessage, fieldMessages, validationErrors } from "../lib/errors"
import { answerLost, appearedSince, type Entry, type Sent } from "../lib/lost-answer"
import { AppearedSince, SentBefore } from "./AppearedSince"

/** What can still be credited on an issued invoice: its total less earlier credit notes. */
export function creditable(invoice: InvoiceDetail): number {
  return invoice.total - invoice.credit_notes.reduce((sum, note) => sum + note.amount, 0)
}

/**
 * A credit note on an issued invoice (spec 029 FR-035), for part or all of it, with a
 * reason. It takes what it can off what the invoice still owes; the rest comes off the
 * account's next invoice. The issued invoice itself never changes.
 */
export function CreditNoteDialog({
  invoice,
  open,
  onClose,
  onIssued,
  onRead,
}: {
  invoice: InvoiceDetail
  open: boolean
  onClose: () => void
  onIssued: (note: CreditNote) => void
  /** The invoice as read again after a lost answer. */
  onRead: (invoice: InvoiceDetail) => void
}) {
  const most = creditable(invoice)
  const baseline = { amount: moneyInput(Math.min(invoice.outstanding || most, most), invoice.currency), reason: "" }
  const [values, setValues] = useState(baseline)
  const [errors, setErrors] = useState<Record<string, string[]> | null>(null)
  const [formError, setFormError] = useState<string | null>(null)
  const [isSubmitting, setIsSubmitting] = useState(false)
  // Set while an answer is lost, with what had appeared on the invoice to show for it.
  const lost = useRef<Sent | null>(null)
  const [appeared, setAppeared] = useState<Entry[]>([])
  // The credit note sent before the form changed, once it is known to be on the invoice.
  const [before, setBefore] = useState<Entry | null>(null)
  const dirty = open && (values.amount !== baseline.amount || values.reason !== baseline.reason)
  const { guard, dialog: discardDialog } = useDiscardGuard(dirty, {
    title: "Discard this credit note?",
    description: lost.current || before ? "Nothing more is sent." : "Nothing is issued.",
  })
  const money = (amount: number) => formatMoney(amount, invoice.currency)

  /**
   * Reads the invoice again after a lost answer. Closes when the credit note sent is
   * clearly there; otherwise shows what has appeared, for the person to decide on. False
   * when nothing has.
   */
  async function readAgain(sent: Sent, form: { amount: number; text: string }): Promise<boolean> {
    const fresh = await apiClient.adminInvoice(invoice.uuid)
    onRead(fresh)
    const { found, mine } = appearedSince(
      fresh.credit_notes.map((note) => ({ uuid: note.uuid, name: note.number, amount: note.amount, text: note.reason, at: note.issued_at })),
      sent,
    )
    if (mine) {
      lost.current = null
      // A form changed since is another credit note: whether to send it too is their decision.
      if (form.amount !== sent.amount || form.text !== sent.text) {
        setBefore(mine)
        return true
      }
      toast.success(`Credit note ${mine.name} for ${money(mine.amount)} is on the invoice. Nothing more was sent.`)
      onClose()
      return true
    }
    // Shown now, so sending again is their decision, unless something newer turns up.
    for (const entry of found) sent.known.add(entry.uuid)
    setAppeared(found)
    return found.length > 0
  }

  useEffect(() => {
    setValues(baseline)
    setErrors(null)
    setFormError(null)
    setAppeared([])
    setBefore(null)
  }, [open])

  function cancel() {
    if (!isSubmitting) guard(onClose)
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const amount = parseMoney(values.amount, invoice.currency)
    if (!amount || amount > most) {
      setErrors({ amount: [`Enter an amount above 0 and up to ${money(most)}.`] })
      return
    }
    setErrors(null)
    setFormError(null)
    setAppeared([])
    setBefore(null)
    setIsSubmitting(true)
    const form = { amount, text: values.reason.trim() }
    let sent = lost.current
    try {
      if (sent && (await readAgain(sent, form))) return
      sent = { ...form, at: Date.now(), known: sent?.known ?? new Set(invoice.credit_notes.map((note) => note.uuid)) }
      const note = await apiClient.issueCreditNote(invoice.uuid, { amount, reason: form.text })
      lost.current = null
      toast.success(`Credit note ${note.number} issued for ${money(note.amount)}`)
      onIssued(note)
      onClose()
    } catch (error) {
      const fields = validationErrors(error)
      setErrors(fields)
      if (fields) return
      if (!sent || !answerLost(error)) {
        setFormError(errorMessage(error))
        return
      }
      lost.current = sent
      if (!(await readAgain(sent, form).catch(() => false)))
        setFormError("The answer was lost, so the credit note may or may not have been issued. Check the invoice's credit notes before you try again.")
    } finally {
      setIsSubmitting(false)
    }
  }

  const field = (key: string) => fieldMessages(errors, key)?.join(" ")
  // Read again after a lost answer, the invoice may be credited in full by now: then there is nothing to invite.
  const settled = most <= 0
  const nothingLeft = "The invoice is credited in full, so there is no other credit note to issue."

  return (
    <>
      <Dialog open={open} onOpenChange={(next) => !next && cancel()}>
        <DialogContent showCloseButton={!isSubmitting}>
          <DialogHeader>
            <DialogTitle>Credit note for {invoice.number}</DialogTitle>
            <DialogDescription>
              Up to {money(most)}. It first takes off what the invoice still owes ({money(invoice.outstanding)}); the rest
              comes off the account&apos;s next invoice. It is numbered and emailed to the billing contact and owners at once.
            </DialogDescription>
          </DialogHeader>
          <form onSubmit={submit}>
            <FieldGroup>
              <TextField
                label={`Amount (${invoice.currency})`}
                value={values.amount}
                inputMode="decimal"
                className="max-w-40 tabular-nums"
                required
                error={field("amount")}
                onChange={(event) => setValues((current) => ({ ...current, amount: event.target.value }))}
              />
              <TextareaField
                label="Reason"
                value={values.reason}
                maxLength={1000}
                rows={2}
                required
                help="Printed on the credit note."
                error={field("reason")}
                onChange={(event) => setValues((current) => ({ ...current, reason: event.target.value }))}
              />
              {appeared.length ? (
                <AppearedSince entries={appeared} currency={invoice.currency}>
                  {settled ? nothingLeft : "If yours is not there, issue it again. If it is, cancel."}
                </AppearedSince>
              ) : null}
              {before ? (
                <SentBefore entry={before} currency={invoice.currency}>
                  {settled ? nothingLeft : "If this is another credit note, issue it too. If it is the same one, cancel."}
                </SentBefore>
              ) : null}
              {formError ? (
                <Alert variant="destructive">
                  <AlertCircleIcon />
                  <AlertDescription>{formError}</AlertDescription>
                </Alert>
              ) : null}
            </FieldGroup>
            <DialogFooter className="mt-4">
              <Button type="button" variant="outline" onClick={cancel} disabled={isSubmitting}>
                Cancel
              </Button>
              <Button type="submit" disabled={isSubmitting || settled}>
                {isSubmitting ? "Issuing…" : "Issue credit note"}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
      {discardDialog}
    </>
  )
}
