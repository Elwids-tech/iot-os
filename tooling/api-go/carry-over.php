<?php

declare(strict_types=1);

/*
 * The PHP application's side of the carried-over data check (spec 041, T085, SC-008),
 * for the Go application's tests: it writes each carried-over value as the PHP
 * application stores it, and reads values the Go application stored as the PHP
 * application reads them, through its own models, casts and packages.
 *
 * It reads a JSON list of operations on standard input and writes a JSON list of their
 * results, in the same order:
 *
 *   {"op": "write"}                                   every value as PHP writes it
 *   {"op": "password", "plain": "...", "hash": "..."}  Hash::check and needsRehash
 *   {"op": "open", "model": "App\\...", "column": "...", "stored": "..."}
 *                                                     the model's cast reads the column
 *   {"op": "two_step", "secret": "...", "codes": "...", "code": "123456"}
 *                                                     Fortify's reading of the stored pair
 *   {"op": "token", "plain": "id|secret", "row": {...}, "ability": "devices:read"}
 *                                                     Sanctum's findToken over that row
 *   {"op": "passkey", "credential": "<json>"}         the passkeys package's record
 *   {"op": "classes", "names": ["App\\..."]}          each is a model of the application
 *   {"op": "rows", "model": "App\\...", "rows": [{...}]}
 *                                                     the model reads each row whole
 *
 * A read never throws: a value that does not open is reported with the reason, so the
 * test can name it. The application key is the tests' (tests/tests.go, AppKey); the
 * database is SQLite in memory, for Sanctum's lookup only.
 */

use App\Domain\Shared\Models\User;
use Illuminate\Contracts\Console\Kernel as ConsoleKernel;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Str;
use Laravel\Fortify\Contracts\TwoFactorAuthenticationProvider;
use Laravel\Fortify\Fortify;
use Laravel\Passkeys\Support\WebAuthn;
use Laravel\Sanctum\PersonalAccessToken;
use Webauthn\CredentialRecord;

$operations = json_decode((string) stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);

$api = dirname(__DIR__, 2).'/apps/api';
require $api.'/vendor/autoload.php';
foreach ([
    'APP_ENV' => 'local', 'APP_DEBUG' => 'false', 'APP_KEY' => 'base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=',
    'DB_CONNECTION' => 'sqlite', 'DB_DATABASE' => ':memory:', 'CACHE_STORE' => 'array', 'MAIL_MAILER' => 'array',
    // A production cost: what a deployment stores, and what needsRehash compares with.
    'BCRYPT_ROUNDS' => '12',
] as $variable => $value) {
    putenv("{$variable}={$value}");
    $_ENV[$variable] = $_SERVER[$variable] = $value;
}
$app = require $api.'/bootstrap/app.php';
$app->make(ConsoleKernel::class)->bootstrap();

/**
 * Every model of the application with an encrypted cast, by its column: the columns
 * the "encrypted columns" row covers.
 *
 * @return list<array{model: class-string<Model>, table: string, column: string, cast: string}>
 */
function encryptedColumns(string $api): array
{
    $found = [];
    $files = new RecursiveIteratorIterator(new RecursiveDirectoryIterator($api.'/app/Domain', FilesystemIterator::SKIP_DOTS));
    foreach ($files as $file) {
        if (! str_ends_with($file->getPathname(), '.php') || ! str_contains($file->getPathname(), '/Models/')) {
            continue;
        }
        $class = 'App\\'.str_replace(['/', '.php'], ['\\', ''], substr($file->getPathname(), strlen($api.'/app/')));
        if (! class_exists($class) || ! is_subclass_of($class, Model::class) || (new ReflectionClass($class))->isAbstract()) {
            continue;
        }
        $model = new $class;
        foreach ($model->getCasts() as $column => $cast) {
            if (is_string($cast) && str_starts_with($cast, 'encrypted')) {
                $found[] = ['model' => $class, 'table' => $model->getTable(), 'column' => $column, 'cast' => $cast];
            }
        }
    }
    usort($found, fn (array $a, array $b): int => [$a['table'], $a['column']] <=> [$b['table'], $b['column']]);

    return $found;
}

/** A value for a cast, with what a secret can hold: slashes, quotes, non-ASCII text. */
function sample(string $cast): mixed
{
    return $cast === 'encrypted'
        ? 's3cr/et "quoted" ünïcødé €'
        : ['user' => 'opc/user', 'password' => 'pä"ss', 'port' => 4840, 'ratio' => 1.5, 'empty' => [], 'list' => ['a', 'b'], 'none' => null];
}

/** @return array{ok: bool, value?: mixed, error?: string} */
function attempt(Closure $read): array
{
    try {
        return ['ok' => true, 'value' => $read()];
    } catch (Throwable $e) {
        return ['ok' => false, 'error' => $e::class.': '.$e->getMessage()];
    }
}

