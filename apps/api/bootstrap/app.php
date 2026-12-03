<?php

use App\Domain\Agents\Console\ExportToolCatalogue;
use App\Domain\Agents\Console\PruneAgents;
use App\Domain\Authentication\Console\PruneKeptSignIns;
use App\Domain\Authentication\Console\ResetTwoStepCommand;
use App\Domain\Authentication\Http\Middleware\RequireTwoStep;
use App\Domain\Authentication\Http\Middleware\RestrictImpersonation;
use App\Domain\Authentication\Http\Middleware\ResumeKeptSignIn;
use App\Domain\Automation\Console\AutomationWorker;
use App\Domain\Automation\Console\PruneAlertNotifications;
use App\Domain\Billing\Console\DraftInvoices;
use App\Domain\Billing\Console\EndTrials;
use App\Domain\Billing\Console\PaymentReminders;
use App\Domain\Billing\Console\PruneBilling;
use App\Domain\Billing\Console\RecordDevicePeaks;
use App\Domain\Billing\Console\RetentionWarnings;
use App\Domain\Branding\Console\CheckPortalAddresses;
use App\Domain\Branding\Console\PruneBrandAssets;
use App\Domain\Branding\Console\ServingName;
use App\Domain\Branding\Http\Middleware\ApplyPortalAddress;
use App\Domain\Branding\Http\Middleware\EnsurePortalAccess;
use App\Domain\DeviceAdapters\Console\CheckConnectionCertificates;
use App\Domain\DeviceAdapters\Console\PruneAdapterRecords;
use App\Domain\DeviceAdapters\Console\TimestampAudit;
use App\Domain\DeviceProfiles\Exceptions\ProfileDraftConflictException;
use App\Domain\DeviceProfiles\Exceptions\ProfileValidationException;
use App\Domain\Entities\Console\SeedScale;
use App\Domain\Firmware\Console\StarterFixtures;
use App\Domain\Help\Console\ValidateHelp;
use App\Domain\Integrations\Console\WebhookWorker;
use App\Domain\SignUp\Console\PruneSignUps;
use App\Http\Middleware\NoStorePrivateResponses;
use App\Http\Middleware\OperationRequestLog;
use App\Http\Middleware\TrustDeploymentProxies;
use App\Support\Build\Console\ClaimBuild;
use Illuminate\Contracts\Auth\Middleware\AuthenticatesRequests;
use Illuminate\Foundation\Application;
use Illuminate\Foundation\Configuration\Exceptions;
use Illuminate\Foundation\Configuration\Middleware;
use Illuminate\Http\Middleware\TrustProxies;
use Illuminate\Http\Request;

return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(
        web: __DIR__.'/../routes/web.php',
        api: __DIR__.'/../routes/api.php',
        commands: __DIR__.'/../routes/console.php',
        health: '/up',
    )
    ->withCommands([ClaimBuild::class, StarterFixtures::class, WebhookWorker::class, AutomationWorker::class, PruneAlertNotifications::class, ValidateHelp::class, PruneAgents::class, ExportToolCatalogue::class, PruneAdapterRecords::class, CheckConnectionCertificates::class, TimestampAudit::class, PruneBilling::class, RecordDevicePeaks::class, RetentionWarnings::class, DraftInvoices::class, PaymentReminders::class, EndTrials::class, PruneKeptSignIns::class, ResetTwoStepCommand::class, PruneSignUps::class, PruneBrandAssets::class, CheckPortalAddresses::class, ServingName::class, SeedScale::class])
    ->withMiddleware(function (Middleware $middleware): void {
        $middleware->statefulApi();
        // Keep me signed in (spec 033, R11): after Sanctum has started the session, and
        // ahead of `auth:sanctum`, which the priority list would otherwise sort first.
        $middleware->appendToGroup('api', ResumeKeptSignIn::class);
        $middleware->prependToPriorityList(AuthenticatesRequests::class, ResumeKeptSignIn::class);
        // Required two-step (spec 034, R7): once `auth:sanctum` has resolved the person.
        $middleware->appendToGroup('api', RequireTwoStep::class);
        $middleware->appendToPriorityList(AuthenticatesRequests::class, RequireTwoStep::class);
        // A super administrator acting as someone cannot change that person's sign-in security.
        $middleware->appendToGroup('api', RestrictImpersonation::class);
        // A portal address admits only its account's people (spec 036, R8), on every request.
        $middleware->appendToGroup('api', EnsurePortalAccess::class);
        $middleware->appendToPriorityList(AuthenticatesRequests::class, EnsurePortalAccess::class);
        $middleware->appendToGroup('api', NoStorePrivateResponses::class);
        // A signed-out person starting an agent connection signs in on the portal, which
        // then returns to the authorize URL. Other routes keep their behaviour.
        $middleware->redirectGuestsTo(fn (Request $request): ?string => $request->routeIs('passport.authorizations.authorize')
            ? rtrim((string) config('app.frontend_url'), '/').'/connect?'.http_build_query(['return' => $request->fullUrl()])
            : null);
        $middleware->replace(TrustProxies::class, TrustDeploymentProxies::class);
        $middleware->append(OperationRequestLog::class);
        // Which portal address a request came from (spec 036, R4). Global, so it runs
        // before Sanctum decides whether the request is stateful and before the session
        // cookie's domain is read.
        $middleware->append(ApplyPortalAddress::class);
    })
    ->withExceptions(function (Exceptions $exceptions): void {
        $exceptions->render(function (ProfileValidationException $exception, Request $request) {
            if (! $request->is('api/*')) {
                return null;
            }

            return response()->json([
                'message' => $exception->getMessage(),
                'diagnostics' => array_map(static fn ($diagnostic): array => $diagnostic->toArray(), $exception->diagnostics),
            ], 422);
        });
        $exceptions->render(function (ProfileDraftConflictException $exception, Request $request) {
            if (! $request->is('api/*')) {
                return null;
            }

            return response()->json(['message' => $exception->getMessage(), 'code' => 'profile.draft_conflict'], 409);
        });
        $exceptions->shouldRenderJsonWhen(
            fn (Request $request) => $request->is('api/*') || $request->expectsJson(),
        );
    })->create();
