<?php

use App\Support\Build\ApiBuild;
use App\Support\Build\BuildGuard;
use App\Support\Operations;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;

Route::get('/', function () {
    return view('welcome');
});

Route::get('/health/ready', function (Operations $operations) {
    abort_unless(config('deployment.ops_enabled'), 404);
    $ready = BuildGuard::probe() === null && $operations->ready();

    return response()->json(['ok' => $ready], $ready ? 200 : 503);
});
// Which application answers, and whether it owns the database (spec 041, contract
// `api.build.v1`). 503 while the Go application owns it. A probe is no visit: it gets
// no session and no cookies.
Route::get('/health/build', function (ApiBuild $build) {
    $information = $build->information();

    return response()->json($information, $information['owner'] === ApiBuild::IMPLEMENTATION ? 200 : 503)
        ->header('Cache-Control', 'no-store');
})->withoutMiddleware('web');
Route::get('/internal/ops/metrics', function (Request $request, Operations $operations) {
    $token = config('deployment.metrics_token');
    abort_unless(config('deployment.ops_enabled') && is_string($token) && strlen($token) >= 32 && hash_equals($token, $request->bearerToken() ?? ''), 403);

    return response($operations->metrics(), 200, ['Content-Type' => 'text/plain; version=0.0.4']);
});
