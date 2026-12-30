/* SPDX-License-Identifier: MIT */
/*
 * One task owns the radio: it scans, joins, and opens and closes the setup network. The web
 * server and the application only leave requests for it under the lock, and read what it
 * last wrote there.
 */
#include <stdio.h>
#include <string.h>

#include "cJSON.h"
#include "esp_event.h"
#include "esp_http_server.h"
#include "esp_log.h"
#include "esp_mac.h"
#include "esp_netif.h"
#include "esp_random.h"
#include "esp_timer.h"
#include "esp_wifi.h"
#include "esp_wifi_default.h"
#include "freertos/FreeRTOS.h"
#include "freertos/event_groups.h"
#include "freertos/semphr.h"
#include "freertos/task.h"
#include "iotos_wifi_setup.h"
#include "lwip/sockets.h"
#include "nvs.h"
#include "wifi_core.h"

#if CONFIG_HTTPD_MAX_REQ_HDR_LEN < 1024
#error "Set CONFIG_HTTPD_MAX_REQ_HDR_LEN=1024 in sdkconfig.defaults: phones send long headers"
#endif

#define NAMESPACE "iotos_wifi"
/* Not ESP-IDF's usual 192.168.4.1: some home routers use that range themselves. */
#define SETUP_ADDRESS "192.168.73.1"
#define SETUP_URL "http://" SETUP_ADDRESS "/"

#define EV_REQUEST BIT0
#define EV_GOT_IP BIT1
#define EV_LOST BIT2

#define SEEN_MAX 20
#define JOIN_MS 20000
#define SETUP_USED_MS 120000  /* after the page was used, known networks wait this long */
#define SETUP_IDLE_MS 600000  /* an unused setup network closes when a network is known */
#define SETUP_RETRY_MS 30000  /* between tries of the known networks while it is open */
#define SETUP_FAILED_MS 45000 /* time to read a failure and type again */
#define SETUP_DONE_MS 20000   /* time for the page to show that it worked */

typedef enum { JOIN_NONE, JOIN_TRYING, JOIN_JOINED, JOIN_NOT_FOUND, JOIN_REFUSED, JOIN_FAILED, JOIN_INTERRUPTED } outcome;
static const char *const outcomes[] = {"none", "trying", "joined", "not_found", "refused", "failed", "failed"};

typedef struct {
    char ssid[33];
    int8_t rssi;
    bool open;
} seen_network;

extern const char page_start[] asm("_binary_wifi_setup_html_start");
extern const char page_end[] asm("_binary_wifi_setup_html_end");

static const char *const TAG = "iotos-wifi";
static EventGroupHandle_t events;
static SemaphoreHandle_t lock;
static iotos_wifi_options options;
static char setup_ssid[33], setup_password[13];

/* Under the lock */
static iotos__wifi_network saved[IOTOS_WIFI_SAVED_MAX];
static size_t saved_count;
static seen_network seen[SEEN_MAX];
static size_t seen_count;
static bool want_setup, want_scan, want_join;
static iotos__wifi_network requested; /* what want_join asks for */
static outcome result;                /* how joining it went */
static char result_ssid[33], joined_ssid[33];
static int64_t used_at; /* when a person last used the page */

/* Written by the task or an event, read anywhere */
static volatile iotos_wifi_state state = IOTOS_WIFI_JOINING;
static volatile bool setup_open;
static volatile int lost_reason;

/* The task's own */
static httpd_handle_t server;
static volatile bool dns_run, dns_running;
static bool online;

static int64_t now_ms(void)
{
    return esp_timer_get_time() / 1000;
}

static void take(void)
{
    xSemaphoreTake(lock, portMAX_DELAY);
}

static void give(void)
{
    xSemaphoreGive(lock);
}

/* ---- Kept in NVS ---- */

static void load(void)
{
    nvs_handle_t nvs;
    size_t size = sizeof(saved);
    if (nvs_open(NAMESPACE, NVS_READONLY, &nvs) != ESP_OK) {
        return;
    }
    if (nvs_get_blob(nvs, "networks", saved, &size) == ESP_OK && size % sizeof(saved[0]) == 0) {
        saved_count = size / sizeof(saved[0]);
        for (size_t i = 0; i < saved_count; i++) {
            saved[i].ssid[sizeof(saved[i].ssid) - 1] = '\0';
            saved[i].password[sizeof(saved[i].password) - 1] = '\0';
        }
    }
    nvs_close(nvs);
}

