<?php

declare(strict_types=1);

namespace App\Domain\DeviceAdapters\Services;

use App\Domain\Audit\Services\ActivityLog;
use App\Domain\DeviceAdapters\Models\AdapterConnection;
use App\Domain\DeviceAdapters\Models\DeviceAdapter;
use Carbon\CarbonImmutable;
use Illuminate\Support\Facades\DB;

/**
 * What the tenant runtime reports about a connection while collecting (spec 038 US5,
 * T077): its state, the points each data source reads, the values received, the points
 * the server refuses and a changed server certificate.
 *
 * Every data source reading through a connection reports on its own, about once a
 * minute. The connection keeps each one's counts under `status.sources` and shows their
 * sum, so two data sources on one connection add up instead of replacing each other.
 * Values are counted per minute for the last hour; a report repeated within the same
 * minute replaces the earlier one, so applying an event twice changes nothing.
 */
final class ConnectionStatus
{
    /** A data source silent for this long no longer counts towards the connection. */
    private const SOURCE_STALE_MINUTES = 15;

    private const PROBLEMS = 10;

    /** One `connection_status` event from one data source's runtime. A paused connection stays paused. */
    public function applyStatus(AdapterConnection $connection, string $adapterUuid, array $event, ?CarbonImmutable $now = null): void
    {
        $now ??= CarbonImmutable::now();
        DB::transaction(function () use ($connection, $adapterUuid, $event, $now): void {
            $locked = AdapterConnection::whereKey($connection->id)->lockForUpdate()->firstOrFail();
            if ($locked->state === 'paused') {
                return;
            }
            $previous = $locked->status ?? [];
            $reason = $event['reason'] ?? null;
            $problems = $previous['problems'] ?? [];
            if ($reason && ($locked->state !== $event['state'] || ($previous['reason'] ?? null) !== $reason)) {
                $problems = self::problem($problems, $event['since'], $reason);
            }
            // A certificate that changed stays stopped until a person accepts the new one.
            $held = $locked->state === 'stopped' && ($previous['reason'] ?? null) === 'server_certificate_changed' && $event['state'] !== 'stopped';
            $state = $held ? 'stopped' : $event['state'];

            $sources = $previous['sources'] ?? [];
            $minute = $now->startOfMinute()->toIso8601String();
            $minutes = array_filter($sources[$adapterUuid]['minutes'] ?? [], fn ($at) => $at > $now->subHour()->toIso8601String(), ARRAY_FILTER_USE_KEY);
            $minutes[$minute] = (int) $event['values_last_minute'];
            $sources[$adapterUuid] = [
                'points_read' => (int) $event['points_read'],
                'points_bad' => (int) $event['points_bad'],
                'values_last_minute' => (int) $event['values_last_minute'],
                'minutes' => $minutes,
                'checked_at' => $now->toIso8601String(),
            ];
            $sources = $this->current($locked, $sources, $now);

            $locked->state = $state;
            $locked->status = [
                'since' => $event['since'],
                'reason' => $state === 'stopped' ? ($previous['reason'] ?? $reason) : $reason,
                'message' => $event['message'] ?? null,
                'fix' => $event['fix'] ?? null,
                'security' => $event['security'] ?? null,
                'limits' => $event['limits'] ?? null,
                'clock_difference_ms' => $event['clock_difference_ms'] ?? null,
                ...self::totals($sources, $now),
                'checked_at' => $now->toIso8601String(),
                'problems' => $problems,
                'sources' => $sources,
                // What a person's last test found the write sign-in may do (spec 040): the
                // runtime reads only, so its report says nothing about it and keeps it.
                ...(isset($previous['write']) ? ['write' => $previous['write']] : []),
            ];
            $locked->save();
            $connection->setRawAttributes($locked->getAttributes(), true);
        });
    }

    /** Replaces one data source's refused and polled points, keeping when each was first seen. */
    public function applyRefused(AdapterConnection $connection, string $adapterUuid, array $points, array $polled): void
    {
        DB::transaction(function () use ($connection, $adapterUuid, $points, $polled): void {
            $locked = AdapterConnection::whereKey($connection->id)->lockForUpdate()->firstOrFail();
            $now = now()->toIso8601String();
            $rows = collect($locked->refused_points ?? []);
            $first = $rows->where('adapter_uuid', $adapterUuid)->mapWithKeys(fn ($r) => [$r['source_id'].'|'.$r['key'] => $r['first_seen']]);
            $mine = collect([...array_map(fn ($p) => $p + ['polled' => false], $points), ...array_map(fn ($p) => $p + ['polled' => true], $polled)])
                ->map(fn ($p) => ['adapter_uuid' => $adapterUuid, 'source_id' => $p['source_id'], 'key' => $p['key'], 'reason' => $p['reason'], 'polled' => $p['polled'],
                    'first_seen' => $first[$p['source_id'].'|'.$p['key']] ?? $now, 'last_seen' => $now]);
            $locked->refused_points = $rows->reject(fn ($r) => ($r['adapter_uuid'] ?? null) === $adapterUuid)->concat($mine)->take(2000)->values()->all();
            $locked->save();
            $connection->setRawAttributes($locked->getAttributes(), true);
        });
    }

