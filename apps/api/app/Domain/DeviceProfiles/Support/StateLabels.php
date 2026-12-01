<?php

declare(strict_types=1);

namespace App\Domain\DeviceProfiles\Support;

/**
 * A parameter's state labels (display_config.states): what a person reads for a value,
 * such as Auto for a building's mode 0. The value stays what is stored and sent.
 */
final class StateLabels
{
    /** The label for a value, or null when the parameter has none for it. */
    public static function for(?array $display, mixed $value): ?string
    {
        if ($value === null) {
            return null;
        }
        foreach ($display['states'] ?? [] as $state) {
            if (! is_array($state) || ! is_string($state['label'] ?? null) || trim($state['label']) === '') {
                continue;
            }
            $known = $state['value'] ?? null;
            // A number read back may arrive as 1.0 or "1"; a label is for the value, not its spelling.
            $same = is_bool($known) || is_bool($value)
                ? $known === $value
                : (is_numeric($known) && is_numeric($value) ? (float) $known === (float) $value : $known === $value);
            if ($same) {
                return $state['label'];
            }
        }

        return null;
    }

    /**
     * The labels a numbered command's states start from: the server's name for each
     * state that may be sent, keeping a label (and tone) a person already gave.
     *
     * @param  list<int>  $values  the states that may be sent
     * @param  list<string|null>|null  $names  the server's names, by state number
     * @param  list<array<string, mixed>>  $existing  the parameter's current labels
     * @return list<array{value: int, label: string, tone?: string}>
     */
    public static function fromServer(array $values, ?array $names, array $existing): array
    {
        $kept = [];
        foreach ($existing as $state) {
            if (is_array($state) && is_int($state['value'] ?? null) && is_string($state['label'] ?? null) && trim($state['label']) !== '') {
                $kept[$state['value']] = $state;
            }
        }
        $out = [];
        foreach ($values as $value) {
            $name = $names[$value] ?? null;
            if (isset($kept[$value])) {
                $out[] = $kept[$value];
            } elseif (is_string($name) && trim($name) !== '') {
                $out[] = ['value' => $value, 'label' => mb_substr(trim($name), 0, 64)];
            }
        }

        return $out;
    }
}
