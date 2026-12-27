import { useDeviceOrganization } from "../devices/shared"

/** Whether the person may save geofences and retry their activation: the API asks for both device permissions. */
export function useFenceAccess() {
  const { capabilities, query } = useDeviceOrganization()
  return { mayChange: capabilities.manage && capabilities.activate, query }
}
