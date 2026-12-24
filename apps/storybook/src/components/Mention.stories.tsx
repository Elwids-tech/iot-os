import { useState } from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { Bubble, BubbleContent } from "@iot-os/ui/components/bubble"
import { InputGroup } from "@iot-os/ui/components/input-group"
import { Mention, MentionTextarea } from "@iot-os/ui/components/mention"
import { CpuIcon, WorkflowIcon } from "lucide-react"

const names = ["@Humidity sensor 1", "@Humidity too high"]

/** Only what is really there gets a tag: "@nobody" stays as it is typed. */
function Example() {
  const [text, setText] = useState("Why did @Humidity too high start for @Humidity sensor 1, and who is @nobody?")
  const mentions = names
    .map((name) => ({ start: text.indexOf(name), end: text.indexOf(name) + name.length }))
    .filter(({ start }) => start >= 0)
    .sort((a, b) => a.start - b.start)
  return (
    <div className="flex max-w-md flex-col gap-6">
      <InputGroup className="h-auto">
        <MentionTextarea aria-label="Message" value={text} mentions={mentions} onChange={(event) => setText(event.target.value)} />
      </InputGroup>
      <Bubble align="end" variant="tinted">
        <BubbleContent>
          Why did{" "}
          <Mention asChild>
            <a href="#automation">
              <WorkflowIcon />
              Humidity too high
            </a>
          </Mention>{" "}
          start for{" "}
          <Mention asChild>
            <a href="#device">
              <CpuIcon />
              Humidity sensor 1
            </a>
          </Mention>
          , and who is @nobody?
        </BubbleContent>
      </Bubble>
    </div>
  )
}

const meta = { title: "Components/Mention", component: Example } satisfies Meta<typeof Example>
export default meta
export const InABoxAndInAMessage: StoryObj<typeof meta> = {}
