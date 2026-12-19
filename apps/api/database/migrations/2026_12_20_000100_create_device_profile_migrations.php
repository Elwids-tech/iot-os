<?php

declare(strict_types=1);

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * Profile migrations (spec 042, research R1 of spec 043's plan): one confirmed request
 * that moves a profile's active devices on older revisions to a newer one, each by an
 * ordinary activation, with one item per device. Served by the Go build only (ADR-060);
 * no PHP model.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::create('device_profile_migrations', function (Blueprint $table): void {
            $table->id();
            $table->uuid('uuid')->unique();
            $table->foreignId('organization_id')->constrained()->cascadeOnDelete();
            $table->foreignId('device_profile_id')->constrained()->cascadeOnDelete();
            $table->foreignId('device_profile_artifact_id')->constrained()->restrictOnDelete();
            // migration, or correction (spec 043; its record is added with that table).
            $table->string('kind', 16)->default('migration');
            $table->unsignedBigInteger('parameter_unit_correction_id')->nullable();
            $table->unsignedInteger('target_revision');
            $table->jsonb('from_revisions');
            $table->char('request_hash', 64);
            $table->string('status', 16)->default('queued');
            // An integer user id (ADR-013): the person who confirmed it.
            $table->unsignedBigInteger('created_by');
            $table->timestampTz('started_at')->nullable();
            $table->timestampTz('finished_at')->nullable();
            $table->timestampsTz();
            $table->index(['organization_id', 'created_at']);
        });
        // One run at a time per profile.
        DB::statement("create unique index device_profile_migrations_one_open on device_profile_migrations (device_profile_id) where status in ('queued', 'running')");

        Schema::create('device_profile_migration_items', function (Blueprint $table): void {
            $table->id();
            $table->foreignId('device_profile_migration_id')->constrained()->cascadeOnDelete();
            $table->foreignId('device_id')->constrained()->cascadeOnDelete();
            $table->uuid('from_configuration_uuid');
            $table->uuid('to_configuration_uuid')->nullable();
            $table->uuid('operation_uuid')->nullable()->index();
            $table->string('status', 16)->default('pending');
            $table->string('reason', 500)->nullable();
            $table->unsignedSmallInteger('attempts')->default(0);
            $table->timestampsTz();
            $table->unique(['device_profile_migration_id', 'device_id'], 'profile_migration_item_device_unique');
        });
        if (DB::getDriverName() === 'pgsql') {
            DB::statement("alter table device_profile_migrations add constraint device_profile_migrations_kind_check check (kind in ('migration', 'correction'))");
            DB::statement("alter table device_profile_migrations add constraint device_profile_migrations_status_check
                check (status in ('queued', 'running', 'succeeded', 'partial_failure', 'failed'))");
            DB::statement("alter table device_profile_migration_items add constraint device_profile_migration_items_status_check
                check (status in ('pending', 'requested', 'applied', 'failed', 'skipped'))");
        }
    }

    public function down(): void
    {
        Schema::dropIfExists('device_profile_migration_items');
        Schema::dropIfExists('device_profile_migrations');
    }
};
