<?php

declare(strict_types=1);

namespace App\Domain\Devices\Models;

use Illuminate\Database\Eloquent\Relations\BelongsTo;

/**
 * One point of one device taken out of automatic through the platform (spec 040
 * FR-018): open until the point is observed back on its automatic value.
 */
final class DeviceOverride extends DeviceModel
{
    /** Ended by a person's command, by the platform when the duration ended, or at the building. */
    public const ENDED = ['released', 'duration', 'building'];

    protected $table = 'overrides';

    protected function casts(): array
    {
        return ['value' => 'json', 'automatic' => 'json', 'started_at' => 'immutable_datetime', 'release_at' => 'immutable_datetime',
            'release_failed_at' => 'immutable_datetime', 'released_at' => 'immutable_datetime'];
    }

    public function device(): BelongsTo
    {
        return $this->belongsTo(Device::class);
    }

    public function command(): BelongsTo
    {
        return $this->belongsTo(DeviceCommand::class, 'device_command_id');
    }

    public function releaseCommand(): BelongsTo
    {
        return $this->belongsTo(DeviceCommand::class, 'release_command_id');
    }
}
