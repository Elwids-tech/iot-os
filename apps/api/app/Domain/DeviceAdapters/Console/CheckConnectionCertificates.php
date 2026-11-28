<?php

declare(strict_types=1);

namespace App\Domain\DeviceAdapters\Console;

use App\Domain\Audit\Services\ActivityLog;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use App\Domain\DeviceAdapters\Notifications\CertificateExpiringNotification;
use App\Domain\Devices\Permissions\DevicePermission;
use App\Domain\Shared\Models\Organization;
use App\Domain\Shared\Models\User;
use Carbon\CarbonImmutable;
use Illuminate\Console\Command;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Notification;
use Spatie\Permission\Exceptions\PermissionDoesNotExist;
use Spatie\Permission\PermissionRegistrar;

/**
 * Marks OPC UA connections whose certificates expire within 30 days, the server's or
 * the platform's for that connection, and tells the organization's people with
 * Device.manage once per certificate (spec 038 US5 scenario 3, FR-043, T079). A renewed
 * certificate clears its notice; an expired one keeps it.
 */
final class CheckConnectionCertificates extends Command
{
    public const DAYS = 30;

    protected $signature = 'adapters:check-certificates {--now= : Check as of this time instead of now}';

    protected $description = 'Mark OPC UA connections whose certificates expire within 30 days and tell their managers once';

    public function handle(): int
    {
        $now = $this->option('now') ? CarbonImmutable::parse((string) $this->option('now')) : CarbonImmutable::now();
        $told = 0;
        AdapterConnection::query()->orderBy('id')->each(function (AdapterConnection $connection) use ($now, &$told): void {
            $notices = [];
            foreach ($this->certificates($connection) as $which => [$fingerprint, $expires]) {
                if (! $fingerprint || ! $expires || $expires->gt($now->addDays(self::DAYS))) {
                    continue;
                }
                $earlier = $connection->certificate_notices[$which] ?? null;
                $notices[$which] = ['certificate' => $which, 'fingerprint' => $fingerprint, 'expires_at' => $expires->toIso8601String(),
                    'notified_at' => ($earlier['fingerprint'] ?? null) === $fingerprint ? ($earlier['notified_at'] ?? null) : null];
            }
            foreach ($notices as $which => $notice) {
                if ($notice['notified_at'] === null) {
                    $this->tell($connection, $notice);
                    $notices[$which]['notified_at'] = $now->toIso8601String();
                    $told++;
                }
            }
            if (($connection->certificate_notices ?? []) !== $notices) {
                $connection->certificate_notices = $notices ?: null;
                $connection->saveQuietly();
            }
        });
        $this->info("Told people about {$told} expiring connection certificates.");

        return self::SUCCESS;
    }

    /** @return array<string, array{0: ?string, 1: ?CarbonImmutable}> */
    private function certificates(AdapterConnection $connection): array
    {
        $server = $connection->server_certificate;

        return [
            'server' => [$server['fingerprint'] ?? null, filled($server['valid_to'] ?? null) ? CarbonImmutable::parse($server['valid_to']) : null],
            'platform' => [AdapterConnection::fingerprint($connection->client_certificate),
                $connection->client_certificate_expires_at ? CarbonImmutable::parse($connection->client_certificate_expires_at) : null],
        ];
    }

    private function tell(AdapterConnection $connection, array $notice): void
    {
        $organization = Organization::find($connection->organization_id);
        if (! $organization) {
            return;
        }
        $sources = DeviceAdapter::where('adapter_connection_id', $connection->id)->orderBy('name')->get(['uuid', 'name']);
        $people = $this->managers($organization);
        if ($people->isNotEmpty()) {
            Notification::send($people, new CertificateExpiringNotification($organization, $connection->name, $notice['certificate'], CarbonImmutable::parse($notice['expires_at']), $sources->first()?->uuid));
        }
        ActivityLog::record('device.adapter_connection.certificate_expiring', $connection->organization_id, null, $connection->uuid,
            ['name' => $connection->name, 'certificate' => $notice['certificate'], 'expires_at' => $notice['expires_at'], 'told' => $people->count()]);
    }

    /** @return Collection<int, User> the organization's members who may manage devices */
    private function managers(Organization $organization): Collection
    {
        $registrar = app(PermissionRegistrar::class);
        $previous = $registrar->getPermissionsTeamId();
        $registrar->setPermissionsTeamId($organization->id);
        try {
            return $organization->users()->get()->filter(function (User $user): bool {
                $user->unsetRelation('roles')->unsetRelation('permissions');
                try {
                    return $user->hasPermissionTo(DevicePermission::MANAGE->value);
                } catch (PermissionDoesNotExist) {
                    return false;
                }
            })->values();
        } finally {
            $registrar->setPermissionsTeamId($previous);
        }
    }
}
