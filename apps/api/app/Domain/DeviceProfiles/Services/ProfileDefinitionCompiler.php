<?php

declare(strict_types=1);

namespace App\Domain\DeviceProfiles\Services;

use App\Domain\DeviceProfiles\Data\CompiledProfileDefinition;
use App\Domain\DeviceProfiles\Models\DeviceProfile;
use App\Domain\DeviceProfiles\Models\ProfileParameter;
use App\Domain\DeviceProfiles\Support\CanonicalJson;

final class ProfileDefinitionCompiler
{
    public function __construct(private readonly CanonicalJson $canonicalJson) {}

    public function compile(DeviceProfile $profile, ?int $revision = null): CompiledProfileDefinition
    {
        $profile->loadMissing([
            'parameters',
            'calculations.target',
            'calculations.inputs.parameter',
        ]);

        $parameters = $profile->parameters
            ->sortBy(fn (ProfileParameter $parameter): string => sprintf('%010d:%s', $parameter->sort_order, $parameter->key))
            ->values()
            ->map(fn (ProfileParameter $parameter): array => [
                'accepts_command' => $parameter->accepts_command,
                'counter' => $parameter->counter_config,
                'ingress_conversion' => $parameter->ingress_conversion,
                'data_type' => $parameter->data_type->value,
                'display' => $parameter->display_config,
                'format' => $parameter->format,
                'key' => $parameter->key,
                'kind' => $parameter->kind->value,
                'label' => $parameter->label,
                'reporting' => $parameter->reporting_config,
                'reports_state' => $parameter->reports_state,
                'unit' => $parameter->unit,
                'uuid' => $parameter->uuid,
                'validation' => $parameter->validation_logic,
            ])->all();

        $calculations = $profile->calculations
            ->sortBy(fn ($calculation): string => $calculation->target?->key ?? $calculation->uuid)
            ->values()
            ->map(fn ($calculation): array => [
                'engine' => $calculation->engine,
                'expression' => $calculation->expression,
                'failure_policy' => $calculation->failure_policy,
                'inputs' => $calculation->inputs
                    ->sortBy('alias')
                    ->map(fn ($input): array => [
                        'alias' => $input->alias,
                        'parameter_uuid' => $input->parameter->uuid,
                    ])->values()->all(),
                'target_parameter_uuid' => $calculation->target->uuid,
                'trigger' => $calculation->trigger,
            ])->all();

        $definition = [
            // Alarm templates are retired (ADR-058); the key stays so definitions keep one shape.
            'alarm_templates' => [],
            'calculations' => $calculations,
            'profile' => [
                'category' => $profile->category,
                'code' => $profile->code,
                'name' => $profile->name,
                'revision' => $revision ?? $profile->revision,
                'uuid' => $profile->uuid,
            ],
            'parameters' => $parameters,
            'schema_version' => 'device-profile.v2',
        ];
        foreach ($definition as $section => $value) {
            $definition[$section] = $this->canonicalJson->normalize($value);
        }
        $canonicalJson = $this->canonicalJson->encode($definition);

        return new CompiledProfileDefinition($definition, $canonicalJson, hash('sha256', $canonicalJson));
    }
}
