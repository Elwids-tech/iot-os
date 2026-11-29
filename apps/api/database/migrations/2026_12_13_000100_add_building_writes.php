<?php

declare(strict_types=1);

use App\Domain\Devices\Permissions\DevicePermission;
use App\Domain\Devices\Services\ControlPermissionBackfill;
use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;
use Spatie\Permission\PermissionRegistrar;

/**
 * Writing to a building's server (spec 040, ADR-056). A connection gets a write sign-in
 * of its own, encrypted as its read sign-in is, and a switch; an organization gets a
 * switch platform staff set. Everything is off: a connection that could read yesterday
 * cannot write today because the platform was upgraded. The two new permissions go to
 * Organization Admin and to no other role.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('adapter_connections', function (Blueprint $t): void {
            $t->boolean('write_enabled')->default(false)->after('identity');
            $t->string('write_identity', 16)->nullable()->after('write_enabled');
            $t->text('write_secrets')->nullable()->after('write_identity');
        });
        Schema::table('organizations', function (Blueprint $t): void {
            $t->boolean('building_writes_enabled')->default(false);
        });
        app(ControlPermissionBackfill::class)->run();
    }

    public function down(): void
    {
        DB::table('permissions')->whereIn('name', [DevicePermission::WRITE_ACCESS->value, DevicePermission::RELEASE_OVERRIDE->value])->delete();
        DB::table('permissions')->where('name', DevicePermission::COMMAND->value)->update(['group' => DevicePermission::getPermissionGroup()]);
        app(PermissionRegistrar::class)->forgetCachedPermissions();
        Schema::table('organizations', function (Blueprint $t): void {
            $t->dropColumn('building_writes_enabled');
        });
        Schema::table('adapter_connections', function (Blueprint $t): void {
            $t->dropColumn(['write_enabled', 'write_identity', 'write_secrets']);
        });
    }
};
