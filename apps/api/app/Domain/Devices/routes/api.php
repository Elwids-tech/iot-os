<?php

declare(strict_types=1);

use App\Domain\Authorization\Http\Middleware\ResolveOrganizationContext;
use App\Domain\Authorization\Permissions\PlatformAdministrationPermission;
use App\Domain\Devices\Http\Controllers\BulkOnboardingController;
use App\Domain\Devices\Http\Controllers\CommandController;
use App\Domain\Devices\Http\Controllers\DeviceController;
use App\Domain\Devices\Http\Controllers\DeviceLinkController;
use App\Domain\Devices\Http\Controllers\DeviceMoveController;
use App\Domain\Devices\Http\Controllers\DiscoveryController;
use App\Domain\Devices\Http\Controllers\OnboardingController;
use App\Domain\Devices\Http\Controllers\OverrideController;
use App\Domain\Devices\Http\Controllers\RetentionController;
use App\Domain\Devices\Http\Controllers\RuntimeController;
use App\Domain\Devices\Http\Controllers\RuntimeStatusController;
use App\Domain\Devices\Http\Controllers\SiteController;
use App\Domain\Devices\Http\Controllers\TelemetryCaptureController;
use App\Domain\Devices\Http\Middleware\AuthenticateDeviceRuntime;
use Illuminate\Support\Facades\Route;

Route::prefix('v1/organizations/{organization}')->whereUuid(['organization', 'capture', 'device', 'operation', 'site', 'command', 'connection', 'gateway', 'candidate', 'run', 'move'])->middleware(['auth:sanctum', ResolveOrganizationContext::class])->group(function (): void {
    Route::get('telemetry-captures', [TelemetryCaptureController::class, 'index']);
    Route::post('telemetry-captures', [TelemetryCaptureController::class, 'store'])->middleware('throttle:20,1');
    Route::get('telemetry-captures/{capture}', [TelemetryCaptureController::class, 'show']);
    Route::post('telemetry-captures/{capture}', [TelemetryCaptureController::class, 'update']);
    Route::post('telemetry-captures/{capture}/diagnose', [TelemetryCaptureController::class, 'diagnose'])->middleware('throttle:6,1');
    Route::get('runtime-status', RuntimeStatusController::class);
    Route::get('devices', [DeviceController::class, 'index']);
    Route::post('device-onboardings', [OnboardingController::class, 'store'])->middleware('throttle:20,1');
    Route::get('devices/{device}/onboarding', [OnboardingController::class, 'show']);
    Route::post('devices/{device}/onboarding/provision', [OnboardingController::class, 'provision'])->middleware('throttle:10,1');
    Route::post('devices/{device}/connection-kit', [OnboardingController::class, 'kit'])->middleware('throttle:10,1');
    Route::get('devices/{device}/connection-kit/archive', [OnboardingController::class, 'archive'])->middleware('throttle:10,1');
    Route::post('devices', [DeviceController::class, 'store']);
    Route::get('devices/{device}', [DeviceController::class, 'show']);
    Route::patch('devices/{device}', [DeviceController::class, 'update']);
    Route::post('devices/{device}/archive', [DeviceController::class, 'archive']);
    Route::put('devices/{device}/configuration', [DeviceController::class, 'saveConfiguration']);
    Route::get('devices/{device}/mapping-suggestions', [DeviceController::class, 'mappingSuggestions']);
    Route::post('devices/{device}/validate', [DeviceController::class, 'validateConfiguration']);
    Route::post('devices/{device}/lifecycle', [DeviceController::class, 'lifecycle']);
    Route::get('devices/{device}/operations/{operation}', [DeviceController::class, 'operation']);
    Route::post('devices/{device}/activate', [DeviceController::class, 'activate']);
    Route::post('devices/{device}/deactivate', [DeviceController::class, 'deactivate']);
    Route::get('device-move-targets', [DeviceMoveController::class, 'targets']);
    Route::post('device-moves/preview', [DeviceMoveController::class, 'preview'])->middleware('throttle:60,1');
    Route::post('device-moves', [DeviceMoveController::class, 'store'])->middleware('throttle:20,1');
    Route::get('device-moves/{move}', [DeviceMoveController::class, 'show']);
    Route::post('devices/{device}/link/history', [DeviceLinkController::class, 'history']);
    Route::get('sites', [SiteController::class, 'index']);
    Route::post('sites', [SiteController::class, 'store']);
    Route::patch('sites/{site}', [SiteController::class, 'update']);
    Route::delete('sites/{site}', [SiteController::class, 'destroy']);
    Route::put('settings/timezone', [SiteController::class, 'updateOrganizationTimezone']);
    Route::get('devices/{device}/measurements/latest', [DeviceController::class, 'latest']);
    Route::get('devices/{device}/measurements/history', [DeviceController::class, 'history']);
    Route::get('devices/{device}/measurements/records', [DeviceController::class, 'historyRecords']);
    Route::get('devices/{device}/measurements/state-history', [DeviceController::class, 'stateHistory']);
    Route::get('devices/{device}/measurements/increase', [DeviceController::class, 'counterIncrease']);
    Route::get('devices/{device}/commands', [CommandController::class, 'index']);
    Route::post('devices/{device}/commands', [CommandController::class, 'prepare']);
    Route::post('devices/{device}/commands/send', [CommandController::class, 'send']);
    Route::post('devices/{device}/commands/{command}/confirm', [CommandController::class, 'confirm']);
    Route::post('devices/{device}/commands/{command}/cancel', [CommandController::class, 'cancel']);
    Route::get('overrides', [OverrideController::class, 'index']);
    Route::get('devices/{device}/overrides', [OverrideController::class, 'device']);
    Route::post('devices/{device}/overrides/release', [OverrideController::class, 'release']);
    Route::put('settings/override-duration', [OverrideController::class, 'updateDefault']);
    Route::get('sparkplug-connections', [DiscoveryController::class, 'connections']);
    Route::post('sparkplug-connections', [DiscoveryController::class, 'storeConnection']);
    Route::post('sparkplug-connections/{connection}/provision', [DiscoveryController::class, 'provisionConnection']);
    Route::get('gateways', [DiscoveryController::class, 'gateways']);
    Route::post('gateways', [DiscoveryController::class, 'storeGateway']);
    Route::post('gateways/{gateway}/provision', [DiscoveryController::class, 'provisionGateway']);
    Route::post('gateways/{gateway}/bulk-onboardings', [BulkOnboardingController::class, 'store'])->middleware('throttle:5,1');
    Route::get('bulk-onboardings/{run}', [BulkOnboardingController::class, 'show']);
    Route::post('bulk-onboardings/{run}/retry', [BulkOnboardingController::class, 'retry'])->middleware('throttle:5,1');
    Route::get('discovery-candidates', [DiscoveryController::class, 'candidates']);
    Route::get('discovery-candidates/{candidate}', [DiscoveryController::class, 'candidate']);
    Route::patch('discovery-candidates/{candidate}', [DiscoveryController::class, 'review']);
});

