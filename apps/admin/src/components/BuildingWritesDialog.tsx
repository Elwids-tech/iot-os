import { useEffect, useState } from "react"
import { ApiError } from "@iot-os/api-client"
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
import { SwitchField } from "@iot-os/ui/components/form-fields"
import { AlertCircleIcon } from "lucide-react"
import { toast } from "sonner"
import { apiClient } from "../lib/api-client"

/**
 * An organization's switch for writing to a building's server (spec 040, ADR-056).
 * Staff only. It is one of three: the deployment's switch is the platform operator's,
 * and each connection has its own, which the organization's administrators turn on.
 */
export function BuildingWritesDialog({
  organization,
  onClose,
}: {
  organization: { uuid: string; name: string } | null
  onClose: () => void
}) {
  const [enabled, setEnabled] = useState(false)
  const [deployment, setDeployment] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    setEnabled(false)
    setError(null)
    setLoaded(false)
    if (!organization) return
    let active = true
    apiClient
      .adminBuildingWrites(organization.uuid)
      .then((state) => {
        if (!active) return
        setEnabled(state.enabled)
        setDeployment(state.deployment_enabled)
        setLoaded(true)
      })
      .catch(() => active && setError("The setting could not be loaded. Close and try again."))
    return () => {
      active = false
    }
  }, [organization])

  async function save() {
    if (!organization) return
    setBusy(true)
    setError(null)
    try {
      const state = await apiClient.saveAdminBuildingWrites(organization.uuid, enabled)
      toast.success(
        state.enabled
          ? `${organization.name} may write to buildings where a connection allows it`
          : `${organization.name} reads buildings only`,
      )
      onClose()
    } catch (reason) {
      const message = reason instanceof ApiError ? (reason.payload as { message?: string } | null)?.message : undefined
      setError(message ?? "The setting could not be saved. Try again.")
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open={organization !== null} onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent showCloseButton={!busy}>
        <DialogHeader>
          <DialogTitle>Writing to buildings</DialogTitle>
          <DialogDescription>
            Whether {organization?.name} may send commands to a building&apos;s server. Each of its connections still
            needs a write sign-in and its own switch, which the organization&apos;s administrators set.
          </DialogDescription>
        </DialogHeader>
        <FieldGroup>
          <SwitchField
            label="Allow writing to buildings"
            description="Off, every connection of this organization reads only, whatever its own switch says."
            checked={enabled}
            onCheckedChange={setEnabled}
            disabled={busy || !loaded}
            align="end"
          />
          {loaded && !deployment ? (
            <Alert>
              <AlertDescription>
                Writing is turned off for this platform, so nothing is written until the platform operator turns it on
                in the deployment&apos;s settings.
              </AlertDescription>
            </Alert>
          ) : null}
          {error ? (
            <Alert variant="destructive">
              <AlertCircleIcon />
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          ) : null}
        </FieldGroup>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button type="button" onClick={() => void save()} disabled={busy || !loaded}>
            {busy ? "Saving…" : "Save"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
