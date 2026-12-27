import * as React from "react"
import type { Meta, StoryObj } from "@storybook/react-vite"
import { ColorControl, ColorWords } from "@iot-os/ui/components/color-control"
import { ControlNote, type ControlState } from "@iot-os/ui/components/control-tile"
import {
  ChoiceControl,
  ListControl,
  NumberControl,
  SliderControl,
  SwitchControl,
  TextControl,
} from "@iot-os/ui/components/controls"
import { Button } from "@iot-os/ui/components/button"
import { StatusMark } from "@iot-os/ui/components/status-mark"

const meta: Meta = { title: "Components/DeviceControls" }
export default meta

const MODES = ["Solid", "Blink", "Strobe"].map((label) => ({ value: label, label }))
const SCENES = ["Daylight", "Reading", "Evening", "Night", "Cleaning", "Presentation", "Emergency", "Off hours"].map((label) => ({
  value: label,
  label,
}))
const wait = (ms: number) => new Promise<void>((done) => setTimeout(done, ms))

type Lamp = { power: boolean; brightness: number; temperature: number; mode: string; scene: string; color: string; message: string; interval: number }

/** A lamp that takes a second and a half to report what it was set to, as a real one does. */
function useLamp() {
  const [lamp, setLamp] = React.useState<Lamp>({
    power: true,
    brightness: 64,
    temperature: 21.5,
    mode: "Solid",
    scene: "Evening",
    color: "#2F80ED",
    message: "Meeting in progress",
    interval: 60,
  })
  const [asked, setAsked] = React.useState<Partial<Lamp>>({})
  return function control<K extends keyof Lamp>(key: K, read: (text: string) => Lamp[K], words: (value: Lamp[K]) => React.ReactNode = String) {
    const target = asked[key] as Lamp[K] | undefined
    return {
      value: lamp[key],
      target: target ?? null,
      state: (target === undefined ? "ready" : "waiting") as ControlState,
      note: target === undefined ? undefined : <ControlNote tone="waiting">Setting to {words(target)}…</ControlNote>,
      onSet: async (text: string) => {
        const value = read(text)
        await wait(250)
        setAsked((now) => ({ ...now, [key]: value }))
        setTimeout(() => {
          setLamp((now) => ({ ...now, [key]: value }))
          setAsked(({ [key]: _done, ...rest }) => rest as Partial<Lamp>)
        }, 1500)
      },
    }
  }
}

