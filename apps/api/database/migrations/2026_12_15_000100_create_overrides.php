<?php

declare(strict_types=1);

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * What the platform has taken out of automatic, by whom and until when (spec 040
 * FR-018 to FR-021). A row is one override of one point of one device: opened when a
 * command to an override point is observed off its automatic value, closed when the
 * point is back on it. A command remembers how long its override was asked to last, and
 * whether the platform sent it to release one. An organization keeps the duration it
 * offers first.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::create('overrides', function (Blueprint $t): void {
            $t->id();
            $t->uuid()->unique();
            $t->foreignId('organization_id')->constrained()->cascadeOnDelete();
            $t->foreignId('device_id')->constrained()->cascadeOnDelete();
            $t->uuid('parameter_uuid');
            $t->string('parameter_key', 120);
            // The command that made it, and who sent that command.
            $t->foreignId('device_command_id')->nullable()->constrained('device_commands')->nullOnDelete();
            $t->unsignedBigInteger('made_by')->nullable();
            $t->json('value');
            $t->json('automatic');
            $t->timestampTz('started_at');
            // Null: until somebody releases it.
            $t->timestampTz('release_at')->nullable();
            // The platform's own release at the end of the duration: sent once.
            $t->foreignId('release_command_id')->nullable()->constrained('device_commands')->nullOnDelete();
            $t->timestampTz('release_failed_at')->nullable();
            $t->string('release_failure', 500)->nullable();
            $t->timestampTz('released_at')->nullable();
            // How it ended: a person's command, the platform at the end of the duration, or at the building.
            $t->string('ended', 16)->nullable();
            $t->unsignedBigInteger('released_by')->nullable();
            $t->timestampsTz();
            $t->index(['organization_id', 'released_at']);
            $t->index(['released_at', 'release_at']);
        });
        if (DB::getDriverName() === 'pgsql') {
            // One open override a point.
            DB::statement('CREATE UNIQUE INDEX overrides_open_unique ON overrides (device_id, parameter_uuid) WHERE released_at IS NULL');
        }

        Schema::table('device_commands', function (Blueprint $t): void {
            // How long the override this command makes is to last: one of the offered
            // durations, or a time of its own. Null for a command that overrides nothing.
            $t->string('override_duration', 24)->nullable()->after('previous_value');
            $t->timestampTz('override_release_at')->nullable()->after('override_duration');
            // Null for a command a person or an automation sent; "override_release" for
            // the platform's release of an override whose duration ended.
            $t->string('origin', 24)->nullable()->after('override_release_at');
        });

        Schema::table('organizations', function (Blueprint $t): void {
            $t->string('override_default_duration', 24)->default('four_hours');
        });
    }

    public function down(): void
    {
        Schema::table('organizations', function (Blueprint $t): void {
            $t->dropColumn('override_default_duration');
        });
        Schema::table('device_commands', function (Blueprint $t): void {
            $t->dropColumn(['override_duration', 'override_release_at', 'origin']);
        });
        // An unreleased-override alert names nothing the older schema lacks, but the older
        // code does not know its kind.
        DB::table('automation_alert_devices')->whereIn('automation_alert_id', DB::table('automation_alerts')->where('kind', 'override_unreleased')->select('id'))->delete();
        DB::table('automation_alerts')->where('kind', 'override_unreleased')->delete();
        Schema::dropIfExists('overrides');
    }
};
