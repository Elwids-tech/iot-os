<?php

declare(strict_types=1);

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * Applications acting for a person (spec 040 PR 5, ADR-033). An integration application
 * may have a Passport client people connect at level `operate`; the connection names the
 * application. Commands remember the application they came through. Organizations start
 * with partner connections switched off.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('organizations', function (Blueprint $table): void {
            $table->boolean('partner_connections_enabled')->default(false);
            $table->timestamp('partner_connections_changed_at')->nullable();
        });
        Schema::table('integration_applications', function (Blueprint $table): void {
            $table->foreignUuid('oauth_client_id')->nullable()->unique()->constrained('oauth_clients')->nullOnDelete();
        });
        Schema::table('agent_connections', function (Blueprint $table): void {
            $table->foreignId('integration_application_id')->nullable()->constrained()->cascadeOnDelete();
        });
        if (DB::getDriverName() === 'pgsql') {
            // `operate` is a partner application's, and only a partner connection names an application.
            DB::statement('ALTER TABLE agent_connections DROP CONSTRAINT agent_connections_access_level');
            DB::statement("ALTER TABLE agent_connections ADD CONSTRAINT agent_connections_access_level CHECK ((access_level IN ('read', 'draft') AND integration_application_id IS NULL) OR (access_level = 'operate' AND integration_application_id IS NOT NULL))");
            DB::statement('ALTER TABLE agent_connections DROP CONSTRAINT agent_connections_revoked_reason');
            DB::statement("ALTER TABLE agent_connections ADD CONSTRAINT agent_connections_revoked_reason CHECK (revoked_reason IS NULL OR revoked_reason IN ('person', 'administrator', 'membership_removed', 'password_reset', 'refresh_reuse', 'replaced', 'application_changed'))");
        }
        Schema::table('device_commands', function (Blueprint $table): void {
            $table->foreignId('integration_application_id')->nullable()->constrained()->nullOnDelete();
        });
    }

    public function down(): void
    {
        if (DB::getDriverName() === 'pgsql') {
            DB::statement("DELETE FROM agent_connections WHERE access_level = 'operate'");
            DB::statement('ALTER TABLE agent_connections DROP CONSTRAINT agent_connections_access_level');
            DB::statement("ALTER TABLE agent_connections ADD CONSTRAINT agent_connections_access_level CHECK (access_level IN ('read', 'draft'))");
            DB::statement("UPDATE agent_connections SET revoked_reason = 'replaced' WHERE revoked_reason = 'application_changed'");
            DB::statement('ALTER TABLE agent_connections DROP CONSTRAINT agent_connections_revoked_reason');
            DB::statement("ALTER TABLE agent_connections ADD CONSTRAINT agent_connections_revoked_reason CHECK (revoked_reason IS NULL OR revoked_reason IN ('person', 'administrator', 'membership_removed', 'password_reset', 'refresh_reuse', 'replaced'))");
        }
        Schema::table('device_commands', fn (Blueprint $table) => $table->dropConstrainedForeignId('integration_application_id'));
        Schema::table('agent_connections', fn (Blueprint $table) => $table->dropConstrainedForeignId('integration_application_id'));
        Schema::table('integration_applications', fn (Blueprint $table) => $table->dropConstrainedForeignId('oauth_client_id'));
        Schema::table('organizations', fn (Blueprint $table) => $table->dropColumn(['partner_connections_enabled', 'partner_connections_changed_at']));
    }
};
