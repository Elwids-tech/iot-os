---
{
  "slug": "profile-parameters",
  "title": "Define parameters and unit conversions",
  "section": "Device profiles",
  "contexts": [
    "device-profiles.parameters",
    "device-profiles.parameters.basics",
    "device-profiles.parameters.behavior",
    "device-profiles.parameters.validation",
    "device-profiles.parameters.advanced"
  ],
  "keywords": [
    "parameter",
    "unit",
    "conversion",
    "Celsius",
    "Fahrenheit",
    "multiplier",
    "offset",
    "reported",
    "writable",
    "validation",
    "energy meter",
    "phase"
  ],
  "required_capabilities": [
    "profiles.view"
  ],
  "revision": 2,
  "summary": "Parameters give incoming values meaningful names, types, units, validation rules, and optional writable behavior.",
  "questions": [
    "How do I convert incoming units?",
    "What is the difference between reported and writable?",
    "How do I mark the phases of an energy meter?"
  ]
}
---
## Purpose
Parameters give incoming values meaningful names, types, units, validation rules, and optional writable behavior.

## Before you start
Know the incoming data type and unit. Do not assume a device can accept a command merely because it reports a value.

## Steps
1. Open **Parameters** and add or edit a parameter.
2. In **Basics**, choose its key, label, kind, data type, and unit.
3. In **Behavior**, describe supported reporting or writable behavior.
4. Use **Validation** for appropriate bounds and checks; use **Advanced** only for needed advanced settings.
5. For a numeric read-only measurement or counter, configure incoming conversion when needed. Stored value = incoming value × multiplier + offset.
6. Check a sample input/output, save, and validate.

## Mark totals and groups
Under **Behavior**, **Stands for** says what a number is of its device: **The whole device**, or **One of a group** with the group's name, such as a phase, a zone or a pump. Ready-made dashboard cards find their readings by these marks and the unit, and never guess from names.

For an energy meter:

- Mark the energy counter as the whole device.
- Give each phase's current the group of its phase, such as L1, and its voltage the same group. If there is only one phase, mark both as the whole device.
- Voltages are between a phase and neutral. Voltages between two phases would make the apparent power too high.
- Mark the apparent power as the whole device if the meter gives it. If not, the card adds up volts times amps of the phases.
- Two readings with the same unit and the same mark cannot be told apart, so the card asks you to correct them.

Marks take effect on a device when the new version of the profile is put on it.

## Expected result
The saved definition explains how to interpret and validate values. Conversion changes stored numeric values; a unit label alone only names the unit.

## Troubleshooting
Incorrect readings can come from confusing incoming and stored units or applying a conversion twice. Verify an actual sample. Read-only parameters cannot be used as writable commands.

## Related guides
[Read the related guide](/help/device-configuration)
