<?php

declare(strict_types=1);

namespace Tests\Feature\Console;

use Cron\CronExpression;
use Illuminate\Console\Scheduling\Event;
use Illuminate\Console\Scheduling\Schedule;
use Tests\TestCase;

/**
 * A run the kernel kills (out of memory) or a restart cuts short never releases its
 * overlap lock; the lock only lapses. Laravel's default is a day, which on the pilot
 * stopped the custom domain check for 24 hours at a time, so every lock must lapse
 * well before the task's next run.
 */
final class ScheduleLocksTest extends TestCase
{
    public function test_every_overlap_lock_lapses_before_its_next_run(): void
    {
        $locked = collect(app(Schedule::class)->events())->filter(fn (Event $event) => $event->withoutOverlapping);

        $this->assertNotEmpty($locked);
        $locked->each(function (Event $event): void {
            $cron = new CronExpression($event->expression);
            $next = $cron->getNextRunDate('2026-01-05 12:00:00');
            $interval = ($cron->getNextRunDate($next)->getTimestamp() - $next->getTimestamp()) / 60;
            // Minute tasks may hold their lock for a few runs; the rest must be free halfway to
            // the next, since a daily lock that lapses exactly a day later races that run.
            $allowed = $interval <= 10 ? 10 : $interval / 2;

            $this->assertLessThanOrEqual($allowed, $event->expiresAt, "{$event->command} keeps its lock for {$event->expiresAt} minutes, every {$interval} minutes");
        });
    }
}
