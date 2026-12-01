<?php

declare(strict_types=1);

namespace App\Domain\Agents\Enums;

/**
 * How far a connection may act. `read` and `draft` are for AI agents (ADR-018);
 * `operate` is for a partner application acting for a person (ADR-033) and is never an
 * agent's: an agent client cannot be connected at it, and /mcp refuses a connection at it.
 */
enum AccessLevel: string
{
    case READ = 'read';
    case DRAFT = 'draft';
    case OPERATE = 'operate';

    public function forAgents(): bool
    {
        return $this !== self::OPERATE;
    }

    /** @return list<self> */
    public static function agentLevels(): array
    {
        return array_values(array_filter(self::cases(), fn (self $level): bool => $level->forAgents()));
    }
}
