<?php

declare(strict_types=1);

namespace App\Support\Build\Console;

use App\Support\Build\ApiBuild;
use App\Support\Build\Claim;
use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;

/**
 * Makes the PHP application the owner of this database (spec 041, ADR-057,
 * specs/041-laravel-go-api/contracts/build.md). The Go application has the same command.
 */
final class ClaimBuild extends Command
{
    protected $signature = 'api:claim
        {--status : Print who owns the database and change nothing}
        {--clear : Discard the other application\'s queued work, after listing it}
        {--wait=0 : Seconds to wait for the other application\'s processes to stop}
        {--by= : Who or what is claiming, recorded with the claim}';

    protected $description = 'Make the PHP application the owner of this database';

    public function handle(ApiBuild $build): int
    {
        if ($this->option('status')) {
            return $this->status($build);
        }
        $deadline = time() + max(0, (int) $this->option('wait'));
        do {
            $claim = $build->claim((bool) $this->option('clear'), $this->option('by') ?: null);
        } while ($claim->outcome === Claim::RUNNING && time() < $deadline && sleep(2) === 0);

        foreach ($claim->queued as $queue => $count) {
            $this->line(sprintf('  %s queue: %d job%s', $queue, $count, $count === 1 ? '' : 's'));
        }
        switch ($claim->outcome) {
            case Claim::ALREADY:
                $this->info('already claimed by '.ApiBuild::IMPLEMENTATION);
                break;
            case Claim::CLAIMED:
                if ($claim->queued !== []) {
                    $this->warn('discarded the queued work above');
                }
                $this->info('claimed by '.ApiBuild::IMPLEMENTATION.'; the previous owner was '.$claim->previous);
                break;
            case Claim::RUNNING:
                foreach ($claim->processes as $process) {
                    $this->line(sprintf('  %s, seen %d second%s ago', $process['name'], $age = max(0, time() - $process['seen_at']), $age === 1 ? '' : 's'));
                }
                $this->error($claim->previous.' is still running on this database: stop the processes above, then claim again');
                break;
            case Claim::QUEUED:
                $this->error($claim->previous.' has unfinished queued work: let it finish, or discard it with --clear');
                break;
        }

        return $claim->succeeded() ? self::SUCCESS : self::FAILURE;
    }

    private function status(ApiBuild $build): int
    {
        $row = DB::table('api_build')->where('id', 1)->first();
        $this->line('owner: '.$build->owner());
        $this->line('claimed at: '.($row->claimed_at ?? 'never'));
        $this->line('claimed by: '.($row->claimed_by ?? '-'));
        $this->line('previous: '.($row->previous ?? '-'));
        $this->line('this application: '.ApiBuild::IMPLEMENTATION);
        foreach ($build->otherProcesses() as $process) {
            $this->line(sprintf('running: %s, seen %d seconds ago', $process['name'], max(0, time() - $process['seen_at'])));
        }
        foreach ($build->otherQueuedWork() as $queue => $count) {
            $this->line(sprintf('queued: %s, %d', $queue, $count));
        }

        return self::SUCCESS;
    }
}
