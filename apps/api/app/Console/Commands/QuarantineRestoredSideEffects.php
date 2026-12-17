<?php

namespace App\Console\Commands;

use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;

final class QuarantineRestoredSideEffects extends Command
{
    protected $signature = 'deployment:quarantine-restore';

    protected $description = 'Cancel restored external side effects before an isolated recovery is resumed';

    public function handle(): int
    {
        if (! config('deployment.recovery_mode')) {
            $this->error('This command requires explicit IOT_RECOVERY_MODE=true on the isolated restore job.');

            return self::FAILURE;
        }
        DB::transaction(function (): void {
            DB::table('jobs')->delete(); // PHP's queue; the Go build's is below.
            DB::table('device_commands')->whereNotNull('outstanding_key')->update(['status' => 'uncertain', 'outstanding_key' => null, 'completed_at' => now(), 'expires_at' => now(), 'diagnostic' => 'Cancelled by isolated backup recovery; never replay automatically.']);
            DB::table('device_outbox')->where('type', 'device.command.v1')->whereNull('published_at')->update(['published_at' => now()]);
            DB::table('automation_alert_deliveries')->where('status', 'pending')->update(['status' => 'failed', 'diagnostic' => 'Suppressed by isolated backup recovery.']);
            // A restored copy must never push to real phones (spec 033).
            DB::table('push_summaries')->where('status', 'pending')->update(['status' => 'failed', 'diagnostic' => 'Suppressed by isolated backup recovery.']);
            DB::table('push_devices')->delete();
            DB::table('integration_webhooks')->update(['enabled' => false]);
            DB::table('integration_webhook_deliveries')->where('status', 'pending')->update(['status' => 'cancelled', 'diagnostic' => 'Suppressed by isolated backup recovery.']);
            if (DB::getDriverName() === 'pgsql') {
                // The Go build queues its jobs (invoice charges, mail, adapter deploys) in its
                // own table, delayed and reserved ones included (spec 041). The schema is on
                // every database; the table only once a Go build has migrated.
                if (DB::selectOne("select to_regclass('api_go.jobs') is not null as present")->present) {
                    DB::table('api_go.jobs')->delete();
                }
                // Quarantine job is run with the postgres recovery role, not the API role.
                DB::table('device_runtime.commands')->whereIn('status', ['dispatching', 'sent'])->update(['status' => 'uncertain', 'expires_at' => now(), 'diagnostic' => 'Suppressed by backup recovery.']);
            }
        });
        $this->info('Restored commands and queued notifications suppressed; webhooks disabled. Review before resuming.');

        return self::SUCCESS;
    }
}
