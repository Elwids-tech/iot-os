/* SPDX-License-Identifier: MIT */
#include <string.h>

#include "wifi_core.h"

bool iotos__wifi_valid(const char *ssid, const char *password)
{
    size_t name = strlen(ssid), secret = strlen(password);
    if (name < 1 || name > 32) {
        return false;
    }
    if (secret == 64) {
        return strspn(password, "0123456789abcdefABCDEF") == 64;
    }
    return secret == 0 || (secret >= 8 && secret <= 63);
}

static void take_out(iotos__wifi_network *list, size_t *count, size_t index)
{
    (*count)--;
    memmove(&list[index], &list[index + 1], (*count - index) * sizeof(*list));
    memset(&list[*count], 0, sizeof(*list));
}

size_t iotos__wifi_remember(iotos__wifi_network *list, size_t count, const iotos__wifi_network *network, bool joined)
{
    iotos__wifi_network added = *network; /* network may point into the list */
    for (size_t i = count; i-- > 0;) {
        if (strcmp(list[i].ssid, added.ssid) == 0 && (joined || strcmp(list[i].password, added.password) == 0)) {
            take_out(list, &count, i);
        }
    }
    if (count == IOTOS_WIFI_SAVED_MAX) {
        count--;
    }
    memmove(&list[1], &list[0], count * sizeof(*list));
    list[0] = added;
    return count + 1;
}

size_t iotos__wifi_forget(iotos__wifi_network *list, size_t count, const char *ssid)
{
    for (size_t i = count; i-- > 0;) {
        if (strcmp(list[i].ssid, ssid) == 0) {
            take_out(list, &count, i);
        }
    }
    return count;
}

bool iotos__wifi_readable(const char *text)
{
    const uint8_t *at = (const uint8_t *)text;
    if (!*at) {
        return false;
    }
    while (*at) {
        uint32_t code;
        unsigned more;
        if (*at < 0x80) {
            code = *at;
            more = 0;
        } else if ((*at & 0xe0) == 0xc0) {
            code = *at & 0x1f;
            more = 1;
        } else if ((*at & 0xf0) == 0xe0) {
            code = *at & 0x0f;
            more = 2;
        } else if ((*at & 0xf8) == 0xf0) {
            code = *at & 0x07;
            more = 3;
        } else {
            return false;
        }
        at++;
        for (unsigned i = 0; i < more; i++, at++) {
            if ((*at & 0xc0) != 0x80) { /* the closing NUL stops here too */
                return false;
            }
            code = code << 6 | (*at & 0x3f);
        }
        if (code < 0x20 || (code >= 0x7f && code < 0xa0) || (more == 1 && code < 0x80)
            || (more == 2 && code < 0x800)
            || (more == 3 && code < 0x10000) || (code >= 0xd800 && code < 0xe000) || code > 0x10ffff) {
            return false;
        }
    }
    return true;
}

size_t iotos__wifi_dns_reply(const uint8_t *query, size_t length, uint8_t *reply, size_t size, const uint8_t address[4])
{
    static const uint8_t answer[] = {0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 0, 0, 4}; /* the asked name, A, IN, TTL 0 */
    size_t at = 12, total;
    bool a_record;
    /* A standard query (no response bit, opcode 0) with exactly one question. */
    if (length < 12 || (query[2] & 0xf8) != 0 || query[4] != 0 || query[5] != 1) {
        return 0;
    }
    while (at < length && query[at] != 0) {
        if (query[at] > 63) {
            return 0; /* a question's name has no reason to be compressed */
        }
        at += query[at] + 1u;
    }
    if (at >= length || at - 12 > 254 || length - at < 5) {
        return 0;
    }
    at++;
    a_record = query[at] == 0 && query[at + 1] == 1 && query[at + 2] == 0 && query[at + 3] == 1;
    at += 4; /* anything after the question, such as EDNS, is left out */
    total = at + (a_record ? sizeof(answer) + 4 : 0);
    if (total > size) {
        return 0;
    }
    memcpy(reply, query, at);
    reply[2] = 0x84 | (query[2] & 0x01); /* an authoritative response, recursion as asked */
    reply[3] = 0;
    memset(&reply[6], 0, 6);
    if (a_record) {
        reply[7] = 1;
        memcpy(&reply[at], answer, sizeof(answer));
        memcpy(&reply[at + sizeof(answer)], address, 4);
    }
    return total;
}
