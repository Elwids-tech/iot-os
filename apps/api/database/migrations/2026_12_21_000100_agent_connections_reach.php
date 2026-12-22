<?php

declare(strict_types=1);

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * Agent connections across organizations (spec 044, ADR-063). A connection has a reach:
 * one organization (as before), the person's organizations, or every organization for a
 * super administrator. Only `organization` reach names an organization. An organization's
 * administrator stops a wider connection there with a stop. Activity may name no
 * organization. The Go build serves these; PHP keeps no model for them (ADR-060).
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('agent_connections', function (Blueprint $table): void {
            $table->string('reach', 12)->default('organization');
            $table->foreignId('organization_id')->nullable()->change();
        });
        Schema::table('agent_activity', function (Blueprint $table): void {
            $table->foreignId('organization_id')->nullable()->change();
        });
        Schema::create('agent_connection_stops', function (Blueprint $table): void {
            $table->id();
            $table->foreignId('agent_connection_id')->constrained()->cascadeOnDelete();
            $table->foreignId('organization_id')->constrained()->cascadeOnDelete();
            $table->foreignId('stopped_by_user_id')->nullable()->constrained('users')->nullOnDelete();
            $table->timestamp('created_at');
            $table->unique(['agent_connection_id', 'organization_id']);
        });
        if (DB::getDriverName() === 'pgsql') {
            DB::statement("ALTER TABLE agent_connections ADD CONSTRAINT agent_connections_reach CHECK (reach IN ('organization', 'member', 'platform') AND (reach = 'organization') = (organization_id IS NOT NULL))");
            DB::statement('ALTER TABLE agent_connections DROP CONSTRAINT agent_connections_access_level');
            DB::statement("ALTER TABLE agent_connections ADD CONSTRAINT agent_connections_access_level CHECK ((access_level IN ('read', 'draft') AND integration_application_id IS NULL) OR (access_level = 'operate' AND integration_application_id IS NOT NULL AND reach = 'organization'))");
            DB::statement("CREATE INDEX agent_connections_wide ON agent_connections (user_id) WHERE revoked_at IS NULL AND reach <> 'organization'");
        }
    }

    public function down(): void
    {
        DB::table('agent_connections')->where('reach', '<>', 'organization')->delete();
        DB::table('agent_activity')->whereNull('organization_id')->delete();
        if (DB::getDriverName() === 'pgsql') {
            DB::statement('DROP INDEX IF EXISTS agent_connections_wide');
            DB::statement('ALTER TABLE agent_connections DROP CONSTRAINT agent_connections_reach');
            DB::statement('ALTER TABLE agent_connections DROP CONSTRAINT agent_connections_access_level');
            DB::statement("ALTER TABLE agent_connections ADD CONSTRAINT agent_connections_access_level CHECK ((access_level IN ('read', 'draft') AND integration_application_id IS NULL) OR (access_level = 'operate' AND integration_application_id IS NOT NULL))");
        }
        Schema::dropIfExists('agent_connection_stops');
        Schema::table('agent_activity', function (Blueprint $table): void {
            $table->foreignId('organization_id')->nullable(false)->change();
        });
        Schema::table('agent_connections', function (Blueprint $table): void {
            $table->foreignId('organization_id')->nullable(false)->change();
            $table->dropColumn('reach');
        });
    }
};
