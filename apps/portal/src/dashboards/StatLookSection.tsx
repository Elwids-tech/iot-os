import type { ReactNode } from "react"
import { AlignCenterIcon, AlignLeftIcon, AlignRightIcon } from "lucide-react"
import type { StatusWidgetConfig } from "@iot-os/api-client"
import { Button } from "@iot-os/ui/components/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@iot-os/ui/components/field"
import { FormSection } from "@iot-os/ui/components/form-fields"
import { SegmentedControl, SegmentedControlItem } from "@iot-os/ui/components/segmented-control"
import { Switch } from "@iot-os/ui/components/switch"
import { cn } from "@iot-os/ui/lib/utils"
import { hasStat, sizeWords, statOf, withoutStat, withStat, type StatSetting, type StatSizeNote } from "./stat"

type Option = { value: string; label: ReactNode; name?: string }

/** How a Stat panel shows all its values. Each choice's default is saved as nothing. */
export function StatLookSection({
  config,
  size,
  onChange,
}: {
  config: StatusWidgetConfig
  /** The size the preview's values settled on, once it has drawn them. */
  size?: StatSizeNote | null
  onChange: (config: StatusWidgetConfig) => void
}) {
  const side = statOf(config, "value_layout") === "side"
  const choice = (setting: StatSetting, label: string, options: Option[], extra: { help?: string; disabled?: boolean; tall?: boolean } = {}) => (
    <Field>
      <FieldLabel id={`stat-${setting}`}>{label}</FieldLabel>
      <SegmentedControl
        aria-labelledby={`stat-${setting}`}
        aria-describedby={extra.help ? `stat-${setting}-help` : undefined}
        className="w-full"
        value={statOf(config, setting)}
        disabled={extra.disabled}
        onValueChange={(value) => onChange(withStat(config, setting, value))}
      >
        {options.map((option) => (
          <SegmentedControlItem
            key={option.value}
            value={option.value}
            aria-label={option.name}
            className={cn("min-w-0 flex-auto px-1.5 max-md:min-w-0", extra.tall && "h-12 flex-1 flex-col gap-0.5 px-0.5")}
          >
            {option.label}
          </SegmentedControlItem>
        ))}
      </SegmentedControl>
      {extra.help && <FieldDescription id={`stat-${setting}-help`}>{extra.help}</FieldDescription>}
    </Field>
  )
  return (
    <FormSection
      level={2}
      title="Look"
      actions={
        <Button variant="link" size="sm" disabled={!hasStat(config)} onClick={() => onChange(withoutStat(config))}>
          Reset to defaults
        </Button>
      }
    >
      <FieldGroup>
        {choice(
          "align",
          "Alignment",
          [
            { value: "left", label: <><AlignLeftIcon aria-hidden />Left</> },
            { value: "center", label: <><AlignCenterIcon aria-hidden />Centre</> },
            { value: "right", label: <><AlignRightIcon aria-hidden />Right</> },
          ],
          { disabled: side, help: side ? "Side by side always puts names left and values right." : undefined },
        )}
        {choice(
          "value_size",
          "Text size",
          [
            { value: "auto", label: "Automatic" },
            { value: "sm", label: "S", name: "S, small" },
            { value: "md", label: "M", name: "M, medium" },
            { value: "lg", label: "L", name: "L, large" },
            { value: "xl", label: "XL", name: "XL, extra large" },
          ],
          {
            help: size
              ? sizeWords(size)
              : "Every value in the panel shares one size.",
          },
        )}
        {choice(
          "unit_style",
          "Unit",
          [
            { value: "small", label: <UnitSample unit="V" caption="Small" />, name: "Small, after the value" },
            { value: "full", label: <UnitSample unit="V" full caption="Full size" />, name: "Full size, after the value" },
            { value: "raised", label: <UnitSample unit="V" raised caption="Raised" />, name: "Raised, after the value" },
            { value: "name", label: <UnitSample caption="By name" />, name: "By name: beside the reading's name" },
            { value: "hidden", label: <UnitSample caption="Hidden" /> },
          ],
          { tall: true },
        )}
        {choice("detail", "Line under the value", [
          { value: "range", label: "Low, high" },
          { value: "change", label: "Change" },
          { value: "average", label: "Average" },
          { value: "none", label: "Nothing" },
        ])}
        {choice(
          "color_mode",
          "Colour",
          [
            { value: "value", label: "Value" },
            { value: "background", label: "Background" },
            { value: "none", label: "Off" },
          ],
          {
            help: {
              value: "A warning or critical value takes its colour.",
              background: "Each tile takes the colour of its band or state, for wall screens.",
              none: "Only the small mark is coloured.",
            }[statOf(config, "color_mode")],
          },
        )}
        {choice("value_layout", "Layout", [
          { value: "stacked", label: "Stacked" },
          { value: "side", label: "Side by side" },
        ])}
        <Field>
          <Field orientation="horizontal">
            <Switch
              id="stat-trend"
              aria-describedby="stat-trend-help"
              checked={config.trend !== false}
              onCheckedChange={(shown) => {
                // Shown is the absent key, so turning it back on leaves nothing behind.
                const { trend: _was, ...rest } = config
                onChange(shown ? rest : { ...rest, trend: false })
              }}
            />
            <FieldLabel htmlFor="stat-trend">Show the trend</FieldLabel>
          </Field>
          <FieldDescription id="stat-trend-help">
            Drawn over the dashboard&apos;s time range where the panel has room.
          </FieldDescription>
        </Field>
      </FieldGroup>
    </FormSection>
  )
}

/** "12 V" as each unit setting draws it, over its name. */
function UnitSample({ unit, full, raised, caption }: { unit?: string; full?: boolean; raised?: boolean; caption: string }) {
  return (
    <>
      <span aria-hidden className="font-mono text-body leading-none">
        12
        {unit && (
          <span className={cn("ml-0.5 font-sans", full ? "" : "text-micro", raised && "relative -top-1.5")}>{unit}</span>
        )}
      </span>
      <span className="text-meta font-normal">{caption}</span>
    </>
  )
}
