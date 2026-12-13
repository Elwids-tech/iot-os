<?php

declare(strict_types=1);

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * Profile alarm templates are retired (ADR-058): they were suggestions that nothing
 * evaluated. Published versions keep their copy in the immutable definition.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::dropIfExists('profile_alarm_template_parameters');
        Schema::dropIfExists('profile_alarm_templates');
    }

    public function down(): void
    {
        Schema::create('profile_alarm_templates', function (Blueprint $table): void {
            $table->id();
            $table->uuid('uuid')->unique();
            $table->foreignId('device_profile_id')->constrained()->cascadeOnDelete();
            $table->string('code');
            $table->string('name');
            $table->string('type');
            $table->string('severity');
            $table->jsonb('condition_config');
            $table->boolean('enabled_by_default')->default(true);
            $table->timestampsTz();

            $table->unique(['device_profile_id', 'code']);
        });
        Schema::create('profile_alarm_template_parameters', function (Blueprint $table): void {
            $table->id();
            $table->foreignId('profile_alarm_template_id')->constrained()->cascadeOnDelete();
            $table->foreignId('profile_parameter_id')->constrained()->restrictOnDelete();
            $table->string('role');
            $table->timestampsTz();

            $table->unique(['profile_alarm_template_id', 'profile_parameter_id'], 'profile_alarm_template_parameter_unique');
        });
    }
};
