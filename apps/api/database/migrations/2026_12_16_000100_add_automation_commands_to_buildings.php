<?php

declare(strict_types=1);

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * Automations that command a building (spec 040 FR-032 to FR-035). A command remembers
 * the automation that sent it, and so does the override it makes, which is listed with
 * the automation and its approver. A running deployment keeps why its commands stopped
 * being sent, until one is sent again.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('device_commands', function (Blueprint $t): void {
            $t->foreignId('automation_workflow_id')->nullable()->after('origin')->constrained('automation_workflows')->nullOnDelete();
        });
        Schema::table('overrides', function (Blueprint $t): void {
            $t->foreignId('automation_workflow_id')->nullable()->after('made_by')->constrained('automation_workflows')->nullOnDelete();
        });
        Schema::table('automation_deployments', function (Blueprint $t): void {
            // {reason, message, at}: writing is off, or the approver lost the permission.
            $t->json('commands_held')->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('automation_deployments', function (Blueprint $t): void {
            $t->dropColumn('commands_held');
        });
        Schema::table('overrides', function (Blueprint $t): void {
            $t->dropConstrainedForeignId('automation_workflow_id');
        });
        Schema::table('device_commands', function (Blueprint $t): void {
            $t->dropConstrainedForeignId('automation_workflow_id');
        });
    }
};
