package authentication

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/cookie"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/branding"
	"app/domain/signin/ending"
)

// Keeping a browser signed in for 30 days when it asked to be (spec 033, ADR-047), as
// the PHP application's KeptSignInCookie, CompleteSignIn and ResumeKeptSignIn do. The
// `iot_kept` cookie is `<uuid>.<secret>` naming a row of `kept_sign_ins`, which holds a
// SHA-256 of the secret.
//
// Sessions are not shared between the builds (spec 041, FR-006), and neither are kept
// sign-ins: a row this build issues carries keptMark as its portal address, which no
// address of the PHP application has, so each build resumes only its own. A cookie of
// the other build's is forgotten, as a copied one is there. One kept at a custom domain
// carries that domain's mark after it (keptMarkAt), as PHP's carries the mark alone.
const (
	keptCookie     = "iot_kept"
	keptSessionKey = "kept_sign_in_id"
	keptDays       = 30
	keptMark       = "build:go"
	keptSignedOut  = "signed_out"
)

var uuidShape = regexp.MustCompile(`(?i)\A[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\z`)

type keptSignIn struct {
	ID            int64
	UserID        int64
	CreatedAt     time.Time
	ExpiresAt     *time.Time
	LastUsedAt    *time.Time
	EndedAt       *time.Time
	PortalAddress *string
	SecretHash    string
}

func (k keptSignIn) live(ctx context.Context) bool {
	return k.EndedAt == nil && madeAt(ctx, k.ExpiresAt).After(date.Now(ctx))
}

// keptPresent is whether the browser sent the cookie at all. A value that does not
// decrypt counts, as it does in the PHP application, so the browser is told to drop
// it; the cookie middleware has already set it aside.
func keptPresent(r *web.Request) bool {
	_, err := (&http.Request{Header: r.Header}).Cookie(keptCookie)

	return err == nil
}

