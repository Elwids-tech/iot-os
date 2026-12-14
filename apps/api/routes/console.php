<?php

use App\Domain\Assistant\Services\AssistantRecovery;
use App\Domain\Devices\Services\Overrides;
use App\Domain\Devices\Services\RuntimeLedgers;
use App\Domain\Integrations\Services\StreamSessions;
use App\Support\Operations;
use Illuminate\Foundation\Inspiring;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schedule;

Artisan::command('assistant:recover', function () {
    app(AssistantRecovery::class)->recover();
    $this->info('Stale assistant runs recovered.');
})->purpose('Release reservations and close interrupted assistant responses');

Artisan::command('devices:prune-ledgers', function (RuntimeLedgers $ledgers) {
    $deleted = $ledgers->prune();
    $this->info("Pruned {$deleted['outbox']} published outbox events and {$deleted['inbox']} inbox entries.");
})->purpose('Remove runtime outbox and inbox rows that no longer protect against redelivery');

Artisan::command('overrides:release {--wait=0 : Seconds to stay and release the overrides that fall due meanwhile}', function (Overrides $overrides) {
    $sent = $overrides->releaseDue();
    // Run once a minute, it stays for most of that minute, so an override is released
    // at the second it is due and not at the next run (spec 040 SC-006).
    // One clock, the application's: an override's times are on it, and a frozen clock
    // (tests) must not leave the run waiting for a time that never comes.
    $until = now()->getTimestamp() + (int) $this->option('wait');
    while (($next = $overrides->nextDue()) && $next->getTimestamp() < $until) {
        usleep((int) max(0, ($next->getTimestamp() + 0.2 - (float) now()->format('U.u')) * 1_000_000));
        if (now()->lt($next)) {
            break;
        }
        $sent += $overrides->releaseDue();
    }
    $this->info("Sent {$sent} override releases.");
})->purpose('Release the overrides whose duration ended, once each (spec 040)');

Artisan::command('integrations:prune-stream-sessions', function (StreamSessions $sessions) {
    $deleted = $sessions->prune();
    $this->info("Pruned {$deleted} telemetry stream sessions older than ".StreamSessions::KEEP_DAYS.' days.');
})->purpose('Remove telemetry stream session rows that no longer count against a limit or interest an operator');

Artisan::command('inspire', function () {
    $this->comment(Inspiring::quote());
})->purpose('Display an inspiring quote');

// Named, so the Go build's scheduler parity test can match them (spec 041, T083).
Schedule::call(fn () => Operations::heartbeat('scheduler'))->name('operations-heartbeat')->everyMinute();
// Every overlap lock lapses well inside the task's own interval. Laravel's default is 24
// hours, so a run the kernel killed (out of memory) or a restart cut short held its lock
// for a day and the task silently skipped every run until then (docs/dev/gotchas.md).
Schedule::command('assistant:recover')->everyMinute()->withoutOverlapping(10);
// An override is released when its duration ends (spec 040 SC-006): the run stays for its
// minute, in the background so the other minute tasks do not wait for it. Its lock lapses
// after two minutes, so a run cut short by a restart never holds releases back for long.
Schedule::command('overrides:release --wait=55')->everyMinute()->withoutOverlapping(2)->runInBackground();
Schedule::command('devices:prune-ledgers')->dailyAt('03:15')->withoutOverlapping(120);
Schedule::command('agents:prune')->dailyAt('03:30')->withoutOverlapping(120);
Schedule::command('adapters:prune')->dailyAt('03:40')->withoutOverlapping(120);
Schedule::command('adapters:check-certificates')->dailyAt('07:10')->withoutOverlapping(120);
Schedule::command('alerts:prune-notifications')->dailyAt('03:45')->withoutOverlapping(120);
Schedule::command('integrations:prune-stream-sessions')->dailyAt('03:50')->withoutOverlapping(120);
Schedule::command('billing:prune')->dailyAt('03:30')->withoutOverlapping(120);
// Hourly, so a trial that ended while the control plane was down ends soon after it is back.
Schedule::command('billing:end-trials')->hourlyAt(5)->withoutOverlapping(30);
Schedule::command('billing:device-peaks')->dailyAt('00:15')->withoutOverlapping(120);
Schedule::command('billing:retention-warnings')->dailyAt('08:00')->withoutOverlapping(120);
Schedule::command('billing:draft-invoices')->dailyAt('02:10')->withoutOverlapping(120);
Schedule::command('billing:payment-reminders')->dailyAt('09:00')->withoutOverlapping(120);
Schedule::command('passport:purge')->dailyAt('03:35')->withoutOverlapping(120);
Schedule::command('auth:prune-kept-sign-ins')->dailyAt('03:55')->withoutOverlapping(120);
Schedule::command('sign-ups:prune')->dailyAt('04:10')->withoutOverlapping(120);
Schedule::command('branding:prune-assets')->dailyAt('04:20')->withoutOverlapping(120);
// Custom domains (spec 036): waiting requests each run, serving ones every 15 minutes.
Schedule::command('branding:check-addresses')->everyTwoMinutes()->withoutOverlapping(10);

Schedule::call(function (): void {
    if (config('deployment.ops_enabled')) {
        DB::table('operation_http_buckets')->where('minute', '<', time() - 3600)->delete();
    }
})->name('operations-prune-http-buckets')->everyFiveMinutes();
