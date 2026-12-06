<?php

declare(strict_types=1);

/*
 * A passkey in software (spec 041, T045), for the recorder and the Go tests: it answers
 * WebAuthn options as a browser's authenticator does, with "none" attestation and an
 * ES256 key, and writes the JSON a browser posts (`PublicKeyCredential.toJSON()`).
 *
 * The key comes from a fixed phrase, so a passkey made on one build signs on the other
 * and the stored credential is the same every run. It signs nothing but tests.
 *
 *   php tooling/api-go/passkey-authenticator.php register '<options JSON>' [counter]
 *   php tooling/api-go/passkey-authenticator.php sign '<options JSON>' '<user handle>' [counter]
 *
 * prints the credential JSON. PASSKEY_PHRASE and PASSKEY_CREDENTIAL_ID make it another
 * passkey.
 */
final class PasskeyAuthenticator
{
    /** The credential's id: the same passkey every run. */
    public const CREDENTIAL_ID = 'recorded-passkey-credential';

    public function __construct(
        private readonly string $phrase = 'iot-os recorded passkey',
        public string $credentialId = self::CREDENTIAL_ID,
        public int $counter = 0,
        public string $origin = 'http://localhost:5173',
    ) {}

    /**
     * Answers creation options (the browser's `navigator.credentials.create`).
     *
     * @param  array<string, mixed>  $options
     * @return array<string, mixed>
     */
    public function register(array $options): array
    {
        $clientData = $this->clientData('webauthn.create', (string) $options['challenge']);
        $authData = $this->authData((string) ($options['rp']['id'] ?? 'localhost'), 0x45)
            .str_repeat("\0", 16).pack('n', strlen($this->credentialId)).$this->credentialId.$this->coseKey();
        $attestation = self::cbor(['fmt' => 'none', 'attStmt' => [], 'authData' => new PasskeyBytes($authData)]);

        return [
            'id' => self::base64url($this->credentialId),
            'rawId' => self::base64url($this->credentialId),
            'type' => 'public-key',
            'response' => [
                'clientDataJSON' => self::base64url($clientData),
                'attestationObject' => self::base64url($attestation),
                'transports' => ['internal'],
            ],
            'clientExtensionResults' => new stdClass,
            'authenticatorAttachment' => 'platform',
        ];
    }

    /**
     * Answers request options (the browser's `navigator.credentials.get`) for the person
     * the passkey was made for, whose handle it gives back.
     *
     * @param  array<string, mixed>  $options
     * @return array<string, mixed>
     */
    public function sign(array $options, string $userHandle): array
    {
        $clientData = $this->clientData('webauthn.get', (string) $options['challenge']);
        $authData = $this->authData((string) ($options['rpId'] ?? 'localhost'), 0x05);
        openssl_sign($authData.hash('sha256', $clientData, true), $signature, $this->key(), OPENSSL_ALGO_SHA256)
            || throw new RuntimeException('the passkey could not sign');

        return [
            'id' => self::base64url($this->credentialId),
            'rawId' => self::base64url($this->credentialId),
            'type' => 'public-key',
            'response' => [
                'clientDataJSON' => self::base64url($clientData),
                'authenticatorData' => self::base64url($authData),
                'signature' => self::base64url($signature),
                'userHandle' => self::base64url($userHandle),
            ],
            'clientExtensionResults' => new stdClass,
            'authenticatorAttachment' => 'platform',
        ];
    }

    public static function base64url(string $bytes): string
    {
        return rtrim(strtr(base64_encode($bytes), '+/', '-_'), '=');
    }

    public static function fromBase64url(string $text): string
    {
        return (string) base64_decode(strtr($text, '-_', '+/'), true);
    }

    private function clientData(string $type, string $challenge): string
    {
        return (string) json_encode(['type' => $type, 'challenge' => $challenge, 'origin' => $this->origin, 'crossOrigin' => false], JSON_UNESCAPED_SLASHES);
    }

    /** The relying party's hash, the flags (user present and verified, and more) and the counter. */
    private function authData(string $relyingParty, int $flags): string
    {
        return hash('sha256', $relyingParty, true).chr($flags).pack('N', $this->counter);
    }

    private function key(): OpenSSLAsymmetricKey
    {
        $key = openssl_pkey_new(['ec' => ['curve_name' => 'prime256v1', 'd' => hash('sha256', $this->phrase, true)]]);

        return $key ?: throw new RuntimeException('the passkey has no key: '.openssl_error_string());
    }

    /** The public key as COSE: EC2, ES256, P-256. */
    private function coseKey(): string
    {
        $point = openssl_pkey_get_details($this->key())['ec'];

        return self::cbor([1 => 2, 3 => -7, -1 => 1,
            -2 => new PasskeyBytes(str_pad($point['x'], 32, "\0", STR_PAD_LEFT)),
            -3 => new PasskeyBytes(str_pad($point['y'], 32, "\0", STR_PAD_LEFT))]);
    }

    /** As much CBOR as the two structures need: maps, integers, text and bytes. */
    private static function cbor(mixed $value): string
    {
        $head = static function (int $major, int $length): string {
            return match (true) {
                $length < 24 => chr($major << 5 | $length),
                $length < 0x100 => chr($major << 5 | 24).chr($length),
                $length < 0x10000 => chr($major << 5 | 25).pack('n', $length),
                default => chr($major << 5 | 26).pack('N', $length),
            };
        };

        return match (true) {
            $value instanceof PasskeyBytes => $head(2, strlen($value->bytes)).$value->bytes,
            is_int($value) => $value >= 0 ? $head(0, $value) : $head(1, -1 - $value),
            is_string($value) => $head(3, strlen($value)).$value,
            is_array($value) => $head(5, count($value)).implode('', array_map(
                static fn (int|string $key, mixed $item): string => self::cbor($key).self::cbor($item), array_keys($value), $value)),
            default => throw new InvalidArgumentException('no CBOR for '.get_debug_type($value)),
        };
    }
}

final class PasskeyBytes
{
    public function __construct(public readonly string $bytes) {}
}

if (PHP_SAPI === 'cli' && realpath($_SERVER['SCRIPT_FILENAME'] ?? '') === __FILE__) {
    [, $ceremony, $options] = $argv + [null, null, null];
    $decoded = json_decode((string) $options, true, 512, JSON_THROW_ON_ERROR);
    $options = $decoded['options'] ?? $decoded;
    // Another passkey: PASSKEY_PHRASE for its key, PASSKEY_CREDENTIAL_ID for its id.
    $authenticator = new PasskeyAuthenticator(
        phrase: getenv('PASSKEY_PHRASE') ?: 'iot-os recorded passkey',
        credentialId: getenv('PASSKEY_CREDENTIAL_ID') ?: PasskeyAuthenticator::CREDENTIAL_ID,
    );
    echo json_encode(match ($ceremony) {
        'register' => (static function () use ($authenticator, $options, $argv) {
            $authenticator->counter = (int) ($argv[3] ?? 0);

            return $authenticator->register($options);
        })(),
        'sign' => (static function () use ($authenticator, $options, $argv) {
            $authenticator->counter = (int) ($argv[4] ?? 0);

            return $authenticator->sign($options, (string) $argv[3]);
        })(),
        default => throw new InvalidArgumentException('register or sign'),
    }, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR), "\n";
}
