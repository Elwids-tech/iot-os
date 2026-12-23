import { useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { Share2Icon } from "lucide-react"
import { Button } from "@iot-os/ui/components/button"
import { GuideMarker } from "@iot-os/ui/components/guide-marker"

const meta: Meta<typeof GuideMarker> = { title: "Components/GuideMarker", component: GuideMarker }
export default meta

/**
 * One step of a tour from the guides. The control is outlined and the marker says what to do
 * beside it; the person presses the control themselves.
 */
export const OnAControl: StoryObj = {
  render: function Marked() {
    const [control, setControl] = useState<HTMLElement | null>(null)
    const [open, setOpen] = useState(true)
    return (
      <div className="flex h-60 items-start justify-center pt-6">
        <Button ref={setControl} variant="outline">
          <Share2Icon data-icon="inline-start" />
          Share
        </Button>
        {open && control && (
          <GuideMarker
            target={control}
            step={1}
            steps={4}
            onStop={() => setOpen(false)}
            actions={
              <Button size="sm" variant="outline">
                Next
              </Button>
            }
          >
            Choose Share.
          </GuideMarker>
        )}
      </div>
    )
  },
}

/** A control that is not on the page: the step is still written, and nothing is marked. */
export const WithoutAControl: StoryObj = {
  render: () => (
    <div className="h-60">
      <GuideMarker target={null} step={2} steps={4} onStop={() => {}} actions={<Button size="sm" variant="outline">Next</Button>}>
        <p>Add a person or a role.</p>
        <p className="mt-1 text-meta text-muted-foreground">This control is not on the page right now.</p>
      </GuideMarker>
    </div>
  ),
}