/* Call under the lock. */
static void store(void)
{
    nvs_handle_t nvs;
    esp_err_t err = nvs_open(NAMESPACE, NVS_READWRITE, &nvs);
    if (err == ESP_OK) {
        if (saved_count) {
            err = nvs_set_blob(nvs, "networks", saved, saved_count * sizeof(saved[0]));
        } else {
            err = nvs_erase_key(nvs, "networks");
            err = err == ESP_ERR_NVS_NOT_FOUND ? ESP_OK : err;
        }
        if (err == ESP_OK) {
            err = nvs_commit(nvs);
        }
        nvs_close(nvs);
    }
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "Could not save the Wi-Fi networks: %s", esp_err_to_name(err));
    }
}

/* The setup network's name from the MAC address, and its password: made once, then kept, so
 * a label stays right. Wi-Fi is running, so esp_random is a true random source. */
static void name_setup(void)
{
    static const char letters[] = "abcdefghjkmnpqrstuvwxyz23456789"; /* none that look alike */
    const char *name = options.setup_name ? options.setup_name : "IoT-Setup";
    size_t size = sizeof(setup_password);
    uint8_t mac[6] = {0};
    nvs_handle_t nvs;
    esp_err_t err;
    if (setup_password[0]) {
        return;
    }
    (void)esp_read_mac(mac, ESP_MAC_WIFI_SOFTAP);
    snprintf(setup_ssid, sizeof(setup_ssid), "%.27s-%02X%02X", name, mac[4], mac[5]);
    err = nvs_open(NAMESPACE, NVS_READWRITE, &nvs);
    if (err == ESP_OK && nvs_get_str(nvs, "setup_password", setup_password, &size) == ESP_OK
        && strlen(setup_password) >= 8) {
        nvs_close(nvs);
        return;
    }
    for (size_t i = 0; i < sizeof(setup_password) - 1; i++) {
        setup_password[i] = letters[esp_random() % (sizeof(letters) - 1)];
    }
    setup_password[sizeof(setup_password) - 1] = '\0';
    if (err == ESP_OK) {
        err = nvs_set_str(nvs, "setup_password", setup_password);
        if (err == ESP_OK) {
            err = nvs_commit(nvs);
        }
        nvs_close(nvs);
    }
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "Could not save the setup password: %s", esp_err_to_name(err));
    }
}

/* ---- The page ---- */

/* The web server listens on every interface. Only devices on the setup network may use it:
 * a connection from anywhere else is closed before it is read. */
static esp_err_t on_open(httpd_handle_t handle, int socket)
{
    struct sockaddr_storage peer;
    socklen_t size = sizeof(peer);
    uint32_t address = 0;
    (void)handle;
    if (getpeername(socket, (struct sockaddr *)&peer, &size) != 0) {
        return ESP_FAIL;
    }
    if (peer.ss_family == AF_INET) {
        address = ((struct sockaddr_in *)&peer)->sin_addr.s_addr;
    }
#if CONFIG_LWIP_IPV6
    if (peer.ss_family == AF_INET6) {
        const struct sockaddr_in6 *six = (const struct sockaddr_in6 *)&peer;
        if (IN6_IS_ADDR_V4MAPPED(&six->sin6_addr)) {
            memcpy(&address, (const uint8_t *)&six->sin6_addr + 12, sizeof(address));
        }
    }
#endif
    return (ntohl(address) ^ ntohl(inet_addr(SETUP_ADDRESS))) >> 8 ? ESP_FAIL : ESP_OK;
}

static void used(void)
{
    take();
    used_at = now_ms();
    give();
}

static esp_err_t to_page(httpd_req_t *request)
{
    httpd_resp_set_status(request, "302 Found");
    httpd_resp_set_hdr(request, "Location", SETUP_URL);
    httpd_resp_set_hdr(request, "Cache-Control", "no-store");
    /* iOS shows the page only when the redirect has a body. */
    return httpd_resp_sendstr(request, "Open " SETUP_URL);
}

