---
{
  "slug": "device-controls",
  "title": "Change a writable device setting",
  "section": "Devices",
  "contexts": [
    "devices.controls"
  ],
  "keywords": [
    "controls",
    "writable",
    "RGB",
    "colour",
    "setting",
    "switch",
    "slider",
    "desired",
    "observed"
  ],
  "required_capabilities": [
    "devices.view"
  ],
  "revision": 3,
  "summary": "The **Controls** tab offers supported controls for writable parameters from the applied device configuration.",
  "questions": [
    "How do I change a device setting?",
    "Why is a control unavailable?"
  ]
}
---
## Purpose
The **Controls** tab offers supported controls for writable parameters from the applied device configuration.

## Before you start
You need device command permission and an applied configuration with supported writable settings. The device and transport must support the requested command.

## Steps
1. Open **Controls** and find the setting. Each tile shows its name and the value the device last reported.
2. Change it. A switch or a choice is sent at once, and a slider when you let go.
3. For a number, a text or a colour, choose the value and select **Set**, or press Enter. **Cancel** or Escape keeps the current value. Leaving the field sends nothing.
4. Wait while the tile says **Setting to…**. The value changes when the device reports it.

On a phone there is no **Controls** tab: the controls are on **Overview**, under the readings. **Commands and history** there shows what was sent and what became of it.

To pick a colour, select the colour bar. Type a code such as `#2F80ED`, move over the colours, or select one of the ready ones, then select **Set**.

## Expected result
A request records a desired setting. A later reported state may confirm the device’s value, but a submitted request alone is not device confirmation.

## Troubleshooting
**Not set to** a value means the device refused it or did not confirm it in time; the tile says which. **Could not be confirmed** means the value may still have reached the device, so check the device before you send it again. While a device is offline the tiles show the last values and nothing can be sent. **View only** means you need the permission to send commands. A missing control may mean the parameter is read-only or unsupported. A matching value cannot prove a physical sound or motion occurred.

## Related guides
[Read the related guide](/help/device-commands)
