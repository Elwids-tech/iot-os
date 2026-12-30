/* SPDX-License-Identifier: MIT */
#include <stdbool.h>

#include "iotos_light.h"

#define ONLINE_SHOWN_MS 3000u

/* count blinks of 120 ms, 240 ms apart, at the start of every period. */
static bool blinks(uint32_t ms, unsigned count, uint32_t period)
{
    ms %= period;
    return ms < count * 240u && ms % 240u < 120u;
}

iotos_light_colour iotos_light_at(iotos_light light, uint32_t ms)
{
    static const iotos_light_colour off = {0, 0, 0}, yellow = {255, 140, 0}, cyan = {0, 255, 255},
                                    green = {0, 255, 0}, red = {255, 0, 0};
    switch (light) {
    case IOTOS_LIGHT_SETUP: {
        /* Up and down in three seconds, and dark for a moment, so an LED that is only on or
         * off blinks slowly. */
        uint32_t step = ms % 3000u;
        iotos_light_colour blue = {0, 0, 0};
        if (step < 2000u) {
            blue.blue = (uint8_t)((step < 1000u ? step : 2000u - step) * 255u / 1000u);
        }
        return blue;
    }
    case IOTOS_LIGHT_JOINING:
        return ms % 1000u < 500u ? yellow : off;
    case IOTOS_LIGHT_CLOCK:
        return blinks(ms, 2, 1500u) ? yellow : off;
    case IOTOS_LIGHT_BROKER:
        return ms % 250u < 125u ? cyan : off;
    case IOTOS_LIGHT_ONLINE:
        return ms < ONLINE_SHOWN_MS ? green : off;
    case IOTOS_LIGHT_ATTENTION:
        return blinks(ms, 3, 1800u) ? red : off;
    default:
        return off;
    }
}
