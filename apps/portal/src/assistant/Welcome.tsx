import type { DeviceAdapter } from "@iot-os/api-client"
import { skipToken, useQuery } from "@tanstack/react-query"
import { Button } from "@iot-os/ui/components/button"
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@iot-os/ui/components/card"
import { useAssistant } from "./session"
import type { WorkKind } from "./work"

const texts: Record<WorkKind, { title: string; description: string; starters: string[] }> = {
  onboarding: {
    title: "What are you connecting?",
    description:
      "Describe the device or attach the vendor’s documentation. I work out how it connects and propose each step for your review.",
    starters: [
      "Our trackers report position and battery, but the data is only in the vendor’s REST API.",
      "The vendor’s cloud can send our sensor readings to a webhook.",
      "The devices speak Sparkplug B over MQTT.",
    ],
  },
  profile: {
    title: "Build a profile together",
    description:
      "Describe the device or share its datasheet: its purpose, model and what it measures. I ask for the missing details and prepare each section for your review. Nothing is published for you.",
    starters: [],
  },
  automation: {
    title: "Describe the behavior you want",
    description:
      "I can use available devices, their controls and saved geofences. For example: “When the delivery van enters the depot, turn on the yard light for 10 minutes.”",
    starters: [],
  },
  general: {
    title: "Ask how to use the portal",
    description: "Answers come from the approved guides and link to the steps.",
    starters: [],
  },
}

/** How a chosen kind of work starts: what to say first, and examples to edit. */
export function Welcome({ kind, uuid }: { kind: WorkKind; uuid?: string }) {
  const { org, attached, updateDraft } = useAssistant()
  const adapter = useQuery<DeviceAdapter>({
    queryKey: ["adapter", org, uuid],
    queryFn: skipToken,
    enabled: kind === "onboarding" && !!uuid,
  }).data
  const text = texts[kind]
  const continued = kind === "onboarding" && !!uuid
  const starters = continued
    ? ["What is left to set up?", "Draft the decoder from the captured samples."]
    : kind === "automation" && attached?.graph.nodes.length
      ? ["Explain this workflow and point out any missing configuration."]
      : text.starters
  return (
    <Card>
      <CardHeader>
        <CardTitle>{continued ? `Continue setting up ${adapter?.name ?? "this adapter"}` : text.title}</CardTitle>
        <CardDescription>
          {continued
            ? "I read its samples and checklist, draft the decoder and settings, and say what is left."
            : text.description}
        </CardDescription>
      </CardHeader>
      {starters.length > 0 && (
        <CardContent className="flex flex-col gap-2">
          {starters.map((starter) => (
            <Button
              key={starter}
              variant="outline"
              className="h-auto justify-start whitespace-normal py-2 text-left"
              onClick={() => updateDraft({ text: starter })}
            >
              {starter}
            </Button>
          ))}
        </CardContent>
      )}
    </Card>
  )
}