static esp_err_t on_unknown(httpd_req_t *request, httpd_err_code_t error)
{
    (void)error;
    return to_page(request); /* the addresses phones ask for to see whether they are online */
}

/* False when the request was made for another host name: that is a phone's own check, or a
 * page elsewhere trying to reach this one. */
static bool for_us(httpd_req_t *request)
{
    char host[32];
    return httpd_req_get_hdr_value_str(request, "Host", host, sizeof(host)) == ESP_OK
        && (strcmp(host, SETUP_ADDRESS) == 0 || strcmp(host, SETUP_ADDRESS ":80") == 0);
}

static esp_err_t get_page(httpd_req_t *request)
{
    if (!for_us(request)) {
        return to_page(request);
    }
    used();
    httpd_resp_set_type(request, "text/html; charset=utf-8");
    httpd_resp_set_hdr(request, "Cache-Control", "no-store");
    httpd_resp_set_hdr(request, "X-Frame-Options", "DENY");
    return httpd_resp_send(request, page_start, page_end - page_start);
}

static esp_err_t send_json(httpd_req_t *request, const char *status, cJSON *body)
{
    char *text = cJSON_PrintUnformatted(body);
    esp_err_t err;
    cJSON_Delete(body);
    if (!text) {
        return httpd_resp_send_err(request, HTTPD_500_INTERNAL_SERVER_ERROR, "Out of memory");
    }
    httpd_resp_set_status(request, status);
    httpd_resp_set_type(request, "application/json");
    httpd_resp_set_hdr(request, "Cache-Control", "no-store");
    err = httpd_resp_sendstr(request, text);
    cJSON_free(text);
    return err;
}

static esp_err_t send_error(httpd_req_t *request, const char *status, const char *message)
{
    cJSON *body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "error", message);
    return send_json(request, status, body);
}

/* What the page shows. Passwords are never sent back. */
static esp_err_t get_state(httpd_req_t *request)
{
    cJSON *body, *networks, *names;
    if (!for_us(request)) {
        return to_page(request);
    }
    body = cJSON_CreateObject();
    cJSON_AddStringToObject(body, "name", setup_ssid);
    take();
    cJSON_AddBoolToObject(body, "scanning", want_scan);
    cJSON_AddStringToObject(body, "joined", state == IOTOS_WIFI_JOINED ? joined_ssid : "");
    cJSON_AddStringToObject(body, "result", outcomes[result]);
    cJSON_AddStringToObject(body, "result_ssid", result_ssid);
    networks = cJSON_AddArrayToObject(body, "networks");
    for (size_t i = 0; i < seen_count; i++) {
        cJSON *one = cJSON_CreateObject();
        cJSON_AddStringToObject(one, "ssid", seen[i].ssid);
        cJSON_AddNumberToObject(one, "rssi", seen[i].rssi);
        cJSON_AddBoolToObject(one, "open", seen[i].open);
        cJSON_AddItemToArray(networks, one);
    }
    names = cJSON_AddArrayToObject(body, "saved");
    for (size_t i = 0; i < saved_count; i++) {
        cJSON_AddItemToArray(names, cJSON_CreateString(saved[i].ssid));
    }
    give();
    return send_json(request, "200 OK", body);
}

/* The JSON body of a POST from this page, or NULL after answering. A page on another site
 * cannot send application/json here without a permission this server never gives. */
static cJSON *read_body(httpd_req_t *request)
{
    char type[40], text[512];
    size_t length = 0;
    cJSON *body;
    if (!for_us(request) || httpd_req_get_hdr_value_str(request, "Content-Type", type, sizeof(type)) != ESP_OK
        || strncmp(type, "application/json", 16) != 0) {
        (void)send_error(request, "400 Bad Request", "Use the setup page.");
        return NULL;
    }
    if (request->content_len >= sizeof(text)) {
        (void)send_error(request, "413 Content Too Large", "That is too long.");
        return NULL;
    }
    while (length < request->content_len) {
        int got = httpd_req_recv(request, text + length, request->content_len - length);
        if (got <= 0) { /* gone, or too slow */
            memset(text, 0, sizeof(text));
            return NULL;
        }
        length += (size_t)got;
    }
    body = cJSON_ParseWithLength(text, length);
    memset(text, 0, sizeof(text)); /* it may hold a password */
    if (!cJSON_IsObject(body)) {
        cJSON_Delete(body);
        (void)send_error(request, "400 Bad Request", "Use the setup page.");
        return NULL;
    }
    used();
    return body;
}