$results = [];
foreach ($operations as $operation) {
    $results[] = match ($operation['op']) {
        'write' => (function () use ($api): array {
            $password = 'carried over password';
            $columns = [];
            foreach (encryptedColumns($api) as $column) {
                $model = new $column['model'];
                $model->{$column['column']} = sample($column['cast']);
                $columns[] = $column + ['plain' => sample($column['cast']), 'stored' => $model->getAttributes()[$column['column']]];
            }
            // As Fortify's EnableTwoFactorAuthentication and the PHP application's
            // User::replaceRecoveryCode store them.
            $secret = app(TwoFactorAuthenticationProvider::class)->generateSecretKey();
            $codes = ['abcdefghij-klmnopqrst', 'uvwxyzabcd-efghijklmn'];
            $person = (new User)->forceFill([
                'password' => $password,
                'two_factor_secret' => Fortify::currentEncrypter()->encrypt($secret),
                'two_factor_recovery_codes' => Fortify::currentEncrypter()->encrypt((string) json_encode($codes)),
            ]);
            // As ApplicationController::rotate issues an application's token.
            $plain = 'iot_app_'.Str::random(64);
            $token = (new PersonalAccessToken)->forceFill(['name' => 'application', 'token' => hash('sha256', $plain), 'abilities' => ['devices:read']]);

            return [
                'password' => ['plain' => $password, 'hash' => $person->getAttributes()['password']],
                'encrypted' => $columns,
                'two_step' => [
                    'secret' => $secret, 'codes' => $codes,
                    'secret_stored' => $person->getAttributes()['two_factor_secret'],
                    'codes_stored' => $person->getAttributes()['two_factor_recovery_codes'],
                ],
                'token' => ['secret' => $plain] + $token->getAttributes(),
            ];
        })(),
        'password' => [
            'check' => attempt(fn () => Hash::check($operation['plain'], $operation['hash'])),
            'needs_rehash' => attempt(fn () => Hash::needsRehash($operation['hash'])),
        ],
        'open' => attempt(fn () => $operation['model']::query()->getModel()->newFromBuilder([$operation['column'] => $operation['stored']])->{$operation['column']}),
        'two_step' => (function () use ($operation): array {
            $person = (new User)->newFromBuilder(['two_factor_secret' => $operation['secret'], 'two_factor_recovery_codes' => $operation['codes']]);
            $secret = attempt(fn () => Fortify::currentEncrypter()->decrypt($person->two_factor_secret));

            return [
                'secret' => $secret,
                'codes' => attempt(fn () => $person->recoveryCodes()),
                'code' => attempt(fn () => $secret['ok'] && app(TwoFactorAuthenticationProvider::class)->verify($secret['value'], $operation['code'])),
            ];
        })(),
        'token' => attempt(function () use ($operation) {
            Schema::dropIfExists('personal_access_tokens');
            Schema::create('personal_access_tokens', static function (Blueprint $table): void {
                $table->id();
                $table->string('tokenable_type');
                $table->unsignedBigInteger('tokenable_id');
                $table->text('name');
                $table->string('token', 64)->unique();
                $table->text('abilities')->nullable();
                $table->timestamp('last_used_at')->nullable();
                $table->timestamp('expires_at')->nullable();
                $table->timestamps();
            });
            PersonalAccessToken::query()->insert($operation['row']);
            $token = PersonalAccessToken::findToken($operation['plain']);

            return $token === null ? null : [
                'id' => $token->id, 'tokenable_type' => $token->tokenable_type, 'abilities' => $token->abilities,
                'can' => $token->can($operation['ability']), 'expires_at' => $token->expires_at?->toIso8601String(),
            ];
        }),
        'passkey' => attempt(function () use ($operation) {
            $record = WebAuthn::fromJson($operation['credential'], CredentialRecord::class);

            return [
                'id' => rtrim(strtr(base64_encode($record->publicKeyCredentialId), '+/', '-_'), '='),
                'user_handle' => $record->userHandle, 'counter' => $record->counter, 'type' => $record->type,
                'aaguid' => $record->aaguid->toRfc4122(), 'public_key' => base64_encode($record->credentialPublicKey),
            ];
        }),
        'classes' => array_map(fn (string $name): array => [
            'name' => $name, 'model' => class_exists($name) && is_subclass_of($name, Model::class),
        ], $operation['names']),
        'rows' => array_map(fn (array $row): array => attempt(function () use ($operation, $row) {
            $model = (new $operation['model'])->newFromBuilder($row);
            // Every cast, as a read of the whole row does.
            foreach (array_keys($row) as $column) {
                $model->getAttribute($column);
            }

            return true;
        }), $operation['rows']),
        default => ['ok' => false, 'error' => 'unknown operation '.$operation['op']],
    };
}

echo json_encode($results, JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_PRESERVE_ZERO_FRACTION);
