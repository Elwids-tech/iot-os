/*
 * What the assistant offers on each page: work to start, the ones that fit the page
 * first. The model is pure, so it is tested without the panel; the Ask tab and the
 * assistant's own page draw it and start the work.
 */
import type { AssistantAvailability } from "@iot-os/api-client"
import type { Task } from "./session"

export type SuggestionIcon = "profile" | "automation" | "alert" | "onboarding" | "report" | "help"

export type Suggestion = {
  id: string
  title: string
  description: string
  icon: SuggestionIcon
  task: Task
  /** Goes on with the latest conversation about the work instead of starting one. */
  resume?: boolean
}

export type SuggestionInput = {
  /** The portal path, e.g. /organizations/{org}/devices/{device}/overview. */
  pathname: string
  /** The device profile being viewed. */
  profile?: string
  /** On a device's page, the profile it uses. */
  deviceProfile?: { uuid: string; name: string } | null
  /** The kinds of work this person may do here. */
  kinds: AssistantAvailability["kinds"]
  /** Whether this person may make reports. */
  reports?: boolean
}

const createProfile: Suggestion = {
  id: "profile",
  title: "Create a device profile",
  description: "Describe the device or share its datasheet. I prepare each section for your review.",
  icon: "profile",
  task: { work: { kind: "profile", label: "New device profile" } },
}
const buildAutomation: Suggestion = {
  id: "automation",
  title: "Build an automation",
  description: "Say what should happen and when. I draft the workflow for you to test and activate.",
  icon: "automation",
  task: { work: { kind: "automation", label: "New automation" } },
}
const onboardDevice: Suggestion = {
  id: "onboarding",
  title: "Onboard a device with the assistant",
  description: "Describe the device; it works out how to connect it, from Sparkplug B to a vendor's webhooks or API.",
  icon: "onboarding",
  task: { work: { kind: "onboarding", label: "Device onboarding" } },
}
const draftReport: Suggestion = {
  id: "report",
  title: "Draft a management report",
  description: "Say what it is about and who reads it. I choose the pages and write their messages; you look at it and save it.",
  icon: "report",
  task: { text: "Make a report about how <place or devices> did last month." },
}
const askHelp: Suggestion = {
  id: "help",
  title: "Ask how to use the portal",
  description: "Answers come from the approved guides and link to the steps.",
  icon: "help",
  task: { work: { kind: "general", label: "Using the portal" } },
}
const thresholdAlert: Suggestion = {
  id: "automation.threshold",
  title: "Alert me when a reading crosses a limit",
  description: "For example, email the team when a temperature stays high, and again when it recovers.",
  icon: "alert",
  task: {
    ...buildAutomation.task,
    text: "Email me when the temperature on <device> stays above 60 °C for 5 minutes, and again when it drops below 55 °C.",
  },
}
const geofenceAlert: Suggestion = {
  id: "automation.geofence",
  title: "Alert me when a device leaves an area",
  description: "Email the team when a tracked device crosses a geofence.",
  icon: "alert",
  task: { ...buildAutomation.task, text: "Email me when <device> leaves the <geofence> geofence." },
}

/** A report is drafted in any conversation, so its task names no work. */
const kindOf = (item: Suggestion) => item.task.work?.kind ?? "general"

/** Suggestions for this page first, then the rest of what the assistant can do anywhere. */
export function assistantSuggestions({ pathname, profile, deviceProfile, kinds, reports = false }: SuggestionInput): {
  here: Suggestion[]
  more: Suggestion[]
} {
  const [, root, , section, resource] = pathname.split("/")
  const fits: Suggestion[] = []
  if (root === "organizations")
    switch (section) {
      case "device-profiles":
        fits.push(
          profile
            ? {
                id: "profile.improve",
                title: "Improve this profile",
                description: "Add parameters, units, conversions or calculations, each reviewed before saving.",
                icon: "profile",
                task: { work: { kind: "profile", uuid: profile, label: "This profile" } },
              }
            : createProfile,
        )
        break
      case "devices":
      case "discovery":
        if (resource === "onboard") fits.push(onboardDevice)
        fits.push(
          resource && deviceProfile
            ? {
                id: "profile.device",
                title: `Improve the ${deviceProfile.name} profile`,
                description: "Add readings, units or calculations for every device that uses it, each reviewed before saving.",
                icon: "profile",
                task: { work: { kind: "profile", uuid: deviceProfile.uuid, label: deviceProfile.name } },
              }
            : { ...createProfile, title: "Describe a new kind of device", id: "profile.device" },
          thresholdAlert,
        )
        break
      case "alerts":
        fits.push({ ...thresholdAlert, title: "Set up a new alert" })
        break
      case "settings":
        if (resource === "notifications") fits.push({ ...thresholdAlert, title: "Set up a new alert" })
        break
      case "dashboards":
      case "home":
        fits.push(thresholdAlert)
        break
      case "automation":
        fits.push(buildAutomation, thresholdAlert)
        break
      case "reports":
        if (!reports) break
        fits.push(
          resource
            ? {
                id: "report.change",
                title: "Change this report",
                description: "Say what to add, leave out or show differently. You see the pages before anything is saved.",
                icon: "report",
                task: { text: "In this report, " },
              }
            : draftReport,
        )
        break
      case "geofences":
        fits.push(geofenceAlert)
        break
      case "hierarchy":
        fits.push({ ...thresholdAlert, title: "Alert on a point in this place" })
        break
      case "device-adapters":
        fits.push(
          resource && resource !== "new"
            ? {
                id: "adapter",
                title: "Continue onboarding this adapter",
                description: "It reads the captured samples, drafts the decoder and settings, and says what is left.",
                icon: "onboarding",
                task: { work: { kind: "onboarding", uuid: resource, label: "This adapter" } },
                resume: true,
              }
            : onboardDevice,
        )
        break
    }
  const here = fits.filter((item) => kinds[kindOf(item)])
  // The universal tasks follow, minus any the page already offers in another form.
  const offered = new Set(here.filter((item) => item.icon !== "report").map(kindOf))
  const more = [onboardDevice, createProfile, buildAutomation, askHelp].filter(
    (item) => kinds[kindOf(item)] && !offered.has(kindOf(item)),
  )
  return { here, more }
}

/** What can be started from the assistant's own page. */
export const startTasks = (kinds: AssistantAvailability["kinds"], reports = false) =>
  [onboardDevice, createProfile, buildAutomation, thresholdAlert, ...(reports ? [draftReport] : []), askHelp].filter((item) => kinds[kindOf(item)])