static esp_err_t send_accepted(httpd_req_t *request)
{
    return send_json(request, "202 Accepted", cJSON_CreateObject());
}

static esp_err_t post_scan(httpd_req_t *request)
{
    cJSON *body = read_body(request);
    if (!body) {
        return ESP_OK;
    }
    cJSON_Delete(body);
    take();
    want_scan = true;
    give();
    xEventGroupSetBits(events, EV_REQUEST);
    return send_accepted(request);
}

static esp_err_t post_join(httpd_req_t *request)
{
    cJSON *body = read_body(request);
    const char *ssid, *password;
    bool valid, busy = false;
    if (!body) {
        return ESP_OK;
    }
    ssid = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(body, "ssid"));
    password = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(body, "password"));
    valid = ssid && password && iotos__wifi_valid(ssid, password);
    if (valid) {
        take();
        busy = want_join || result == JOIN_TRYING;
        if (!busy) {
            memset(&requested, 0, sizeof(requested));
            strcpy(requested.ssid, ssid); /* iotos__wifi_valid checked both lengths */
            strcpy(requested.password, password);
            strcpy(result_ssid, ssid);
            result = JOIN_TRYING;
            want_join = true;
        }
        give();
    }
    cJSON_Delete(body);
    if (!valid) {
        return send_error(request, "422 Unprocessable Content",
                          "Enter the network's name, and its password of 8 to 63 characters.");
    }
    if (busy) {
        return send_error(request, "409 Conflict", "The device is still trying the last network.");
    }
    xEventGroupSetBits(events, EV_REQUEST);
    return send_accepted(request);
}

static esp_err_t post_forget(httpd_req_t *request)
{
    cJSON *body = read_body(request);
    const char *ssid;
    if (!body) {
        return ESP_OK;
    }
    ssid = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(body, "ssid"));
    if (ssid) {
        take();
        saved_count = iotos__wifi_forget(saved, saved_count, ssid);
        store();
        give();
    }
    cJSON_Delete(body);
    return send_accepted(request);
}

/* Sends every name a phone looks up to the page. */
static void dns_task(void *arg)
{
    struct sockaddr_in here = {.sin_family = AF_INET, .sin_port = htons(53), .sin_addr.s_addr = inet_addr(SETUP_ADDRESS)};
    struct timeval wait = {.tv_sec = 0, .tv_usec = 500000};
    uint8_t query[512], reply[512], address[4];
    int socket_id = socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
    (void)arg;
    memcpy(address, &here.sin_addr.s_addr, sizeof(address));
    if (socket_id < 0 || bind(socket_id, (struct sockaddr *)&here, sizeof(here)) != 0
        || setsockopt(socket_id, SOL_SOCKET, SO_RCVTIMEO, &wait, sizeof(wait)) != 0) {
        ESP_LOGW(TAG, "The setup page will not open by itself: open " SETUP_URL);
        dns_run = false;
    }
    while (dns_run) {
        struct sockaddr_in from;
        socklen_t from_size = sizeof(from);
        int got = recvfrom(socket_id, query, sizeof(query), 0, (struct sockaddr *)&from, &from_size);
        size_t length = got > 0 ? iotos__wifi_dns_reply(query, (size_t)got, reply, sizeof(reply), address) : 0;
        if (length) {
            (void)sendto(socket_id, reply, length, 0, (struct sockaddr *)&from, from_size);
        }
    }
    if (socket_id >= 0) {
        close(socket_id);
    }
    dns_running = false;
    vTaskDelete(NULL);
}

