<?php

declare(strict_types=1);

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * Which application owns this database (spec 041, ADR-057). A stack runs the PHP API or
 * the Go API, never both: `api_build` holds one row naming the owner, written only by
 * `api:claim`, and every API, worker and scheduler process of either kind reads it and
 * refuses to run on a database it does not own.
 *
 * The empty schema `api_go` is where a Go build keeps its own sessions, queue, cache and
 * migration records, so it never creates anything in `public`.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::create('api_build', function (Blueprint $table): void {
            $table->smallInteger('id')->primary()->comment('Always 1: the table holds one row');
            $table->string('implementation', 16)->comment('php or go: the application that owns this database');
            $table->timestampTz('claimed_at');
            $table->string('claimed_by')->nullable()->comment('Who or what ran api:claim');
            $table->string('previous', 16)->nullable()->comment('The owner before this claim');
        });
        DB::table('api_build')->insert(['id' => 1, 'implementation' => 'php', 'claimed_at' => now()]);

        if (DB::getDriverName() === 'pgsql') {
            DB::statement('ALTER TABLE api_build ADD CONSTRAINT api_build_one_row CHECK (id = 1)');
            DB::statement("ALTER TABLE api_build ADD CONSTRAINT api_build_implementation CHECK (implementation IN ('php', 'go'))");
            // A release creates it as the superuser before the migrations: its application
            // role has no CREATE on the database, and PostgreSQL checks that right even for
            // IF NOT EXISTS on a schema that is already there.
            if (DB::selectOne("SELECT 1 FROM pg_namespace WHERE nspname = 'api_go'") === null) {
                DB::statement('CREATE SCHEMA api_go');
            }
        }
    }

    public function down(): void
    {
        Schema::dropIfExists('api_build');
        if (DB::getDriverName() === 'pgsql') {
            // Not CASCADE: a schema a Go build has used is not dropped from under it.
            DB::statement('DROP SCHEMA IF EXISTS api_go');
        }
    }
};
