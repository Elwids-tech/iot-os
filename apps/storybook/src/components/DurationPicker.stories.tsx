import * as React from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { DurationPicker, type DurationOption } from "@iot-os/ui/components/duration-picker"
import { Field, FieldDescription, FieldLabel } from "@iot-os/ui/components/field"

const meta: Meta<typeof DurationPicker> = { title: "Components/DurationPicker", component: DurationPicker }
export default meta

const now = Date.parse("2026-12-01T10:05:00")
const options: DurationOption[] = [
  { value: "one_hour", label: "1 hour", seconds: 3600 },
  { value: "four_hours", label: "4 hours", seconds: 4 * 3600 },
  { value: "next_morning", label: "Until the next morning", note: "06:00 at the device" },
  { value: "until_released", label: "Until released" },
]

/**
 * How long an override lasts. A choice with a fixed length says when it ends; the others
 * say what ends them. The value shown closed is the one the organization offers first.
 */
export const Override: StoryObj = {
  render: function Render() {
    const [value, setValue] = React.useState("four_hours")
    return (
      <Field className="max-w-xs">
        <FieldLabel htmlFor="override-for">Override for</FieldLabel>
        <DurationPicker id="override-for" value={value} onValueChange={setValue} options={options} now={now} />
        <FieldDescription>The platform puts the equipment back in automatic when it ends.</FieldDescription>
      </Field>
    )
  },
}

/** A length that ends on another day names the day. */
export const AcrossMidnight: StoryObj = {
  render: function Render() {
    const [value, setValue] = React.useState("a_day")
    return (
      <DurationPicker
        aria-label="Mute for"
        value={value}
        onValueChange={setValue}
        now={Date.parse("2026-12-01T22:30:00")}
        options={[
          { value: "two_hours", label: "2 hours", seconds: 7200 },
          { value: "a_day", label: "1 day", seconds: 86400 },
        ]}
      />
    )
  },
}

/** In a dense row, and while nothing can be sent. */
export const SmallAndDisabled: StoryObj = {
  render: () => (
    <div className="flex items-center gap-3">
      <DurationPicker aria-label="Override for" size="sm" value="one_hour" onValueChange={() => {}} options={options} now={now} />
      <DurationPicker aria-label="Override for" size="sm" value="one_hour" onValueChange={() => {}} options={options} now={now} disabled />
    </div>
  ),
}