static esp_err_t start_page(void)
{
    static const httpd_uri_t routes[] = {
        {.uri = "/", .method = HTTP_GET, .handler = get_page},
        {.uri = "/state.json", .method = HTTP_GET, .handler = get_state},
        {.uri = "/scan", .method = HTTP_POST, .handler = post_scan},
        {.uri = "/join", .method = HTTP_POST, .handler = post_join},
        {.uri = "/forget", .method = HTTP_POST, .handler = post_forget},
    };
    httpd_config_t config = HTTPD_DEFAULT_CONFIG();
    esp_err_t err;
    config.stack_size = 6144;
    config.max_open_sockets = 4;
    config.lru_purge_enable = true; /* phones open connections and leave them */
    config.open_fn = on_open;
    err = httpd_start(&server, &config);
    if (err != ESP_OK) {
        server = NULL;
        return err;
    }
    for (size_t i = 0; i < sizeof(routes) / sizeof(routes[0]); i++) {
        ESP_ERROR_CHECK(httpd_register_uri_handler(server, &routes[i]));
    }
    ESP_ERROR_CHECK(httpd_register_err_handler(server, HTTPD_404_NOT_FOUND, on_unknown));
    dns_run = dns_running = true;
    if (xTaskCreate(dns_task, "iotos-dns", 4096, NULL, 4, NULL) != pdPASS) {
        dns_run = dns_running = false;
        ESP_LOGW(TAG, "The setup page will not open by itself: open " SETUP_URL);
    }
    return ESP_OK;
}

static void stop_page(void)
{
    if (server) {
        (void)httpd_stop(server);
        server = NULL;
    }
    dns_run = false;
    while (dns_running) {
        vTaskDelay(pdMS_TO_TICKS(50));
    }
}

/* ---- The radio, in the task ---- */

static size_t known_networks(void)
{
    size_t count;
    take();
    count = saved_count + options.built_in_count;
    give();
    return count;
}

static bool known_network(size_t index, iotos__wifi_network *out)
{
    bool found = false;
    memset(out, 0, sizeof(*out));
    take();
    if (index < saved_count) {
        *out = saved[index];
        found = true;
    } else if (index - saved_count < options.built_in_count) {
        const iotos_wifi_network *network = &options.built_in[index - saved_count];
        found = iotos__wifi_valid(network->ssid, network->password);
        if (found) {
            strcpy(out->ssid, network->ssid);
            strcpy(out->password, network->password);
        }
    }
    give();
    return found;
}

static void open_setup(void)
{
    wifi_config_t config;
    esp_err_t err;
    if (setup_open) {
        used();
        return;
    }
    name_setup();
    memset(&config, 0, sizeof(config));
    memcpy(config.ap.ssid, setup_ssid, strlen(setup_ssid));
    config.ap.ssid_len = (uint8_t)strlen(setup_ssid);
    memcpy(config.ap.password, setup_password, strlen(setup_password));
    config.ap.authmode = WIFI_AUTH_WPA2_PSK;
    config.ap.pmf_cfg.capable = true;
    config.ap.max_connection = 2;
    config.ap.channel = 1; /* once the device is on a network, that network's channel */
    err = esp_wifi_set_mode(WIFI_MODE_APSTA);
    if (err == ESP_OK) {
        err = esp_wifi_set_config(WIFI_IF_AP, &config);
    }
    if (err == ESP_OK) {
        err = start_page();
    }
    if (err != ESP_OK) {
        ESP_LOGE(TAG, "Could not open the setup network: %s", esp_err_to_name(err));
        (void)esp_wifi_set_mode(WIFI_MODE_STA);
        return;
    }
    take();
    used_at = now_ms();
    want_scan = true;
    result = JOIN_NONE;
    result_ssid[0] = '\0';
    give();
    setup_open = true;
    ESP_LOGI(TAG, "Setup is open: join the Wi-Fi network %s with the password %s, then open " SETUP_URL,
             setup_ssid, setup_password);
}

static void close_setup(void)
{
    setup_open = false;
    stop_page();
    (void)esp_wifi_set_mode(WIFI_MODE_STA);
    ESP_LOGI(TAG, "Setup is closed");
}

static void scan(void)
{
    static wifi_ap_record_t found[24];
    uint16_t count = sizeof(found) / sizeof(found[0]);
    esp_err_t err = esp_wifi_scan_start(NULL, true);
    if (err == ESP_OK) {
        err = esp_wifi_scan_get_ap_records(&count, found); /* the strongest first */
    }
    take();
    want_scan = false;
    if (err == ESP_OK) {
        seen_count = 0;
        for (uint16_t i = 0; i < count && seen_count < SEEN_MAX; i++) {
            const char *ssid = (const char *)found[i].ssid;
            bool listed = !iotos__wifi_readable(ssid); /* hidden, or not text */
            for (size_t j = 0; j < seen_count && !listed; j++) {
                listed = strcmp(seen[j].ssid, ssid) == 0;
            }
            if (!listed) {
                strcpy(seen[seen_count].ssid, ssid);
                seen[seen_count].rssi = found[i].rssi;
                seen[seen_count].open = found[i].authmode == WIFI_AUTH_OPEN;
                seen_count++;
            }
        }
    }
    give();
    if (err != ESP_OK) {
        ESP_LOGW(TAG, "Could not look for networks: %s", esp_err_to_name(err));
    }
}

