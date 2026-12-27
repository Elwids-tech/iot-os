import { useState } from "react";
import type { OpcuaCommandPoint, PointMap, PointMapCommand, PointMapReading } from "@iot-os/api-client";
import { Alert, AlertDescription } from "@iot-os/ui/components/alert";
import { Button } from "@iot-os/ui/components/button";
import { FieldDescription, FieldGroup } from "@iot-os/ui/components/field";
import { CheckboxField, SelectField, SwitchField, TextField } from "@iot-os/ui/components/form-fields";
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@iot-os/ui/components/sheet";
import { commandIssues, defaultCommand } from "./model";

const numberOf = (text: string) => (text.trim() === "" ? Number.NaN : Number(text));

/**
 * What the platform may send to one point (spec 040 US1): its limits, filled from the
 * server and narrowable only, the reading that shows what it is set to, and whether
 * writing it takes the equipment out of automatic. Nothing is sent from here; the
 * command is part of the point map and goes live when its revision is deployed.
 */
export function CommandPanel({
  map,
  reading,
  point,
  disabled,
  onSave,
  onClose,
}: {
  map: PointMap;
  /** The reading being set up; null closes the panel. */
  reading: PointMapReading | null;
  /** What the server allows of its point. */
  point: OpcuaCommandPoint | null | undefined;
  disabled: boolean;
  onSave: (command: PointMapCommand | null) => void;
  onClose: () => void;
}) {
  return (
    <Sheet open={reading !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="overflow-y-auto">
        {reading && <CommandForm key={reading.key} map={map} reading={reading} point={point} disabled={disabled} onSave={onSave} onClose={onClose} />}
      </SheetContent>
    </Sheet>
  );
}

function CommandForm({
  map,
  reading,
  point,
  disabled,
  onSave,
  onClose,
}: {
  map: PointMap;
  reading: PointMapReading;
  point: OpcuaCommandPoint | null | undefined;
  disabled: boolean;
  onSave: (command: PointMapCommand | null) => void;
  onClose: () => void;
}) {
  const start = reading.command ?? defaultCommand(reading, point ?? { writable: true, limits: null, states: null });
  const [low, setLow] = useState(String(start.limits?.[0] ?? ""));
  const [high, setHigh] = useState(String(start.limits?.[1] ?? ""));
  const [states, setStates] = useState<number[]>(start.states ?? []);
  const [stateKey, setStateKey] = useState(start.state_key);
  const [override, setOverride] = useState(start.override !== undefined);
  const [automatic, setAutomatic] = useState(String(start.override?.automatic ?? (reading.data_type === "boolean" ? "false" : "")));
  const [shown, setShown] = useState(false);

  const labels = point?.states ?? null;
  // The states the server names, and those the command already has.
  const named = labels?.flatMap((name, value) => (name === null ? [] : [value])) ?? [];
  const offered = [...new Set([...named, ...(reading.command?.states ?? []), ...states])].sort((a, b) => a - b);
  const stateLabel = (value: number) => (labels?.[value] ? `${labels[value]} (${value})` : String(value));
  const command: PointMapCommand = {
    state_key: stateKey,
    ...(reading.data_type === "number" ? { limits: [numberOf(low), numberOf(high)] as [number, number] } : {}),
    ...(reading.data_type === "state" ? { states: [...states].sort((a, b) => a - b) } : {}),
    ...(override ? { override: { automatic: reading.data_type === "boolean" ? automatic === "true" : numberOf(automatic) } } : {}),
  };
  const issues = commandIssues(reading, command, point);
  const serverLimits = point?.limits ? `${point.limits[0]} to ${point.limits[1]}${reading.unit ? ` ${reading.unit}` : ""}` : null;

  return (
    <form
      className="flex min-h-full flex-col"
      onSubmit={(event) => {
        event.preventDefault();
        setShown(true);
        if (!issues.length) onSave(command);
      }}
    >
      <SheetHeader>
        <SheetTitle>Command: {reading.name || reading.key}</SheetTitle>
        <SheetDescription>
          What the platform may send to this point on every device of the map. It takes effect when the point map is deployed, and only where writing is turned on.
        </SheetDescription>
      </SheetHeader>
      <FieldGroup className="px-4">
        {reading.data_type === "number" && (
          <>
            <div className="grid grid-cols-2 gap-3">
              <TextField label="Lowest value" inputMode="decimal" value={low} onChange={(e) => setLow(e.target.value)} disabled={disabled} />
              <TextField label="Highest value" inputMode="decimal" value={high} onChange={(e) => setHigh(e.target.value)} disabled={disabled} />
            </div>
            <FieldDescription>
              {serverLimits ? `The server allows ${serverLimits}. You can narrow that, never widen it.` : "The server gives no range for this point, so these limits are the only ones the platform keeps."}
            </FieldDescription>
          </>
        )}
        {reading.data_type === "state" && (
          <div className="flex flex-col gap-2">
            <span className="text-heading">States that may be sent</span>
            {offered.length === 0 && <FieldDescription>The server lists no states for this point.</FieldDescription>}
            {offered.map((value) => (
              <CheckboxField
                key={value}
                label={stateLabel(value)}
                checked={states.includes(value)}
                disabled={disabled}
                onCheckedChange={(checked) => setStates((current) => (checked ? [...current, value] : current.filter((s) => s !== value)))}
              />
            ))}
          </div>
        )}
        {reading.data_type === "boolean" && <FieldDescription>A true or false point: the platform may send either.</FieldDescription>}
        <SelectField
          label="Reading that shows what it is set to"
          value={stateKey}
          onChange={setStateKey}
          disabled={disabled}
          options={map.readings.map((r) => ({ value: r.key, label: r.key === reading.key ? `${r.name || r.key} (this reading)` : r.name || r.key }))}
          help="A command counts as done only when this reading reports the value sent. For a setpoint it is the setpoint itself."
        />
        <SwitchField
          label="Takes the equipment out of automatic"
          description="For a mode or a hand switch. The platform then lists the equipment as overridden and knows what releasing it means."
          checked={override}
          onCheckedChange={setOverride}
          disabled={disabled}
          align="end"
        />
        {override &&
          (reading.data_type === "boolean" ? (
            <SelectField label="Value that means automatic" value={automatic} onChange={setAutomatic} disabled={disabled} options={[{ value: "false", label: "Off (false)" }, { value: "true", label: "On (true)" }]} />
          ) : reading.data_type === "state" ? (
            <SelectField label="State that means automatic" value={automatic} onChange={setAutomatic} disabled={disabled} options={states.map((value) => ({ value: String(value), label: stateLabel(value) }))} />
          ) : (
            <TextField label="Value that means automatic" inputMode="decimal" value={automatic} onChange={(e) => setAutomatic(e.target.value)} disabled={disabled} />
          ))}
        {shown && issues.length > 0 && (
          <Alert variant="destructive">
            <AlertDescription>{issues.join(" ")}</AlertDescription>
          </Alert>
        )}
      </FieldGroup>
      <SheetFooter className="sm:flex-row sm:flex-wrap">
        {!disabled && <Button type="submit">{reading.command ? "Save command" : "Make it a command"}</Button>}
        {!disabled && reading.command && (
          <Button type="button" variant="outline" onClick={() => onSave(null)}>
            Make read only
          </Button>
        )}
        <Button type="button" variant="ghost" onClick={onClose}>
          {disabled ? "Close" : "Cancel"}
        </Button>
      </SheetFooter>
    </form>
  );
}