    /** The server presented another certificate: collecting has stopped until a person accepts it (FR-012). */
    public function applyCertificate(AdapterConnection $connection, array $presented): void
    {
        $recorded = DB::transaction(function () use ($connection, $presented): bool {
            $locked = AdapterConnection::whereKey($connection->id)->lockForUpdate()->firstOrFail();
            if (($locked->pending_server_certificate['fingerprint'] ?? null) === $presented['fingerprint']
                || ($locked->server_certificate['fingerprint'] ?? null) === $presented['fingerprint']) {
                return false;
            }
            $now = now()->toIso8601String();
            $locked->pending_server_certificate = $presented;
            if ($locked->state !== 'paused') {
                $locked->state = 'stopped';
            }
            $locked->status = [...($locked->status ?? []), 'since' => $now, 'reason' => 'server_certificate_changed',
                'problems' => self::problem($locked->status['problems'] ?? [], $now, 'server_certificate_changed')];
            $locked->save();
            $connection->setRawAttributes($locked->getAttributes(), true);

            return true;
        });
        if ($recorded) {
            ActivityLog::record('device.adapter_connection.server_certificate_changed', $connection->organization_id, null, $connection->uuid,
                ['name' => $connection->name, 'fingerprint' => $presented['fingerprint'], 'subject' => $presented['subject'] ?? null]);
        }
    }

    /**
     * One data source's part of its connection: what it reads now and the points the
     * server refuses it, for the data source's overview.
     */
    public function forSource(AdapterConnection $connection, string $adapterUuid, ?CarbonImmutable $now = null): array
    {
        $now ??= CarbonImmutable::now();
        $mine = $connection->status['sources'][$adapterUuid] ?? null;
        $fresh = $mine && $mine['checked_at'] > $now->subMinutes(self::SOURCE_STALE_MINUTES)->toIso8601String();

        return [
            'points_read' => $fresh ? $mine['points_read'] : null,
            'points_bad' => $fresh ? $mine['points_bad'] : null,
            'values_last_hour' => $fresh ? self::hour($mine['minutes'] ?? [], $now) : null,
            'checked_at' => $mine['checked_at'] ?? null,
            'refused_points' => collect($connection->refused_points ?? [])->where('adapter_uuid', $adapterUuid)->values()->all(),
        ];
    }

    /** Adds a problem at the top of the last ten. */
    public static function problem(array $problems, string $at, string $reason): array
    {
        return array_slice(array_merge([['at' => $at, 'reason' => $reason]], $problems), 0, self::PROBLEMS);
    }

    /** The data sources that still read through this connection and reported lately. */
    private function current(AdapterConnection $connection, array $sources, CarbonImmutable $now): array
    {
        $reading = DeviceAdapter::where('adapter_connection_id', $connection->id)->pluck('uuid')->all();
        $since = $now->subMinutes(self::SOURCE_STALE_MINUTES)->toIso8601String();

        return array_filter($sources, fn ($source, $uuid) => in_array($uuid, $reading, true) && $source['checked_at'] > $since, ARRAY_FILTER_USE_BOTH);
    }

    /** @return array{points_read: int, points_bad: int, values_last_minute: int, values_last_hour: int} */
    private static function totals(array $sources, CarbonImmutable $now): array
    {
        $sum = fn (string $key) => array_sum(array_map(fn ($s) => (int) ($s[$key] ?? 0), $sources));

        return [
            'points_read' => $sum('points_read'),
            'points_bad' => $sum('points_bad'),
            'values_last_minute' => $sum('values_last_minute'),
            'values_last_hour' => array_sum(array_map(fn ($s) => self::hour($s['minutes'] ?? [], $now), $sources)),
        ];
    }

    private static function hour(array $minutes, CarbonImmutable $now): int
    {
        $since = $now->subHour()->toIso8601String();

        return array_sum(array_filter($minutes, fn ($at) => $at > $since, ARRAY_FILTER_USE_KEY));
    }
}
