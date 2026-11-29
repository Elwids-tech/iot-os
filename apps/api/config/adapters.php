<?php

return [
    'queue_connection' => env('IOT_ADAPTER_QUEUE_CONNECTION', 'database'),
    'enabled' => (bool) env('IOT_ADAPTERS_ENABLED', false),
    'manager_url' => env('IOT_ADAPTER_MANAGER_URL', 'http://adapter-manager:8090'),
    'manager_token' => env('IOT_ADAPTER_MANAGER_TOKEN'),
    'port_base' => (int) env('IOT_ADAPTER_PORT_BASE', 19000),
    'port_limit' => (int) env('IOT_ADAPTER_PORT_LIMIT', 19999),
    'callback_url' => env('IOT_ADAPTER_CALLBACK_URL', 'http://api:8000/api/internal/adapters/events'),
    // Spec 020: the public address of the webhook receiver (ADR-022); empty disables webhook sources.
    'webhook_public_url' => env('IOT_WEBHOOK_PUBLIC_URL'),
    'receiver_token' => env('IOT_WEBHOOK_RECEIVER_TOKEN'),
    // Development only: lets polling reach simulators on private addresses and plain HTTP.
    'allow_private_endpoints' => (bool) env('IOT_ADAPTER_ALLOW_PRIVATE_BROKERS', false),
    // Spec 040, ADR-056: the deployment's switch for writing to a building's server. Off
    // by default; an organization and a connection each have a switch of their own.
    'building_writes_enabled' => (bool) env('IOT_BUILDING_WRITES_ENABLED', false),
    // Spec 038: OPC UA connections (research R17).
    'opcua' => [
        'max_connections' => (int) env('IOT_OPCUA_MAX_CONNECTIONS', 10),
        'max_points' => (int) env('IOT_OPCUA_MAX_POINTS', 10000),
        'browse_per_minute' => (int) env('IOT_OPCUA_BROWSE_PER_MINUTE', 60),
        // Commands one connection writes to its server: a steady rate and a burst. A
        // command over the limit is refused, never delayed (spec 040 FR-017).
        'writes_per_second' => (int) env('IOT_OPCUA_WRITES_PER_SECOND', 10),
        'write_burst' => (int) env('IOT_OPCUA_WRITE_BURST', 20),
        // The platform's own container networks, which no allowed private range may include.
        'platform_ranges' => array_values(array_filter(explode(',', (string) env('IOT_ADAPTER_PLATFORM_RANGES', '')))),
    ],
];
