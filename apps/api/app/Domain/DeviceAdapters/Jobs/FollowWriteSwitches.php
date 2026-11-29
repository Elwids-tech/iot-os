<?php

declare(strict_types=1);

namespace App\Domain\DeviceAdapters\Jobs;

use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Services\BuildingWrites;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;

/**
 * Deploys again the data sources that were being deployed when a writing switch was
 * turned or the write sign-in changed (spec 040): the deployment under way may have read
 * the connection before the change, so the adapter would keep, or lack, a write sign-in
 * the connection no longer agrees with.
 */
final class FollowWriteSwitches implements ShouldQueue
{
    use Queueable;

    public int $tries = 1;

    public function __construct(public int $connectionId, public int $actorId, public int $attempt)
    {
        $this->onQueue('device-adapters')->onConnection(config('adapters.queue_connection', 'database'));
    }

    public function handle(BuildingWrites $writes): void
    {
        if ($connection = AdapterConnection::find($this->connectionId)) {
            $writes->redeploy($connection, $this->actorId, $this->attempt);
        }
    }
}
