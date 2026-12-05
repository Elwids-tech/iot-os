package authentication

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"

	"go.laravel.com/cookie"
	"go.laravel.com/db"
	"go.laravel.com/web"
)

// keptCookie is the PHP application's "keep me signed in" cookie (spec 033, ADR-047):
// `<uuid>.<secret>` naming a row of `kept_sign_ins`. This build does not keep people
// signed in yet, so it never sets one and never signs anyone in from one. It does end
// the one a browser still holds when the person signs in or out here, as the PHP
// application does: a sign-out on this build must not leave a way back in on that one.
const keptCookie = "iot_kept"

const keptSignedOut = "signed_out"

var uuidShape = regexp.MustCompile(`(?i)\A[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\z`)

// endKept ends the kept sign-in the browser's cookie names, when its secret matches,
// and tells the browser to drop the cookie.
func endKept(r *web.Request, res *web.Response) (*web.Response, error) {
	sent, err := r.Cookie(keptCookie)
	if err != nil {
		return res, nil
	}
	if id, secret, found := strings.Cut(sent.Value, "."); found && secret != "" && !strings.Contains(secret, ".") && uuidShape.MatchString(id) {
		sum := sha256.Sum256([]byte(secret))
		if _, err := db.Exec(r, `update public.kept_sign_ins set ended_at = now(), end_reason = ?
			where uuid = ?::uuid and secret_hash = ? and ended_at is null`,
			keptSignedOut, id, hex.EncodeToString(sum[:])); err != nil {
			return res, err
		}
	}

	return res.WithCookie(forget(keptCookie)), nil
}

func forget(name string) *http.Cookie { return cookie.Forget(name) }
