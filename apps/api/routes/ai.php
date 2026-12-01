<?php

declare(strict_types=1);

use App\Domain\Agents\Http\Controllers\AuthorizationController;
use App\Domain\Agents\Http\Middleware\AuthenticateAgent;
use App\Domain\Agents\Http\Middleware\RequireAgentAccess;
use App\Domain\Agents\Http\Middleware\RequireMcpResource;
use App\Domain\Agents\Mcp\PlatformServer;
use App\Domain\Authentication\Http\Middleware\RequireTwoStep;
use App\Domain\Authentication\Http\Middleware\RestrictImpersonation;
use Illuminate\Support\Facades\Route;
use Laravel\Mcp\Facades\Mcp;
use Laravel\Mcp\Server\Http\Controllers\OAuthRegisterController;
use Laravel\Passport\Http\Controllers\AccessTokenController;

/*
 * AI agents (spec 004, ADR-018). laravel/mcp serves discovery, Passport issues codes
 * and tokens, and the portal's /connect page takes consent. The agent routes answer 404
 * while IOT_AGENTS_ENABLED is false. Partner applications acting for a person (ADR-033)
 * share the authorize and token endpoints, which stay while either switch is on.
 */
Route::middleware(RequireAgentAccess::class)->group(function (): void {
    Mcp::oauthRoutes(registration: false);

    // Dynamic client registration, rate limited (clients register once per connection).
    // A partner application's client is made with its integration application instead.
    Route::post('oauth/register', OAuthRegisterController::class)
        ->middleware('throttle:10,1')
        ->name('mcp.oauth.register');

    // The MCP endpoint: Passport validates the token, AuthenticateAgent the connection.
    Mcp::web('/mcp', PlatformServer::class)->middleware(['auth:mcp', AuthenticateAgent::class]);
});

Route::middleware(RequireAgentAccess::class.':any')->group(function (): void {
    // Passport's endpoints under the names laravel/mcp's metadata points at. Consent is
    // always asked, and Passport's own approve and deny routes are not registered: the
    // portal completes consent. A person who must set up two-step does that first (spec 034).
    Route::get('oauth/authorize', [AuthorizationController::class, 'authorize'])
        ->middleware(['web', RequireMcpResource::class, RequireTwoStep::class, RestrictImpersonation::class])
        ->name('passport.authorizations.authorize');
    Route::post('oauth/token', [AccessTokenController::class, 'issueToken'])
        ->middleware(['throttle:60,1', RequireMcpResource::class])
        ->name('passport.token');
});
