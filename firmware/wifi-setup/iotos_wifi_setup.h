/* SPDX-License-Identifier: MIT */
/*
 * Wi-Fi without the network compiled in (ESP-IDF v5.4). The device joins whichever known
 * network is in range. With no known network, or when the application asks for it (a held
 * button), it opens a network of its own, "IoT-Setup-A1B2", and serves a page there on
 * which a person picks a network and types its password.
 *
 * - The setup network has a random password, made at the first use and kept in NVS. It is
 *   written to the log, for a person with a serial monitor; iotos_wifi_setup_password
 *   returns it for a label or a display.
 * - Losing Wi-Fi never opens the setup network by itself: the device keeps trying the
 *   networks it knows.
 * - The page answers only on the setup network, never on the network the device joined.
 * - Networks are kept in the NVS namespace "iotos_wifi", unencrypted unless the project
 *   turns on NVS encryption.
 *
 * Needs CONFIG_HTTPD_MAX_REQ_HDR_LEN=1024 or more: phones send long headers.
 */
#ifndef IOTOS_WIFI_SETUP_H
#define IOTOS_WIFI_SETUP_H

#include <stdbool.h>
#include <stddef.h>

#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

typedef struct {
    const char *ssid;
    const char *password; /* "" for an open network */
} iotos_wifi_network;

typedef struct {
    const char *setup_name; /* the setup network's name before "-A1B2"; NULL is "IoT-Setup" */
    /* Networks built into the firmware, tried after the saved ones. They must outlive the
     * call. May be none. */
    const iotos_wifi_network *built_in;
    size_t built_in_count;
} iotos_wifi_options;

typedef enum {
    IOTOS_WIFI_JOINING = 0, /* looking for a known network, or waiting for one to be set */
    IOTOS_WIFI_JOINED,      /* on a network, with an address */
    IOTOS_WIFI_REFUSED      /* a known network is in range and refused the password; still trying */
} iotos_wifi_state;

/*
 * Starts Wi-Fi and returns; joining goes on in a task of its own. Call it once, after
 * nvs_flash_init, esp_netif_init and esp_event_loop_create_default. It creates the network
 * interfaces and calls esp_wifi_init. Wait for IP_EVENT_STA_GOT_IP to know when the device
 * is on a network; do not call esp_wifi_connect or esp_wifi_disconnect beside it.
 */
esp_err_t iotos_wifi_start(const iotos_wifi_options *options);

iotos_wifi_state iotos_wifi_get_state(void);

/* Opens the setup network, from any task. The device stays on the network it has joined.
 * It closes after a new network is joined, or after ten minutes without use when a network
 * is known. */
void iotos_wifi_open_setup(void);
bool iotos_wifi_setup_is_open(void);

/* The setup network's name and password, or "" before it was opened for the first time. */
const char *iotos_wifi_setup_ssid(void);
const char *iotos_wifi_setup_password(void);

#ifdef __cplusplus
}
#endif

#endif
