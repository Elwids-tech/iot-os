<?php

declare(strict_types=1);

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * Certificates about to expire on an OPC UA connection (spec 038 US5, T079): the
 * server's and the platform's, each with when people were told, so they are told once.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('adapter_connections', function (Blueprint $t): void {
            $t->json('certificate_notices')->nullable()->after('refused_points');
        });
    }

    public function down(): void
    {
        Schema::table('adapter_connections', function (Blueprint $t): void {
            $t->dropColumn('certificate_notices');
        });
    }
};
