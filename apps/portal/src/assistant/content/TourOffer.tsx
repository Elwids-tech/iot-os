import type { AssistantRun, HelpTour } from "@iot-os/api-client"
import { ActionCard } from "@iot-os/ui/components/action-card"
import { MousePointerClickIcon } from "lucide-react"
import { ShowMe, useTour, type TourItems } from "../../help/tour"
import { useAssistant } from "../session"
import { subjectsInOrder } from "../work"

const sections = { dashboard: "dashboards", report: null, profile: "device-profiles", automation: "automation", onboarding: null, general: null } as const

/** The dashboard, device or profile this conversation is about, for a tour of its page. */
function useItems(run: AssistantRun): TourItems {
  const { detail } = useAssistant()
  const items: TourItems = {}
  for (const subject of subjectsInOrder(detail)) {
    const section = sections[subject.kind]
    if (section && subject.target && subject.allowed && !subject.removed) items[section] = subject.target.uuid
  }
  const devices = run.used?.flatMap((used) => used.devices ?? []) ?? []
  if (new Set(devices.map((device) => device.uuid)).size === 1) items.devices = devices[0].uuid
  return items
}

/** An answer's offer to show it on the pages themselves. The written steps are in the answer. */
export function TourOffer({ tour, run }: { tour: HelpTour; run: AssistantRun }) {
  const { running } = useTour()
  const items = useItems(run)
  const now = running?.tour.id === tour.id ? running.step : null
  return (
    <ActionCard
      icon={MousePointerClickIcon}
      label={now === null ? "Shown on the page" : `Step ${now + 1} of ${tour.steps.length}`}
      title={tour.title}
      description={now === null ? "I open the page and mark each control. You do each step." : tour.steps[now].text}
    >
      <ShowMe tour={tour} items={items} />
    </ActionCard>
  )
}
