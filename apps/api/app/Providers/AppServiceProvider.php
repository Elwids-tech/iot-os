<?php

namespace App\Providers;

use App\Domain\Authorization\Permissions\PlatformAdministrationPermission;
use App\Domain\Authorization\Services\PlatformAuthorization;
use App\Domain\Billing\Contracts\SmsAllowance;
use App\Domain\Billing\Services\Usage;
use App\Domain\Branding\Contracts\CertificateReader;
use App\Domain\Branding\Contracts\DnsResolver;
use App\Domain\Branding\Services\ProxyCertificateReader;
use App\Domain\Branding\Services\SystemDnsResolver;
use App\Domain\DeviceProfiles\Services\PublishedParameters;
use App\Domain\DeviceProfiles\Services\UnitCatalogue;
use App\Domain\Shared\Models\User;
use App\Support\Build\ApiBuild;
use App\Support\Build\BuildGuard;
use App\Support\Operations;
use Illuminate\Auth\Events\Login;
use Illuminate\Cache\RateLimiting\Limit;
use Illuminate\Console\Events\CommandStarting;
use Illuminate\Foundation\Events\DiagnosingHealth;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\ServiceProvider;
use Illuminate\Support\Str;

class AppServiceProvider extends ServiceProvider
{
    /**
     * Register any application services.
     */
    public function register(): void
    {
        // Memoizes published artifacts for one request or queued job.
        $this->app->scoped(PublishedParameters::class);
        $this->app->singleton(UnitCatalogue::class);
        // Spec 011's SMS sender reserves parts in the billing account's allowance (spec 028).
        $this->app->bind(SmsAllowance::class, Usage::class);
        // The custom domain check (spec 036) reads DNS through this; tests swap a fake in.
        $this->app->bind(DnsResolver::class, SystemDnsResolver::class);
        $this->app->bind(CertificateReader::class, ProxyCertificateReader::class);
    }

    /**
     * Bootstrap any application services.
     */
    public function boot(): void
    {
        // Sanctum's session middleware runs before a guest login, so seed the
        // password fingerprint at login rather than waiting for a later request.
        Event::listen(Login::class, static function (Login $event): void {
            if ($event->guard === 'web' && request()->hasSession()) {
                request()->session()->put('password_hash_web', Auth::guard('web')->hashPasswordForCookie($event->user->getAuthPassword()));
            }
        });

        RateLimiter::for('password-recovery', static function (Request $request): array {
            $email = $request->input('email');

            return [
                Limit::perMinute(10)->by('recovery-ip:'.$request->ip()),
                Limit::perHour(5)->by('recovery-email:'.hash('sha256', is_string($email) ? Str::lower(trim($email)) : 'invalid')),
            ];
        });
        // Credential guessing: a few tries per account from one address, and a wider cap per
        // address. There is deliberately no per-account limit across addresses, which would
        // let anyone lock a real user out.
        // The code step (spec 034, FR-010) carries no email: it counts against the same
        // account and address as the password that started it.
        RateLimiter::for('login', static function (Request $request): array {
            $email = $request->input('email')
                ?? ($request->hasSession() ? $request->session()->get('two_step.pending.email') : null);
            $tooMany = static fn (Request $request, array $headers) => response()->json([
                'message' => 'Too many sign-in attempts. Try again in '.($headers['Retry-After'] ?? 60).' seconds.',
            ], 429, $headers);

            return [
                Limit::perMinute(5)->by('login-account:'.hash('sha256', (is_string($email) ? Str::lower(trim($email)) : 'invalid').'|'.$request->ip()))->response($tooMany),
                Limit::perMinute(30)->by('login-ip:'.$request->ip())->response($tooMany),
            ];
        });
        RateLimiter::for('password-reset', static fn (Request $request) => Limit::perMinute(10)->by('reset-ip:'.$request->ip()));
        // Invitations send email, so bound how many one person or one organization can trigger.
        RateLimiter::for('organization-invitations', static function (Request $request): array {
            $organization = $request->route('organization');

            return [
                Limit::perMinute(20)->by('invitations-user:'.$request->user()?->getAuthIdentifier()),
                Limit::perDay(200)->by('invitations-organization:'.(is_object($organization) ? $organization->getKey() : (string) $organization)),
            ];
        });

        // Support tickets (spec 015) email the team and the people on a ticket.
        // Spec 038: browsing an OPC UA server, per connection (contracts/api.md).
        RateLimiter::for('opcua-browse', static fn (Request $request) => Limit::perMinute((int) config('adapters.opcua.browse_per_minute'))
            ->by('opcua-browse-organization:'.implode(':', array_map(static fn ($bound) => is_object($bound) ? $bound->getRouteKey() : (string) $bound, [$request->route('organization'), $request->route('connection')]))));
        RateLimiter::for('support-tickets', static fn (Request $request) => Limit::perHour(10)->by('support-tickets-user:'.$request->user()?->getAuthIdentifier()));
        RateLimiter::for('support-messages', static fn (Request $request) => Limit::perHour(60)->by('support-messages-user:'.$request->user()?->getAuthIdentifier()));

        Queue::looping(static function (): void {
            BuildGuard::tick();
            Operations::heartbeat();
        });
        // Spec 041: one application per database. A worker, scheduler or API server of
        // this application stops on a database the Go application owns, and the health
        // probe fails there.
        Event::listen(CommandStarting::class, static fn (CommandStarting $event) => BuildGuard::starting($event->command));
        Event::listen(DiagnosingHealth::class, static function (): void {
            if (($owner = BuildGuard::probe()) !== null) {
                throw new \RuntimeException(ApiBuild::refusal($owner));
            }
        });

        Gate::before(static fn (?User $user): ?bool => $user?->is_super_admin ? true : null);

        foreach (PlatformAdministrationPermission::cases() as $permission) {
            Gate::define($permission->value, static function (User $user) use ($permission): bool {
                return app(PlatformAuthorization::class)->allows($user, $permission);
            });
        }
    }
}
