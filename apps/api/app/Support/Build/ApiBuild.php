<?php

declare(strict_types=1);

namespace App\Support\Build;

use App\Support\Contract\ContractFiles;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * Which application owns the database, and this application's side of the claim
 * (spec 041, ADR-057, specs/041-laravel-go-api/contracts/build.md).
 *
 * `api_build` holds one row. Only `api:claim` writes it. Every API, worker and scheduler
 * process reads it through {@see BuildGuard} and stops when the owner is the other
 * application. A database that has no `api_build` table yet (one the migrations have not
 * reached) belongs to the PHP application.
 */
final class ApiBuild
{
    public const IMPLEMENTATION = 'php';

    public const OTHER = 'go';

    /** A heartbeat newer than this many seconds means the process is still running. */
    public const FRESH_SECONDS = 30;

    /** Rows in `operation_heartbeats` written for the claim: build:<implementation>:<role>@<host>. */
    public const HEARTBEAT_PREFIX = 'build:';

    /** The Go application's housekeeping schema; its tables exist only once a Go build has run. */
    public const OTHER_SCHEMA = 'api_go';

    public function owner(): string
    {
        try {
            // In a transaction of its own, so a missing table does not abort the caller's.
            return (string) (DB::transaction(static fn () => DB::table('api_build')->where('id', 1)->value('implementation')) ?? self::IMPLEMENTATION);
        } catch (\Throwable $e) {
            if (! Schema::hasTable('api_build')) {
                return self::IMPLEMENTATION;
            }
            throw $e;
        }
    }

    public function owns(): bool
    {
        return $this->owner() === self::IMPLEMENTATION;
    }

    /** The line a process logs before it stops (contracts/build.md, Process guard). */
    public static function refusal(string $owner): string
    {
        return "this database is claimed by {$owner}; run api:claim to change it";
    }

    public function beat(string $role): void
    {
        DB::table('operation_heartbeats')->updateOrInsert(
            ['name' => self::HEARTBEAT_PREFIX.self::IMPLEMENTATION.':'.$role.'@'.gethostname()],
            ['seen_at' => time()],
        );
    }

    /**
     * Forget processes of either application not seen for a day. A container's host name
     * changes each time it is recreated, so its old rows would otherwise stay for good.
     */
    public function forgetStaleProcesses(): void
    {
        DB::table('operation_heartbeats')->where('name', 'like', self::HEARTBEAT_PREFIX.'%')
            ->where('seen_at', '<', time() - 86400)->delete();
    }

    /**
     * The other application's processes seen in the last {@see FRESH_SECONDS} seconds.
     *
     * @return list<array{name: string, seen_at: int}>
     */
    public function otherProcesses(): array
    {
        return DB::table('operation_heartbeats')
            ->where('name', 'like', self::HEARTBEAT_PREFIX.self::OTHER.':%')
            ->where('seen_at', '>=', time() - self::FRESH_SECONDS)
            ->orderBy('name')->get()
            ->map(static fn (object $row): array => [
                'name' => substr((string) $row->name, strlen(self::HEARTBEAT_PREFIX)),
                'seen_at' => (int) $row->seen_at,
            ])->all();
    }

    /**
     * The other application's unfinished queued work, per queue.
     *
     * @return array<string, int>
     */
    public function otherQueuedWork(): array
    {
        if (! $this->otherTableExists('jobs')) {
            return [];
        }

        return DB::table(self::OTHER_SCHEMA.'.jobs')->selectRaw('queue, COUNT(*) AS waiting')
            ->groupBy('queue')->orderBy('queue')->pluck('waiting', 'queue')
            ->map(static fn (mixed $count): int => (int) $count)->all();
    }

    /**
     * Make this application the owner, in one transaction with the checks.
     *
     * Refused while the other application has a process with a fresh heartbeat or
     * unfinished queued work; `$clear` discards that work instead. A successful change
     * of owner deletes the other application's sessions, so everyone signs in again
     * (FR-017).
     */
    public function claim(bool $clear = false, ?string $by = null): Claim
    {
        return DB::transaction(function () use ($clear, $by): Claim {
            $row = DB::table('api_build')->where('id', 1)->lockForUpdate()->first();
            $previous = (string) ($row->implementation ?? self::IMPLEMENTATION);
            if ($row !== null && $previous === self::IMPLEMENTATION) {
                return new Claim(Claim::ALREADY, $previous);
            }
            $processes = $this->otherProcesses();
            if ($processes !== []) {
                return new Claim(Claim::RUNNING, $previous, processes: $processes);
            }
            $queued = $this->otherQueuedWork();
            if ($queued !== [] && ! $clear) {
                return new Claim(Claim::QUEUED, $previous, queued: $queued);
            }
            if ($queued !== []) {
                DB::table(self::OTHER_SCHEMA.'.jobs')->delete();
            }
            if ($this->otherTableExists('sessions')) {
                DB::table(self::OTHER_SCHEMA.'.sessions')->delete();
            }
            DB::table('api_build')->updateOrInsert(['id' => 1], [
                'implementation' => self::IMPLEMENTATION,
                'claimed_at' => now(),
                'claimed_by' => $by,
                'previous' => $previous,
            ]);

            return new Claim(Claim::CLAIMED, $previous, queued: $queued);
        });
    }

    /**
     * What `GET /health/build` answers (contract `api.build.v1`).
     *
     * @return array{implementation: string, owner: string, schema: string, contract: string, operations: array{open: int, total: int}}
     */
    public function information(): array
    {
        [$hash, $total] = $this->contract();

        return [
            'implementation' => self::IMPLEMENTATION,
            'owner' => $this->owner(),
            'schema' => $this->schema(),
            'contract' => $hash,
            // The PHP application serves every operation of the contract it generates.
            'operations' => ['open' => $total, 'total' => $total],
        ];
    }

    /** The newest migration this application was built with. */
    public function schema(): string
    {
        $names = array_map(static fn (string $file): string => basename($file, '.php'), glob(database_path('migrations/*.php')) ?: []);
        sort($names);

        return (string) end($names);
    }

    /**
     * The hash of the public contract this application was built with, and how many
     * operations it describes.
     *
     * @return array{0: string, 1: int}
     */
    private function contract(): array
    {
        $bytes = @file_get_contents(ContractFiles::document());
        if ($bytes === false) {
            return ['sha256:'.str_repeat('0', 64), 0];
        }
        $operations = 0;
        foreach ((array) (json_decode($bytes, true)['paths'] ?? []) as $item) {
            $operations += count(array_intersect(array_keys((array) $item), ['get', 'put', 'post', 'delete', 'patch', 'head', 'options', 'trace']));
        }

        return ['sha256:'.hash('sha256', $bytes), $operations];
    }

    private function otherTableExists(string $table): bool
    {
        return DB::getDriverName() === 'pgsql'
            && DB::selectOne('SELECT to_regclass(?) AS found', [self::OTHER_SCHEMA.'.'.$table])->found !== null;
    }
}
