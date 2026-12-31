import { configurationProfile, type DeviceConfiguration, type DeviceDetail } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { RelativeTime } from "@iot-os/ui/components/freshness"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@iot-os/ui/components/sheet"
import { StatusMark } from "@iot-os/ui/components/status-mark"
import { configurationChanges, configured } from "./mapping"

/** A stored configuration, ready to compare with another or with the draft. */
export function storedConfiguration(c: DeviceConfiguration) {
  const { profile, parameters } = configurationProfile(c)
  return configured(c.definition, {
    profile: {
      uuid: c.profile_uuid ?? profile.uuid,
      name: c.profile_name ?? profile.name,
      revision: c.profile_revision ?? profile.revision,
    },
    parameters,
  })
}

/** Each configuration this device has had, newest first, with what it changed. */
export function ConfigurationHistory({
  device,
  open,
  onClose,
  onRollback,
  blocked,
}: {
  device: DeviceDetail
  open: boolean
  onClose: () => void
  /** Absent for people who cannot apply configurations. */
  onRollback?: (configurationUuid: string) => void
  /** Why no rollback can start now. */
  blocked?: string
}) {
  const newestFirst = [...device.configurations].sort((a, b) => b.revision - a.revision)
  return (
    <Sheet open={open} onOpenChange={(next) => !next && onClose()}>
      <SheetContent
        className="overflow-y-auto sm:max-w-lg"
        onOpenAutoFocus={(event) => {
          event.preventDefault()
          ;(event.currentTarget as HTMLElement).focus()
        }}
      >
        <SheetHeader>
          <SheetTitle>Configuration history</SheetTitle>
          <SheetDescription>What each configuration of {device.name} changed.</SheetDescription>
        </SheetHeader>
        <div className="flex flex-col gap-4 px-4 pb-6">
          {onRollback && blocked && <p className="text-sm text-muted-foreground">{blocked}</p>}
          <ol className="flex flex-col divide-y">
            {newestFirst.map((c, index) => {
              const now = storedConfiguration(c)
              const older = newestFirst[index + 1]
              const changes = older ? configurationChanges(storedConfiguration(older), now) : null
              const applied = device.applied_configuration_uuid === c.uuid
              return (
                <li key={c.uuid} aria-label={`Configuration ${c.revision}`} className="flex flex-col gap-1.5 py-4 first:pt-0">
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                    <h3 className="text-heading">Configuration {c.revision}</h3>
                    {applied ? (
                      <StatusMark tone="good">Applied</StatusMark>
                    ) : (
                      device.desired_configuration_uuid === c.uuid && <StatusMark tone="warning">Requested</StatusMark>
                    )}
                    {onRollback && !applied && (
                      <Button
                        variant="outline"
                        size="sm"
                        className="ml-auto"
                        disabled={Boolean(blocked)}
                        aria-label={`Roll back to configuration ${c.revision}`}
                        onClick={() => onRollback(c.uuid)}
                      >
                        Roll back
                      </Button>
                    )}
                  </div>
                  <p className="text-meta text-muted-foreground">
                    {now.profile.name}, revision {now.profile.revision} · <RelativeTime at={c.created_at} />
                  </p>
                  {changes?.length ? (
                    <ul className="flex list-disc flex-col gap-0.5 pl-4 text-sm">
                      {changes.map((change) => (
                        <li key={change} className="wrap-anywhere">
                          {change}
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <p className="text-sm text-muted-foreground">
                      {changes
                        ? "Same readings and commands as the one before."
                        : `${now.mappings.length === 1 ? "1 reading" : `${now.mappings.length} readings`} connected.`}
                    </p>
                  )}
                </li>
              )
            })}
          </ol>
        </div>
      </SheetContent>
    </Sheet>
  )
}
