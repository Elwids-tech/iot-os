/* SPDX-License-Identifier: MIT */
/* The parts of the Wi-Fi setup that need no ESP32, so they are tested on a computer. */
#ifndef IOTOS_WIFI_CORE_H
#define IOTOS_WIFI_CORE_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#define IOTOS_WIFI_SAVED_MAX 5

typedef struct {
    char ssid[33];
    char password[65]; /* empty for an open network */
} iotos__wifi_network;

/* Whether this can be a network: a name of 1 to 32 bytes, and no password, one of 8 to 63
 * bytes, or a key of 64 hexadecimal digits. */
bool iotos__wifi_valid(const char *ssid, const char *password);

/*
 * Puts a network first in the list and returns the new count. When the list is full the
 * last one, the oldest, makes room.
 * joined: the device got on with this password, so other passwords for the same name go.
 * Otherwise the network is kept beside them, so a typing mistake never replaces a password
 * that works.
 */
size_t iotos__wifi_remember(iotos__wifi_network *list, size_t count, const iotos__wifi_network *network, bool joined);

/* Takes every entry with this name out of the list and returns the new count. */
size_t iotos__wifi_forget(iotos__wifi_network *list, size_t count, const char *ssid);

/* Whether text is valid UTF-8 without control characters: other names cannot be shown. */
bool iotos__wifi_readable(const char *text);

/*
 * Answers a DNS query with address for an A question and with no records for any other, so a
 * phone finds the setup page whatever it looks up. Returns the reply's length, or 0 when the
 * packet is not a plain query with one question, or the reply does not fit.
 */
size_t iotos__wifi_dns_reply(const uint8_t *query, size_t length, uint8_t *reply, size_t size, const uint8_t address[4]);

#endif