Route::prefix('v1/admin')->middleware(['auth:sanctum', 'can:'.PlatformAdministrationPermission::MANAGE_RETENTION->value])->group(function (): void {
    Route::get('settings/telemetry-retention', [RetentionController::class, 'show'])->name('v1.admin.settings.telemetry-retention.show');
    Route::put('settings/telemetry-retention', [RetentionController::class, 'update'])->name('v1.admin.settings.telemetry-retention.update');
    Route::get('organizations/{organization}/settings/telemetry-retention', [RetentionController::class, 'show'])->whereUuid('organization')
        ->name('v1.admin.organizations.settings.telemetry-retention.show');
    Route::put('organizations/{organization}/settings/telemetry-retention', [RetentionController::class, 'update'])->whereUuid('organization')
        ->name('v1.admin.organizations.settings.telemetry-retention.update');
    // The settings page's organization picker; `organizations.index` needs manage-organizations.
    Route::get('settings/telemetry-retention/organizations', [RetentionController::class, 'organizations'])
        ->name('v1.admin.settings.telemetry-retention.organizations');
});

Route::prefix('internal/devices')->middleware(AuthenticateDeviceRuntime::class)->group(function (): void {
    Route::get('state', [RuntimeController::class, 'state']);
    Route::post('outbox/claim', [RuntimeController::class, 'claim']);
    Route::post('outbox/ack', [RuntimeController::class, 'acknowledge']);
    // Only a UUID names an outbox row: anything else is no route, not a failed lookup.
    Route::post('outbox/{event}/ack', [RuntimeController::class, 'ack'])->whereUuid('event');
    Route::post('automation-command-check', [RuntimeController::class, 'automationCommandCheck']);
    Route::post('events', [RuntimeController::class, 'event']);
    Route::post('events/batch', [RuntimeController::class, 'events']);
});
