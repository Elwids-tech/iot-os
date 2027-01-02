import { useLocation } from "react-router-dom"
import type { Organization } from "@iot-os/api-client"
import { TabBar } from "@iot-os/ui/components/tab-bar"
import { useAlertBell } from "../alerts/bell/AlertBellProvider"
import { sectionPath, type NavigationItem } from "./navigation"
import { tapped, VIA_TAB, type TabMemory } from "./tabMemory"

/** The phone's tab bar: the main screens this person may open, each where they left it (spec 056, US1). */
export function PhoneTabs({ organization, tabs, current, memory }: { organization: Organization; tabs: NavigationItem[]; current?: string; memory: TabMemory }) {
  const { pathname } = useLocation()
  const waiting = useAlertBell()?.summary?.waiting
  return (
    <TabBar
      items={tabs.map((item) => {
        const tap = tapped({ id: item.path, main: sectionPath(organization.uuid, item.path) }, current, pathname, memory)
        return {
          id: item.path,
          label: item.label,
          icon: <item.icon />,
          to: tap === "top" ? sectionPath(organization.uuid, item.path) : tap.to,
          state: VIA_TAB,
          current: item.path === current,
          ...(item.path === "alerts" ? { count: waiting, countLabel: "waiting for you" } : {}),
          ...(tap === "top"
            ? {
                onClick: (event) => {
                  if (event.metaKey || event.ctrlKey || event.shiftKey) return
                  event.preventDefault()
                  window.scrollTo({ top: 0, behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "auto" : "smooth" })
                },
              }
            : {}),
        }
      })}
    />
  )
}
