<?php

declare(strict_types=1);

namespace App\Support\Build;

/** The outcome of one `api:claim` (specs/041-laravel-go-api/contracts/build.md). */
final readonly class Claim
{
    public const CLAIMED = 'claimed';

    public const ALREADY = 'already';

    public const RUNNING = 'running';

    public const QUEUED = 'queued';

    /**
     * @param  list<array{name: string, seen_at: int}>  $processes  the other application's processes still running
     * @param  array<string, int>  $queued  the other application's queued work per queue: what blocked the claim, or what `--clear` discarded
     */
    public function __construct(
        public string $outcome,
        public string $previous,
        public array $processes = [],
        public array $queued = [],
    ) {}

    public function succeeded(): bool
    {
        return $this->outcome === self::CLAIMED || $this->outcome === self::ALREADY;
    }
}
