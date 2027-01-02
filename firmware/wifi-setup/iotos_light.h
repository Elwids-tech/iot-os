/* SPDX-License-Identifier: MIT */
/*
 * What a status light shows while a device gets online. It works out the colour only: the
 * application writes it to its own LED, as red, green and blue for an addressable or RGB
 * LED, or as on and off (any colour is on) for a single-colour one. Every state has its
 * own rhythm, so it can be told without the colour.
 */
#ifndef IOTOS_LIGHT_H
#define IOTOS_LIGHT_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef enum {
    IOTOS_LIGHT_OFF = 0,
    IOTOS_LIGHT_SETUP,    /* the setup network is open: blue, a slow pulse */
    IOTOS_LIGHT_JOINING,  /* joining Wi-Fi: yellow, a slow blink */
    IOTOS_LIGHT_CLOCK,    /* on Wi-Fi, waiting for the time: yellow, two short blinks */
    IOTOS_LIGHT_BROKER,   /* connecting to the platform: cyan, a fast blink */
    IOTOS_LIGHT_ONLINE,   /* sending data: green for three seconds, then off */
    IOTOS_LIGHT_ATTENTION /* a password or the credentials were refused: red, three short blinks */
} iotos_light;

typedef struct {
    uint8_t red, green, blue; /* 0 to 255: scale them to the LED's own brightness */
} iotos_light_colour;

/* The colour ms milliseconds after this state began. */
iotos_light_colour iotos_light_at(iotos_light light, uint32_t ms);

#ifdef __cplusplus
}
#endif

#endif
