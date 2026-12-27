type Revision = { draft_revision: number; pending_operation_uuid?: string | null; archived_at?: string | null }
type Live = Revision & { deployment_status?: string; desired_deployment_uuid?: string | null; active_revision?: number | null }

/**
 * Running, or being applied. A refused activation leaves the earlier execution running (its
 * deployment is desired again); with none running, it runs nothing and needs activating again.
 */
export const isRunning = (live?: Live): live is Live => Boolean(live?.desired_deployment_uuid) && live?.deployment_status !== "failed"

/** Activation saves pending edits first and reviews the saved values. A tab-local simulation is optional. */
export function activationUnavailableReason({ busy, empty, saved, live, stale, moved, off }: { busy: boolean; empty: boolean; saved?: Revision; live?: Revision; stale?: boolean; moved?: boolean; off?: boolean }): string | undefined {
  if (busy) return "Wait for the current operation to finish."
  if (live?.archived_at) return "Restore this automation before activating it."
  // Automations are turned off in the organization; one may have moved here (spec 031 FR-039).
  if (off) return "Turn on automations in this organization before activating it."
  if (empty) return "Add nodes before activation."
  if (live && saved && live.draft_revision !== saved.draft_revision) return "Review the latest saved revision before activation."
  if (live?.pending_operation_uuid) return "Wait for the current deployment to finish."
  // A bound device moved to another organization (spec 031): the API refuses activation until it is removed.
  if (moved) return "A device it uses moved to another organization. Remove it before activation."
  // Deploy would fail with binding_changed.
  if (stale) return "A device changed since this automation was set up. Use its current configuration before activation."
  return undefined
}

type CommandGrant = { expires_at: string | null }
export type DeployOperation = { operation_uuid: string; target_state: string; draft_revision: number; expected_generation: number; command_grants: CommandGrant[] }

/**
 * Whether two sets of grants are the same choice. An expiry is counted from the click, in whole
 * days, so the same choice made again differs by far less than the half day that sets them apart.
 */
function sameGrants(sent: CommandGrant[], now: CommandGrant[]) {
  return sent.length === now.length && sent.every((grant, index) => {
    const { expires_at: before, ...was } = grant
    const { expires_at: after, ...is } = now[index]
    const sameExpiry = before === null || after === null ? before === after : Math.abs(Date.parse(after) - Date.parse(before)) < 43_200_000
    return sameExpiry && JSON.stringify(was) === JSON.stringify(is)
  })
}

/**
 * The unconfirmed deployment request that a new click may send again: only one that asks for the
 * same thing. A failed activation must never be what Disable sends.
 */
export function repeatable(pending: DeployOperation | undefined, target: "active" | "inactive", draftRevision: number, grants: CommandGrant[]): DeployOperation | undefined {
  return pending?.target_state === target && pending.draft_revision === draftRevision && sameGrants(pending.command_grants, grants) ? pending : undefined
}

/** The API answered that it will not run this request, so there is nothing to confirm or resend. */
export const refused = (status: number) => status >= 400 && status < 500

/**
 * Whether a running automation has graph edits or a saved revision that is not running yet. Layout
 * edits (positions, node names) never reach the runtime, so they alone leave nothing to apply.
 */
export function unappliedChanges({ dirty, saved, live }: { dirty: boolean; saved?: Revision; live?: Live }): boolean {
  if (!isRunning(live)) return false
  return dirty || live.active_revision !== saved?.draft_revision
}
