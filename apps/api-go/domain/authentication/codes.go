package authentication

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
)

// Authenticator codes as the PHP application checks them (Fortify's provider on
// pragmarx/google2fa): RFC 6238 with SHA-1, six digits and 30-second steps, one step
// either side accepted. A code is used once: the step it was accepted at is kept in the
// cache for a minute under the person's secret and the code, and the same code is then
// accepted only at a later step. The same six digits of someone else are not refused.
const (
	codeStep   = 30
	codeWindow = 1
	codeDigits = 6
)

// verifyCode reports whether code is the authenticator app's for secret now, and keeps
// it from being used again.
func verifyCode(ctx context.Context, secret, code string) (bool, error) {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if err != nil {
		return false, fmt.Errorf("two-step secret: %w", err)
	}
	sum := sha256.Sum256([]byte(secret + "|" + code))
	cacheKey := "two_step.used_codes." + hex.EncodeToString(sum[:])
	used, seen, err := cache.Get[int64](ctx, cacheKey)
	if err != nil {
		return false, err
	}

	now := date.Now(ctx).Unix() / codeStep
	from := now - codeWindow
	if seen {
		from = max(from, used+1)
	}
	for at := from; at <= now+codeWindow; at++ {
		if subtle.ConstantTimeCompare([]byte(totp(key, at)), []byte(code)) == 1 {
			// The first use keeps the current step, a later one the step it matched.
			kept := now
			if seen {
				kept = at
			}

			return true, cache.Put(ctx, cacheKey, kept, codeWindow*time.Minute)
		}
	}

	return false, nil
}

// totp is the code for one 30-second step.
func totp(key []byte, step int64) string {
	mac := hmac.New(sha1.New, key)
	_ = binary.Write(mac, binary.BigEndian, step)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff

	return fmt.Sprintf("%0*d", codeDigits, value%1_000_000)
}
