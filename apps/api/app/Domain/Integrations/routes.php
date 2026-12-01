<?php

use App\Domain\Authorization\Http\Middleware\ResolveOrganizationContext;
use App\Domain\Integrations\Http\ApplicationController;
use App\Domain\Integrations\Http\AuthenticateApplication;
use App\Domain\Integrations\Http\AuthenticatePartner;
use App\Domain\Integrations\Http\EntityReadController;
use App\Domain\Integrations\Http\EventController;
use App\Domain\Integrations\Http\GeospatialController;
use App\Domain\Integrations\Http\LocationController;
use App\Domain\Integrations\Http\PartnerController;
use App\Domain\Integrations\Http\ReadController;
use App\Domain\Integrations\Http\SiteReadController;
use App\Domain\Integrations\Http\TelemetryController;
use App\Domain\Integrations\Http\TelemetryStreamController;
use App\Domain\Integrations\Http\WebhookController;
use Illuminate\Support\Facades\Route;

Route::prefix('v1/organizations/{organization}/applications')->whereUuid(['organization', 'application', 'delivery'])->middleware(['auth:sanctum', ResolveOrganizationContext::class, 'throttle:30,1'])->group(function (): void {
    Route::get('{application}/webhook', [WebhookController::class, 'show']);
    Route::put('{application}/webhook', [WebhookController::class, 'configure']);
    Route::post('{application}/webhook/disable', [WebhookController::class, 'disable']);
    Route::get('{application}/webhook/deliveries', [WebhookController::class, 'deliveries']);
    Route::post('{application}/webhook/deliveries/{delivery}/retry', [WebhookController::class, 'retry']);
    Route::get('', [ApplicationController::class, 'index']);
    Route::post('', [ApplicationController::class, 'store']);
    Route::put('{application}', [ApplicationController::class, 'update']);
    Route::post('{application}/token', [ApplicationController::class, 'rotate']);
    Route::post('{application}/revoke', [ApplicationController::class, 'revoke']);
    Route::post('{application}/partner-client', [ApplicationController::class, 'partnerClient']);
    Route::delete('{application}/partner-client', [ApplicationController::class, 'removePartnerClient']);
});
Route::prefix('integration/v1/organizations/{organization}')->whereUuid(['organization', 'uuid', 'event', 'batch'])->middleware('throttle:240,1')->group(function (): void {
    Route::get('events/checkpoint', [EventController::class, 'checkpoint'])->middleware(AuthenticateApplication::class.':events:read');
    Route::get('events', [EventController::class, 'index'])->middleware(AuthenticateApplication::class.':events:read');
    Route::get('devices/{uuid}/telemetry/records', [TelemetryController::class, 'records'])->middleware(AuthenticateApplication::class.':telemetry:read');
    Route::get('devices/{uuid}/location-bindings', [LocationController::class, 'bindings'])->middleware(AuthenticateApplication::class.':telemetry:read');
    Route::get('devices/{uuid}/locations/{event}', [LocationController::class, 'show'])->middleware(AuthenticateApplication::class.':telemetry:read');
    Route::post('location-map/query', [GeospatialController::class, 'map'])->middleware(AuthenticateApplication::class.':locations:read');
    Route::get('geofences', [GeospatialController::class, 'index'])->middleware(AuthenticateApplication::class.':geofences:read');
    Route::get('geofences/{uuid}', [GeospatialController::class, 'show'])->middleware(AuthenticateApplication::class.':geofences:read');
    Route::post('geofences', [GeospatialController::class, 'store'])->middleware(AuthenticateApplication::class.':geofences:activate');
    Route::put('geofences/{uuid}', [GeospatialController::class, 'update'])->middleware(AuthenticateApplication::class.':geofences:activate');
    Route::get('geofences/{uuid}/activations/{batch}', [GeospatialController::class, 'activation'])->middleware(AuthenticateApplication::class.':geofences:read');
    Route::post('geofences/{uuid}/activations/{batch}/items/{item}/retry', [GeospatialController::class, 'retry'])->whereNumber('item')->middleware(AuthenticateApplication::class.':geofences:activate');
    Route::get('devices/{uuid}/telemetry/latest', [TelemetryController::class, 'latest'])->middleware(AuthenticateApplication::class.':telemetry:read');
    Route::post('telemetry/latest/query', [TelemetryController::class, 'latestBatch'])->middleware(AuthenticateApplication::class.':telemetry:read');
    Route::get('telemetry/stream', [TelemetryStreamController::class, 'stream'])->middleware(AuthenticateApplication::class.':telemetry:stream');
    Route::get('devices/{uuid}/telemetry/history', [TelemetryController::class, 'history'])->middleware(AuthenticateApplication::class.':telemetry:read');
    Route::get('devices', [ReadController::class, 'devices'])->middleware(AuthenticateApplication::class.':devices:read');
    Route::get('devices/{uuid}', [ReadController::class, 'device'])->middleware(AuthenticateApplication::class.':devices:read,partner');
    Route::get('alerts', [ReadController::class, 'alerts'])->middleware(AuthenticateApplication::class.':alerts:read');
    Route::get('alerts/{uuid}', [ReadController::class, 'alert'])->middleware(AuthenticateApplication::class.':alerts:read');
    Route::get('sites', [SiteReadController::class, 'sites'])->middleware(AuthenticateApplication::class.':entities:read');
    Route::get('entities', [EntityReadController::class, 'entities'])->middleware(AuthenticateApplication::class.':entities:read');
});

// A partner application acting for the person who connected it (ADR-033, level `operate`).
// Passport validates the person's token; AuthenticatePartner the connection. An application
// token is refused here whatever its abilities.
Route::prefix('integration/v1/organizations/{organization}')->whereUuid(['organization', 'uuid'])->middleware(['throttle:240,1', 'auth:partner', AuthenticatePartner::class])->group(function (): void {
    Route::post('devices/{uuid}/commands/send', [PartnerController::class, 'send']);
    Route::get('commands/{uuid}', [PartnerController::class, 'show']);
    Route::post('alerts/{uuid}/acknowledge', [PartnerController::class, 'acknowledge']);
});
