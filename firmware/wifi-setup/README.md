# Wi-Fi setup and status light

For ESP32 firmware on ESP-IDF v5.4: a device joins the network it knows, and when it knows
none it serves a page on its own Wi-Fi network where a person picks one.
[`iotos_wifi_setup.h`](iotos_wifi_setup.h) and [`iotos_light.h`](iotos_light.h) say how to
use each.

The [Waveshare board](../../docs/hardware/waveshare-audio-board.md) uses it. The
[ESP32 starter](../../docs/features/embedded-sdk.md#firmware-starters) does not yet: this
folder is outside `firmware/sdk`, because starters ship all of the SDK's ports.

`wifi_core.c` and `light.c` need no board:
[`tooling/hardware/test_wifi_setup.py`](../../tooling/hardware/test_wifi_setup.py) tests them.