static bool in_range(const char *ssid)
{
    bool found = false;
    take();
    for (size_t i = 0; i < seen_count && !found; i++) {
        found = strcmp(seen[i].ssid, ssid) == 0;
    }
    give();
    return found;
}

/* Ends a connection or an attempt, and swallows its event so the next attempt never takes
 * it for its own. */
static void leave(void)
{
    online = false;
    xEventGroupClearBits(events, EV_LOST);
    if (esp_wifi_disconnect() == ESP_OK) {
        (void)xEventGroupWaitBits(events, EV_LOST, pdTRUE, pdTRUE, pdMS_TO_TICKS(300));
    }
    xEventGroupClearBits(events, EV_LOST | EV_GOT_IP);
}

static outcome refusal(int reason)
{
    switch (reason) {
    case WIFI_REASON_NO_AP_FOUND:
    case WIFI_REASON_NO_AP_FOUND_IN_RSSI_THRESHOLD:
        return JOIN_NOT_FOUND;
    case WIFI_REASON_AUTH_EXPIRE: /* what an iPhone's hotspot answers to a wrong password */
    case WIFI_REASON_MIC_FAILURE:
    case WIFI_REASON_4WAY_HANDSHAKE_TIMEOUT:
    case WIFI_REASON_HANDSHAKE_TIMEOUT:
    case WIFI_REASON_AUTH_FAIL:
        return JOIN_REFUSED;
    default:
        return JOIN_FAILED;
    }
}

/* Joins one network and waits for an address. A request interrupts it when interruptible. */
static outcome join(const iotos__wifi_network *network, bool interruptible)
{
    wifi_config_t config;
    outcome last = JOIN_FAILED;
    int64_t until;
    leave();
    memset(&config, 0, sizeof(config));
    memcpy(config.sta.ssid, network->ssid, strlen(network->ssid));
    memcpy(config.sta.password, network->password, strlen(network->password));
    config.sta.scan_method = WIFI_ALL_CHANNEL_SCAN;
    config.sta.sort_method = WIFI_CONNECT_AP_BY_SIGNAL;
    config.sta.threshold.authmode = network->password[0] ? WIFI_AUTH_WPA2_PSK : WIFI_AUTH_OPEN;
    config.sta.sae_pwe_h2e = WPA3_SAE_PWE_BOTH;
    config.sta.pmf_cfg.capable = true;
    if (esp_wifi_set_config(WIFI_IF_STA, &config) != ESP_OK) {
        return JOIN_FAILED;
    }
    memset(&config, 0, sizeof(config));
    ESP_LOGI(TAG, "Joining %s", network->ssid);
    until = now_ms() + JOIN_MS;
    for (int attempt = 0; attempt < 2; attempt++) {
        if (esp_wifi_connect() != ESP_OK) {
            return JOIN_FAILED;
        }
        for (;;) {
            int64_t left = until - now_ms();
            EventBits_t bits = left <= 0 ? 0
                : xEventGroupWaitBits(events, EV_GOT_IP | EV_LOST | (interruptible ? EV_REQUEST : 0), pdFALSE, pdFALSE,
                                      pdMS_TO_TICKS(left));
            if (bits & EV_LOST) {
                xEventGroupClearBits(events, EV_LOST | EV_GOT_IP);
                if (lost_reason == WIFI_REASON_ASSOC_LEAVE) {
                    continue; /* a late event from leave() */
                }
                /* After a wrong password the second attempt fails without saying why. */
                last = last == JOIN_REFUSED ? JOIN_REFUSED : refusal(lost_reason);
                ESP_LOGI(TAG, "Could not join %s: reason %d", network->ssid, lost_reason);
                break;
            }
            if (bits & EV_GOT_IP) {
                xEventGroupClearBits(events, EV_GOT_IP);
                take();
                strcpy(joined_ssid, network->ssid);
                give();
                online = true;
                state = IOTOS_WIFI_JOINED;
                ESP_LOGI(TAG, "Joined %s", network->ssid);
                return JOIN_JOINED;
            }
            leave();
            return interruptible && (bits & EV_REQUEST) ? JOIN_INTERRUPTED : JOIN_FAILED;
        }
        if (last == JOIN_NOT_FOUND) {
            break;
        }
    }
    if (last == JOIN_REFUSED) {
        ESP_LOGW(TAG, "%s did not accept the password, or the signal is too weak", network->ssid);
    }
    return last;
}

