#pragma once
#include <stdbool.h>
#include <stddef.h>
#include "iotos_light.h"
void wave_network_start(void);
bool wave_network_ready(void);
void wave_network_report(const char *json);
bool wave_network_command(char *json, size_t capacity);
const char *wave_network_state(void);
int wave_network_disconnect_reason(void);
iotos_light wave_network_light(void); // what the status light shows
void wave_network_open_setup(void); // opens the board's own Wi-Fi network with the setup page
bool wave_network_setup_is_open(void);
