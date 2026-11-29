<?php

declare(strict_types=1);

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * A command keeps why a building's server or its adapter refused it, as a short code
 * beside the words, and what the parameter read before it, where that was known
 * (spec 040 FR-013, FR-016).
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('device_commands', function (Blueprint $t): void {
            $t->string('reason', 32)->nullable()->after('diagnostic');
            $t->json('previous_value')->nullable()->after('value');
        });
    }

    public function down(): void
    {
        Schema::table('device_commands', function (Blueprint $t): void {
            $t->dropColumn(['reason', 'previous_value']);
        });
    }
};