/* Tries every known network: those in range in their order, then the others, which may be
 * hidden or were missed by the scan. */
static outcome join_known(void)
{
    iotos__wifi_network network;
    bool refused = false;
    scan();
    for (int pass = 0; pass < 2; pass++) {
        for (size_t i = 0; i < known_networks(); i++) {
            outcome how;
            if (!known_network(i, &network) || in_range(network.ssid) != (pass == 0)) {
                continue;
            }
            how = join(&network, true);
            if (how == JOIN_JOINED || how == JOIN_INTERRUPTED) {
                return how;
            }
            refused |= how == JOIN_REFUSED;
        }
    }
    state = refused ? IOTOS_WIFI_REFUSED : IOTOS_WIFI_JOINING;
    return refused ? JOIN_REFUSED : JOIN_NOT_FOUND;
}

/* Tries the network a person chose. It is saved unless it refused the password: one that is
 * not in range yet, such as this phone's own hotspot, is joined when it appears. */
static outcome join_requested(void)
{
    iotos__wifi_network network;
    outcome how;
    take();
    network = requested;
    memset(&requested, 0, sizeof(requested));
    want_join = false;
    give();
    state = IOTOS_WIFI_JOINING;
    how = join(&network, false);
    take();
    if (how != JOIN_REFUSED) {
        saved_count = iotos__wifi_remember(saved, saved_count, &network, how == JOIN_JOINED);
        store();
    }
    result = how;
    give();
    if (how != JOIN_JOINED) {
        state = how == JOIN_REFUSED ? IOTOS_WIFI_REFUSED : IOTOS_WIFI_JOINING;
    }
    return how;
}

static void wifi_task(void *arg)
{
    static const int waits_ms[] = {1000, 2000, 5000, 10000, 15000};
    int64_t next_try = 0, hold_until = 0, close_at = 0;
    size_t failures = 0;
    (void)arg;
    for (;;) {
        EventBits_t bits;
        bool open, search, asked;
        int64_t now, last_used;
        if (!setup_open && known_networks() == 0) {
            open_setup();
        }
        bits = xEventGroupWaitBits(events, EV_REQUEST | EV_LOST, pdTRUE, pdFALSE, pdMS_TO_TICKS(250));
        take();
        open = want_setup;
        want_setup = false;
        search = want_scan;
        asked = want_join;
        last_used = used_at;
        give();
        if (open) {
            open_setup();
            close_at = 0;
            continue;
        }
        if (online && (bits & EV_LOST)) {
            ESP_LOGW(TAG, "Lost Wi-Fi: reason %d", lost_reason);
            online = false;
            state = IOTOS_WIFI_JOINING;
            next_try = 0;
        }
        if (asked) {
            bool joined = join_requested() == JOIN_JOINED;
            now = now_ms();
            close_at = joined ? now + SETUP_DONE_MS : 0;
            hold_until = joined ? 0 : now + SETUP_FAILED_MS;
            next_try = hold_until;
            failures = 0;
            continue;
        }
        if (search) {
            scan();
            continue;
        }
        now = now_ms();
        if (setup_open
            && ((close_at && now >= close_at) || (now - last_used >= SETUP_IDLE_MS && known_networks() > 0))) {
            close_setup();
            close_at = 0;
            next_try = 0;
        }
        /* While a person is on the page, stay on one channel so the phone is not dropped. */
        if (online || known_networks() == 0 || now < next_try
            || (setup_open && !hold_until && now - last_used < SETUP_USED_MS)) {
            continue;
        }
        hold_until = 0;
        switch (join_known()) {
        case JOIN_JOINED:
            failures = 0;
            break;
        case JOIN_INTERRUPTED:
            next_try = 0;
            break;
        default:
            next_try = now_ms() + (setup_open ? SETUP_RETRY_MS : waits_ms[failures]);
            if (failures < sizeof(waits_ms) / sizeof(waits_ms[0]) - 1) {
                failures++;
            }
        }
    }
}

