<?php

declare(strict_types=1);

namespace App\Support\Build;

use Illuminate\Support\Facades\Log;

/**
 * Stops a process of this application on a database the other application owns
 * (spec 041, FR-005, SC-010).
 *
 * - Long-running commands are checked when they start and on each loop.
 * - The scheduler is checked on each tick: `schedule:work` starts `schedule:run` every
 *   minute, and both are guarded commands.
 * - The API is checked when its server starts and on each health probe, which fails
 *   while the database is not its own.
 *
 * Each check also records that the process is running, which is what the other
 * application's `api:claim` looks for before it takes the database.
 */
final class BuildGuard
{
    /** Commands that serve requests or do background work; anything else may run on any database. */
    public const COMMANDS = [
        'serve', 'octane:start', 'queue:work', 'queue:listen', 'schedule:work', 'schedule:run',
        'automation:work', 'integrations:webhooks-work',
    ];

    /** Seconds between two reads of the claim in one process. */
    private const INTERVAL = 5;

    private static int $checkedAt = 0;

    private static ?string $role = null;

    /** @var (\Closure(string): void)|null replaces stopping the process, for tests */
    private static ?\Closure $stop = null;

    /** A guarded command is starting. */
    public static function starting(?string $command): void
    {
        if (in_array($command, self::COMMANDS, true)) {
            self::$role = $command === 'serve' || $command === 'octane:start' ? 'api' : $command;
            self::check(force: true);
        }
    }

    /** One loop of a worker. Reads the claim at most every few seconds. */
    public static function tick(): void
    {
        self::check(force: false);
    }

    /**
     * A health probe of the API: the owner when it is not this application, else null.
     */
    public static function probe(): ?string
    {
        try {
            $build = app(ApiBuild::class);
            $owner = $build->owner();
            if ($owner !== ApiBuild::IMPLEMENTATION) {
                return $owner;
            }
            $build->beat('api');
        } catch (\Throwable) {
            // A database that cannot be read cannot be harmed; the probe says what it said before.
        }

        return null;
    }

    /** @param (\Closure(string): void)|null $stop */
    public static function stopUsing(?\Closure $stop): void
    {
        self::$stop = $stop;
        self::$checkedAt = 0;
        self::$role = null;
    }

    private static function check(bool $force): void
    {
        if (! $force && time() - self::$checkedAt < self::INTERVAL) {
            return;
        }
        try {
            $build = app(ApiBuild::class);
            $owner = $build->owner();
            if ($owner === ApiBuild::IMPLEMENTATION) {
                $build->beat(self::$role ?? 'worker');
                if ($force) {
                    $build->forgetStaleProcesses();
                }
            }
        } catch (\Throwable) {
            // The claim cannot be read (the database is away): nothing can be written
            // either, so the process carries on and the next loop checks again.
            return;
        }
        self::$checkedAt = time();
        if ($owner === ApiBuild::IMPLEMENTATION) {
            return;
        }
        $line = ApiBuild::refusal($owner);
        if (self::$stop !== null) {
            (self::$stop)($line);

            return;
        }
        Log::error($line);
        fwrite(STDERR, $line.PHP_EOL);
        exit(1);
    }
}
