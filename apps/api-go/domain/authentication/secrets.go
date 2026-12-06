package authentication

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"go.laravel.com/crypt"

	"app/support/php"
)

// The PHP application keeps a person's two-step secret and recovery codes in
// `users.two_factor_secret` and `users.two_factor_recovery_codes` the way Fortify's
// encrypter writes them (spec 041, T043): the value serialized by PHP, then encrypted
// with the application key. The recovery codes are a JSON list, serialized as a
// string. Either build reads what the other wrote.

// SealSecret is `encrypt($secret)`.
func SealSecret(ctx context.Context, secret string) (string, error) {
	serialized, err := php.Serialize(secret)
	if err != nil {
		return "", err
	}

	return crypt.EncryptString(ctx, serialized)
}

// OpenSecret is `decrypt($stored)` for a value sealed as a string.
func OpenSecret(ctx context.Context, stored string) (string, error) {
	serialized, err := crypt.DecryptString(ctx, stored)
	if err != nil {
		return "", err
	}

	return php.UnserializeString(serialized)
}

// SealRecoveryCodes is `encrypt(json_encode($codes))`.
func SealRecoveryCodes(ctx context.Context, codes []string) (string, error) {
	if codes == nil {
		codes = []string{}
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(codes); err != nil {
		return "", err
	}

	return SealSecret(ctx, string(bytes.TrimRight(encoded.Bytes(), "\n")))
}

// OpenRecoveryCodes is `json_decode(decrypt($stored), true)` for the codes.
func OpenRecoveryCodes(ctx context.Context, stored string) ([]string, error) {
	encoded, err := OpenSecret(ctx, stored)
	if err != nil {
		return nil, err
	}
	var codes []string
	if err := json.Unmarshal([]byte(encoded), &codes); err != nil {
		return nil, fmt.Errorf("the stored recovery codes are not a list of codes: %w", err)
	}

	return codes, nil
}