function Family({ columns = 4 }: { columns?: number }) {
  const control = useLamp()
  const number = (min: number, max: number) => (text: string) => {
    const value = Number(text)
    if (!text.trim() || !Number.isFinite(value)) throw new Error("Enter a valid number.")
    if (value < min || value > max) throw new Error(`Enter a value from ${min} to ${max}.`)
    return value
  }
  return (
    <div className="grid gap-2" style={{ gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` }}>
      <SwitchControl name="Power" {...control("power", (text) => text === "true", (on) => (on ? "On" : "Off"))} />
      <SliderControl name="Brightness" unit="%" integer min={0} max={100} step={1} {...control("brightness", number(0, 100), (v) => `${v} %`)} />
      <NumberControl name="Target temperature" unit="°C" min={16} max={28} step={0.5} {...control("temperature", number(16, 28), (v) => `${v} °C`)} />
      <ChoiceControl name="Mode" options={MODES} {...control("mode", String)} />
      <ListControl name="Scene" options={SCENES} {...control("scene", String)} />
      <ColorControl
        name="Color"
        {...control(
          "color",
          (text) => {
            if (!/^#[0-9A-F]{6}$/i.test(text)) throw new Error("Enter a colour as #RRGGBB.")
            return text
          },
          (hex) => <ColorWords hex={hex} />,
        )}
      />
      <TextControl name="Display message" {...control("message", String, (text) => `“${text}”`)} />
      <NumberControl name="Reporting interval" unit="s" integer {...control("interval", number(1, 86400), (v) => `${v} s`)} />
    </div>
  )
}

/** Every kind of control. Change one: it keeps the reported value until the lamp reports the new one. */
export const AllKinds: StoryObj = { name: "Family", render: () => <Family /> }

/** One column, as on a phone. */
export const OneColumn: StoryObj = {
  render: () => (
    <div className="max-w-sm">
      <Family columns={1} />
    </div>
  ),
}

const failed = (words: React.ReactNode, why: string) => (
  <ControlNote tone="failed">
    Not set to {words}. {why} <span className="whitespace-nowrap text-muted-foreground">2 min ago</span>
  </ControlNote>
)
const LATE = "The device did not confirm it in time."
const REFUSED = "The device refused the value."
const states: { title: string; state: ControlState; value: boolean; waiting?: boolean; fails?: boolean }[] = [
  { title: "Reported", state: "ready", value: true },
  { title: "Waiting for the device", state: "waiting", value: true, waiting: true },
  { title: "Not set", state: "ready", value: true, fails: true },
  { title: "Device offline", state: "off", value: true },
  { title: "No permission", state: "view", value: true },
  { title: "No reading yet", state: "off", value: false },
]

/** Each control in each state. The value is always what the device reported last, never what was asked for. */
export const States: StoryObj = {
  render: () => (
    <div className="grid grid-cols-6 gap-2">
      {states.map(({ title, state, value, waiting, fails }) => {
        const note = (words: React.ReactNode, why: string) =>
          waiting ? <ControlNote tone="waiting">Setting to {words}…</ControlNote> : fails ? failed(words, why) : value ? undefined : <ControlNote>No reading yet</ControlNote>
        const set = { state, onSet: () => {} }
        return (
          <div key={title} className="grid grid-rows-[auto_repeat(7,8.75rem)] gap-2">
            <h3 className="text-meta font-semibold">{title}</h3>
            <SwitchControl name="Power" value={value || null} note={note("Off", LATE)} {...set} />
            <SliderControl name="Brightness" unit="%" min={0} max={100} value={value ? 64 : null} target={80} note={note("80 %", LATE)} {...set} />
            <NumberControl name="Target temperature" unit="°C" min={16} max={28} step={0.5} value={value ? 21.5 : null} note={note("23 °C", REFUSED)} {...set} />
            <ChoiceControl name="Mode" options={MODES} value={value ? "Solid" : null} target="Blink" note={note("Blink", REFUSED)} {...set} />
            <ListControl name="Scene" options={SCENES} value={value ? "Evening" : null} note={note("Night", LATE)} {...set} />
            <ColorControl name="Color" value={value ? "#2F80ED" : null} note={note(<ColorWords hex="#E8710A" />, LATE)} {...set} />
            <TextControl name="Display message" value={value ? "Meeting in progress" : null} note={note("“Back at 14:00”", REFUSED)} {...set} />
          </div>
        )
      })}
    </div>
  ),
}

/** One bar is the colour, its code and the way to change it. Press it to open the picker. */
export const Colour: StoryObj = {
  render: function Render() {
    const control = useLamp()
    return (
      <div className="max-w-64">
        <ColorControl name="Color" {...control("color", String, (hex) => <ColorWords hex={hex} />)} />
      </div>
    )
  },
}

/** A name of any length is read in full, and more about a control goes under a hairline. */
export const LongNameAndMore: StoryObj = {
  render: () => (
    <div className="grid max-w-xl grid-cols-2 gap-2">
      <NumberControl
        name="Supply air temperature setpoint for the second floor meeting rooms, north side"
        value={21.5}
        unit="°C"
        min={16}
        max={28}
        onSet={() => {}}
      />
      <ChoiceControl name="Mode" options={["Auto", "Manual"].map((label) => ({ value: label, label }))} value="Manual" onSet={() => {}}>
        <StatusMark tone="warning">Out of automatic</StatusMark>
        <Button variant="outline" size="sm" className="self-start">
          Release to automatic
        </Button>
      </ChoiceControl>
    </div>
  ),
}

/** In a form that saves on its own every change is handed over at once, and there is no Set. */
export const InAForm: StoryObj = {
  render: function Render() {
    const [value, setValue] = React.useState({ brightness: 20, color: "#34C759", temperature: 21 })
    return (
      <div className="flex max-w-xs flex-col gap-2">
        <SliderControl name="Brightness" unit="%" min={0} max={100} step={1} live value={value.brightness} onSet={(text) => setValue((now) => ({ ...now, brightness: Number(text) }))} />
        <NumberControl name="Target temperature" unit="°C" min={16} max={28} step={0.5} live value={value.temperature} onSet={(text) => setValue((now) => ({ ...now, temperature: Number(text) }))} />
        <ColorControl name="Colour" live value={value.color} onSet={(text) => setValue((now) => ({ ...now, color: text }))} />
      </div>
    )
  },
}