static void on_event(void *arg, esp_event_base_t base, int32_t id, void *data)
{
    (void)arg;
    if (base == WIFI_EVENT && id == WIFI_EVENT_STA_DISCONNECTED) {
        lost_reason = ((const wifi_event_sta_disconnected_t *)data)->reason;
        xEventGroupSetBits(events, EV_LOST);
    } else if (base == IP_EVENT && id == IP_EVENT_STA_GOT_IP) {
        xEventGroupSetBits(events, EV_GOT_IP);
    }
}

/* ---- For the application ---- */

static esp_err_t create_setup_interface(void)
{
    static char url[] = SETUP_URL;
    static esp_netif_ip_info_t address;
    esp_netif_inherent_config_t base = ESP_NETIF_INHERENT_DEFAULT_WIFI_AP();
    esp_netif_config_t config = ESP_NETIF_DEFAULT_WIFI_AP();
    esp_netif_t *interface;
    esp_err_t err;
    address.ip.addr = address.gw.addr = inet_addr(SETUP_ADDRESS);
    address.netmask.addr = inet_addr("255.255.255.0");
    base.ip_info = &address;
    config.base = &base;
    interface = esp_netif_new(&config);
    if (!interface) {
        return ESP_ERR_NO_MEM;
    }
    err = esp_netif_attach_wifi_ap(interface);
    if (err == ESP_OK) {
        err = esp_wifi_set_default_wifi_ap_handlers();
    }
    if (err == ESP_OK) {
        /* Newer phones open the page from this DHCP option. */
        err = esp_netif_dhcps_option(interface, ESP_NETIF_OP_SET, ESP_NETIF_CAPTIVEPORTAL_URI, url, strlen(url));
    }
    return err;
}

esp_err_t iotos_wifi_start(const iotos_wifi_options *given)
{
    wifi_init_config_t init = WIFI_INIT_CONFIG_DEFAULT();
    esp_err_t err;
    if (events) {
        return ESP_ERR_INVALID_STATE;
    }
    if (given) {
        options = *given;
    }
    events = xEventGroupCreate();
    lock = xSemaphoreCreateMutex();
    if (!events || !lock) {
        return ESP_ERR_NO_MEM;
    }
    esp_log_level_set(TAG, ESP_LOG_INFO); /* the setup password is read from the log */
    load();
    if (!esp_netif_create_default_wifi_sta()) {
        return ESP_ERR_NO_MEM;
    }
    if ((err = create_setup_interface()) != ESP_OK || (err = esp_wifi_init(&init)) != ESP_OK
        || (err = esp_wifi_set_storage(WIFI_STORAGE_RAM)) != ESP_OK
        || (err = esp_event_handler_register(WIFI_EVENT, WIFI_EVENT_STA_DISCONNECTED, on_event, NULL)) != ESP_OK
        || (err = esp_event_handler_register(IP_EVENT, IP_EVENT_STA_GOT_IP, on_event, NULL)) != ESP_OK
        || (err = esp_wifi_set_mode(WIFI_MODE_STA)) != ESP_OK || (err = esp_wifi_start()) != ESP_OK) {
        return err;
    }
    return xTaskCreate(wifi_task, "iotos-wifi", 6144, NULL, 5, NULL) == pdPASS ? ESP_OK : ESP_ERR_NO_MEM;
}

iotos_wifi_state iotos_wifi_get_state(void)
{
    return state;
}

void iotos_wifi_open_setup(void)
{
    if (!events) {
        return;
    }
    take();
    want_setup = true;
    give();
    xEventGroupSetBits(events, EV_REQUEST);
}

bool iotos_wifi_setup_is_open(void)
{
    return setup_open;
}

const char *iotos_wifi_setup_ssid(void)
{
    return setup_ssid;
}

const char *iotos_wifi_setup_password(void)
{
    return setup_password;
}