// keptRecord is the row the browser's cookie names when its secret matches, live or
// not; nil for no cookie, a malformed one or a wrong secret.
func keptRecord(r *web.Request) (*keptSignIn, error) {
	sent, err := r.Cookie(keptCookie)
	if err != nil {
		return nil, nil
	}
	id, secret, found := strings.Cut(sent.Value, ".")
	// PostgreSQL refuses a malformed uuid outright, so the shape is checked first.
	if !found || secret == "" || strings.Contains(secret, ".") || !uuidShape.MatchString(id) {
		return nil, nil
	}
	rows, err := db.Select[keptSignIn](r, `select id, user_id, created_at, expires_at, last_used_at, ended_at, portal_address, secret_hash
		from public.kept_sign_ins where uuid = ?::uuid`, id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	sum := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare([]byte(rows[0].SecretHash), []byte(hex.EncodeToString(sum[:]))) != 1 {
		return nil, nil
	}

	return &rows[0], nil
}

func findKept(ctx context.Context, id int64) (*keptSignIn, error) {
	rows, err := db.Select[keptSignIn](ctx, `select id, user_id, created_at, expires_at, last_used_at, ended_at, portal_address, secret_hash
		from public.kept_sign_ins where id = ?`, id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// endKeptRecord ends one kept sign-in, and the sign-ins to other applications made from
// it; one already ended keeps its first reason.
func endKeptRecord(ctx context.Context, id int64, reason string) error {
	if _, err := db.Exec(ctx, `update public.kept_sign_ins set ended_at = ?, end_reason = ? where id = ? and ended_at is null`,
		date.Now(ctx).UTC().Truncate(time.Second), reason, id); err != nil {
		return err
	}

	return ending.Browser(ctx, nil, id)
}

// touchKept writes down a use, at most once a minute.
func touchKept(ctx context.Context, k *keptSignIn) error {
	now := date.Now(ctx).UTC().Truncate(time.Second)
	if k.LastUsedAt != nil && !madeAt(ctx, k.LastUsedAt).Before(now.Add(-time.Minute)) {
		return nil
	}
	_, err := db.Exec(ctx, `update public.kept_sign_ins set last_used_at = ? where id = ?`, now, k.ID)

	return err
}

// keptCookieFor is the cookie for a new kept sign-in: HttpOnly, for the whole site, for
// a fixed 30 days.
func keptCookieFor(value string) *http.Cookie {
	kept := cookie.New(keptCookie, value, keptDays*24*time.Hour)
	kept.Path = "/"
	kept.SameSite = http.SameSiteLaxMode

	return kept
}

func forgetKept() *http.Cookie {
	forgotten := cookie.Forget(keptCookie)
	forgotten.Path = "/"

	return forgotten
}

// completeSignIn is CompleteSignIn, the one place a session starts: after the
// password alone and after the password and a second step. It signs the person in,
// ends whatever this browser kept before and keeps the browser when asked to.
func completeSignIn(r *web.Request, user *User, remember bool, res func() *web.Response) *web.Response {
	// On a billing account's address only its people get in (spec 036, FR-020). The
	// refusal comes here, after the password and any second step, so it tells nobody
	// who has an account (FR-022).
	admitted, err := admits(r, user)
	if err != nil {
		return web.Fail(err)
	}
	if !admitted {
		if current := Current(r); current != nil && current.ID == user.ID {
			if err := auth.Logout(r); err != nil {
				return web.Fail(err)
			}
		}

		return branding.Refused()
	}
	acting, person := impersonationOf(r), Current(r)
	if person == nil || person.ID != user.ID {
		if err := auth.Login(r, user, false); err != nil {
			return web.Fail(err)
		}
	}

	// A new sign-in replaces whatever this browser kept before.
	previous, err := keptRecord(r)
	if err != nil {
		return web.Fail(err)
	}
	if previous != nil {
		if err := endKeptRecord(r, previous.ID, keptSignedOut); err != nil {
			return web.Fail(err)
		}
	}
	session := r.Session()
	// It ends an impersonation too: whoever signs in is not the super administrator.
	session.Forget(keptSessionKey, impersonationKey)
	session.Put(signedInAtKey, date.Now(r).Unix())
	session.Regenerate()
	// A session started on a custom domain works only there (spec 036, research R6).
	bind(r)
	if acting != nil {
		if err := acting.ended(r, person); err != nil {
			return web.Fail(err)
		}
	}

	var kept *http.Cookie
	switch {
	case remember:
		id, value, err := issueKept(r, user)
		if err != nil {
			return web.Fail(err)
		}
		session.Put(keptSessionKey, id)
		kept = keptCookieFor(value)
	case keptPresent(r):
		kept = forgetKept()
	}

	answer := res()
	if kept != nil {
		answer.WithCookie(kept)
	}

	return answer
}

// issueKept starts a kept sign-in for the person, and gives the cookie's value.
func issueKept(r *web.Request, user *User) (int64, string, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return 0, "", err
	}
	secret := hex.EncodeToString(random)
	sum := sha256.Sum256([]byte(secret))
	now := date.Now(r).UTC().Truncate(time.Second)
	rows, err := db.Select[struct {
		ID   int64
		UUID string
	}](r, `insert into public.kept_sign_ins (uuid, user_id, secret_hash, label, created_at, expires_at, portal_address)
		values (gen_random_uuid(), ?, ?, ?, ?, ?, ?) returning id, uuid::text as uuid`,
		user.ID, hex.EncodeToString(sum[:]), keptLabel(r.Header.Get("User-Agent")), now, now.AddDate(0, 0, keptDays), keptMarkAt(r))
	if err != nil {
		return 0, "", err
	}

	return rows[0].ID, rows[0].UUID + "." + secret, nil
}

// endKept is the sign-out's part: it ends the kept sign-in this session came from and
// the one the browser's cookie names, and tells the browser to drop the cookie. It
// gives the id of the session's, for the push devices that went with it.
func endKept(r *web.Request) (sessionKept int64, forget bool, err error) {
	sessionKept, _ = r.Session().Value[int64](keptSessionKey)
	if sessionKept != 0 {
		if err := endKeptRecord(r, sessionKept, keptSignedOut); err != nil {
			return 0, false, err
		}
	}
	present := keptPresent(r)
	if present {
		record, err := keptRecord(r)
		if err != nil {
			return 0, false, err
		}
		if record != nil {
			if err := endKeptRecord(r, record.ID, keptSignedOut); err != nil {
				return 0, false, err
			}
		}
	}

	return sessionKept, sessionKept != 0 || present, nil
}

// ResumeKept is ResumeKeptSignIn, in the session stack after the session's sign-in: a
// session that a kept sign-in started ends once that kept sign-in has, and a browser
// with no session but a live kept sign-in of this build's is signed back in. An
// impersonation ends here too, once the super administrator may no longer act as anyone.
type ResumeKept struct{}

func (ResumeKept) Handle(r *web.Request, next web.Next) *web.Response {
	session := r.Session()
	acting := impersonationOf(r)
	// Leaving an impersonation looks at it itself, and says where to go.
	if acting != nil && r.Method == http.MethodDelete && r.URL.Path == "/api/v1/auth/impersonation" {
		return next(r)
	}
	if Current(r) != nil {
		holds, err := signInHolds(r)
		if err != nil {
			return web.Fail(err)
		}
		if holds {
			return next(r)
		}
		// A sign-out elsewhere, a password reset or a removed device takes effect here.
		forget := true
		if acting != nil {
			forget, err = endActing(r, acting)
		} else {
			err = auth.Logout(r)
		}
		if err != nil {
			return web.Fail(err)
		}
		answer := next(r)
		if forget {
			answer.WithCookie(forgetKept())
		}

		return answer
	}

	bearer := r.Header.Get("Authorization")
	if len(bearer) >= 7 && strings.EqualFold(bearer[:7], "Bearer ") || !keptPresent(r) {
		return next(r)
	}

	record, err := keptRecord(r)
	if err != nil {
		return web.Fail(err)
	}
	var person *User
	if record != nil && record.live(r) {
		if person, err = (Users{}).Find(r, strconv.FormatInt(record.UserID, 10)); err != nil {
			return web.Fail(err)
		}
	}
	// A stale or forged cookie, or one the other build issued: the browser stops
	// sending it. So does one from a custom domain anywhere else, or after the domain
	// was removed and claimed again (spec 036, research R6): browsers never send the
	// cookie to another host, and this refuses a copied one.
	if person == nil || record.PortalAddress == nil || *record.PortalAddress != keptMarkAt(r) {
		return next(r).WithCookie(forgetKept())
	}
	// A kept sign-in does not open an address its person may not use (spec 036,
	// FR-020). The cookie stays: on the platform's domain it is theirs elsewhere.
	admitted, err := admits(r, person)
	if err != nil {
		return web.Fail(err)
	}
	if !admitted {
		return next(r)
	}

	if err := auth.Login(r, person, false); err != nil {
		return web.Fail(err)
	}
	bind(r)
	session.Put(keptSessionKey, record.ID)
	// They signed in when the kept sign-in began, not now.
	session.Put(signedInAtKey, record.CreatedAt.Unix())
	if err := touchKept(r, record); err != nil {
		return web.Fail(err)
	}

	return next(r)
}

// signInHolds is whether the sign-in this session came from still holds: the kept one it
// resumed, if any, is live. While a super administrator acts as someone, both are theirs.
func signInHolds(r *web.Request) (bool, error) {
	owner := Current(r).ID
	if acting := impersonationOf(r); acting != nil {
		if stands, err := acting.stands(r); err != nil || !stands {
			return false, err
		}
		owner = acting.ImpersonatorID
	}
	id, kept := r.Session().Value[int64](keptSessionKey)
	if !kept {
		return true, nil
	}
	record, err := findKept(r, id)
	if err != nil || record == nil || !record.live(r) || record.UserID != owner {
		return false, err
	}

	return true, touchKept(r, record)
}

// keptLabel is "Chrome on Android" and the like, from the sign-in's user agent.
func keptLabel(userAgent string) string {
	agent := strings.TrimSpace(userAgent)
	has := func(needles ...string) bool {
		for _, needle := range needles {
			if strings.Contains(agent, needle) {
				return true
			}
		}

		return false
	}
	var browser, system string
	switch {
	case has("Edg/", "EdgA/", "EdgiOS/"):
		browser = "Edge"
	case has("OPR/", "Opera"):
		browser = "Opera"
	case has("SamsungBrowser/"):
		browser = "Samsung Internet"
	case has("Firefox/", "FxiOS/"):
		browser = "Firefox"
	case has("Chrome/", "CriOS/", "Chromium/"):
		browser = "Chrome"
	case has("Safari/"):
		browser = "Safari"
	}
	switch {
	case has("iPhone"):
		system = "iPhone"
	case has("iPad"):
		system = "iPad"
	case has("Android"):
		system = "Android"
	case has("Windows"):
		system = "Windows"
	case has("CrOS"):
		system = "ChromeOS"
	case has("Macintosh", "Mac OS X"):
		system = "macOS"
	case has("Linux"):
		system = "Linux"
	}
	label := "Unknown browser"
	switch {
	case browser != "" && system != "":
		label = browser + " on " + system
	case browser != "":
		label = browser
	case system != "":
		label = system
	case agent != "":
		label = agent
	}

	// Str::limit at 120 characters, with no ending added.
	if utf8.RuneCountInString(label) > 120 {
		label = strings.TrimRight(string([]rune(label)[:120]), " \t\n\r\x00\x0b")
	}

	return label
}

// KeptSignInOf is the person's kept sign-in this browser's session came from, or nil:
// what a push device registered here is tied to, so ending one ends the other. The one
// of a super administrator acting as them is not theirs to end.
func KeptSignInOf(r *web.Request) *int64 {
	id, _ := r.Session().Value[int64](keptSessionKey)
	if id == 0 || impersonationOf(r) != nil {
		return nil
	}

	return &id
}

// KeptDeviceRemoved is why a kept sign-in ends when its push device is removed
// (KeptSignIn::DEVICE_REMOVED).
const KeptDeviceRemoved = "device_removed"

// EndKeptSignIn ends a kept sign-in (KeptSignIn::end); one already ended keeps its
// first reason.
func EndKeptSignIn(ctx context.Context, id int64, reason string) error {
	return endKeptRecord(ctx, id, reason)
}
