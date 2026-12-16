package signup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/mail"
	"go.laravel.com/notification"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/branding"
	"app/support/api"
	"app/support/input"
	"app/support/php"
	"app/support/stateful"
)

const (
	// pendingKey is the session key that ties a browser to the sign-up it submitted
	// (SignUps::SESSION_KEY).
	pendingKey = "sign_up.pending"
	// linkLifetime is how long a link works, resendSeconds how long before another may
	// be sent, and signInWindow how long after completion the waiting browser may still
	// be signed in by it.
	linkLifetime  = 24 * time.Hour
	resendSeconds = 60
	signInWindow  = 60 * time.Minute
	// passwordMin and passwordMax are Password::defaults()'s lengths.
	passwordMin = 12
	passwordMax = 256
	// formMin and formMax bound how long after the form was shown it may be sent
	// (FormToken::MIN_SECONDS, MAX_SECONDS).
	formMin = 3
	formMax = 7200
)

// tooMany is the sign-up limiters' refusal: how long to wait, said twice.
func tooMany(message string) func(retryAfter int) *web.Response {
	return func(retryAfter int) *web.Response {
		return web.JSON(map[string]any{"message": fmt.Sprintf(message, retryAfter), "retry_after": retryAfter}).WithStatus(http.StatusTooManyRequests)
	}
}

func ipKey(prefix string) func(r *web.Request) string {
	return func(r *web.Request) string { return prefix + r.IP() }
}

// StoreLimiter is the `sign-up` limiter: five an hour from one address and three for
// one email address (FR-040).
var StoreLimiter = api.Throttle{
	Name: "sign-up",
	Rules: []api.Rule{
		{Max: 5, Every: time.Hour, By: "ip", Key: ipKey("sign-up-ip:")},
		{Max: 3, Every: time.Hour, By: "email", Key: func(r *web.Request) string {
			account := "invalid"
			if email, typed := authentication.Fields(r)["email"].(string); typed {
				account = strings.ToLower(strings.TrimSpace(email))
			}
			sum := sha256.Sum256([]byte(account))

			return "sign-up-email:" + hex.EncodeToString(sum[:])
		}},
	},
	TooMany: tooMany("Too many sign-up attempts. Try again in %d seconds."),
}

// resendKey is the browser's waiting sign-up, which stands for its email address, so
// one person cannot flood another's inbox.
func resendKey(r *web.Request) string {
	pending := ""
	if stateful.Is(r.Context()) {
		pending, _ = r.Session().Value[string](pendingKey)
	} else {
		pending = r.IP()
	}

	return "sign-up-resend-email:" + pending
}

// ResendLimiter is the `sign-up-resend` limiter: once a minute and five times an hour.
var ResendLimiter = api.Throttle{
	Name: "sign-up-resend",
	Rules: []api.Rule{
		{Max: 1, Every: time.Minute, By: "email", Key: func(r *web.Request) string { return resendKey(r) + ":minute" }},
		{Max: 5, Every: time.Hour, By: "email", Key: func(r *web.Request) string { return resendKey(r) + ":hour" }},
	},
	TooMany: tooMany("You can ask for another email in %d seconds."),
}

// ConfirmLimiter is the `sign-up-confirm` limiter: ten links a minute from one address.
var ConfirmLimiter = api.Throttle{
	Name:    "sign-up-confirm",
	Rules:   []api.Rule{api.PerMinute(10, "ip", ipKey("sign-up-confirm-ip:"))},
	TooMany: tooMany("Too many attempts. Try again in %d seconds."),
}

// StatusLimiter is the `sign-up-status` limiter: the waiting page polls every three
// seconds, and a few people behind one address fit.
var StatusLimiter = api.Throttle{
	Name:  "sign-up-status",
	Rules: []api.Rule{api.PerMinute(120, "ip", ipKey("sign-up-status-ip:"))},
}

// Show is what the sign-up page needs before showing the form (`v1.sign-up.show`).
func Show(r *web.Request) *web.Response {
	current, err := currentSettings(r)
	if err != nil {
		return web.Fail(err)
	}
	// Nobody signs up on a billing account's address (spec 036, FR-024).
	if branding.AddressOf(r.Context()) != nil {
		current.Open = false
	}
	var token *string
	if current.Open {
		issued, err := crypt.EncryptString(r, "sign-up|"+strconv.FormatInt(date.Now(r).Unix(), 10))
		if err != nil {
			return web.Fail(err)
		}
		token = &issued
	}

	return web.JSON(struct {
		Open        bool    `json:"open"`
		FreeBeta    bool    `json:"free_beta"`
		FormToken   *string `json:"form_token"`
		PasswordMin int     `json:"password_min"`
	}{current.Open, current.FreeBeta, token, passwordMin})
}

// formProblem is FormToken::problem: `too_fast`, `form_expired`, or empty for a form
// sent by a person.
var formSealed = regexp.MustCompile(`^sign-up\|(\d+)$`)

func formProblem(ctx context.Context, token php.Value) string {
	text, _ := token.(string)
	if text == "" {
		return "form_expired"
	}
	plain, err := crypt.DecryptString(ctx, text)
	if err != nil {
		return "form_expired"
	}
	found := formSealed.FindStringSubmatch(plain)
	if found == nil {
		return "form_expired"
	}
	shown, _ := strconv.ParseInt(found[1], 10, 64)
	switch age := date.Now(ctx).Unix() - shown; {
	case age < formMin:
		return "too_fast"
	case age > formMax:
		return "form_expired"
	}

	return ""
}

// Answer is what the form and the waiting page are told of a waiting sign-up.
type Answer struct {
	State       string `json:"state"`
	Email       string `json:"email"`
	ResendAfter int    `json:"resend_after"`
}

// Store takes the form (`v1.sign-up.store`): a waiting sign-up and a mailed link, or
// the same answer for an address that has an account, whose owner is told by mail.
func Store(r *web.Request) *web.Response {
	current, err := currentSettings(r)
	if err != nil {
		return web.Fail(err)
	}
	// A closed sign-up refuses before anything is checked (FR-025), and nobody signs up
	// on a billing account's address (spec 036, FR-024).
	if !current.Open || branding.AddressOf(r.Context()) != nil {
		return web.JSON(map[string]string{"code": "sign_up_closed", "message": "Sign-up is closed."}).WithStatus(http.StatusForbidden)
	}
	fields := input.JSON(r)
	if invalid := checkForm(fields); invalid.Any() {
		return invalid.Response()
	}
	text := func(name string) string { value, _ := fields.Get(name); text, _ := value.(string); return text }
	email := strings.ToLower(strings.TrimSpace(text("email")))
	name := strings.TrimSpace(text("name"))
	organization := strings.TrimSpace(text("organization_name"))

	// A person never fills the hidden field, and cannot type the form in 3 seconds (FR-041).
	problem := "honeypot"
	if website, _ := fields.Get("website"); !filled(website) {
		token, _ := fields.Get("form_token")
		problem = formProblem(r, token)
	}
	if problem != "" {
		if err := refuse(r, name, email, organization, problem); err != nil {
			return web.Fail(err)
		}

		return api.Refused("form", "Something went wrong. Reload the page and try again.")
	}

	if refused := checkCeiling(r, current, name, email, organization); refused != nil {
		return refused
	}

	// The same answer and the same hashing whether or not the address has an account,
	// so the page never tells who has one (FR-014, SC-004).
	hashed, err := authentication.HashPassword(r, text("password"))
	if err != nil {
		return web.Fail(err)
	}
	waiting := Answer{State: Waiting, Email: email, ResendAfter: resendSeconds}
	existing, err := (authentication.Users{}).FindForLogin(r, email)
	if err != nil {
		return web.Fail(err)
	}
	if existing != nil {
		if err := notification.OnQueue("alerts").Queue(r, accountExistsMail(r), notification.Routes{"mail": mail.Address{Email: existing.Email}}); err != nil {
			return web.Fail(err)
		}

		return web.JSON(waiting).WithStatus(http.StatusAccepted)
	}

	// A new submission for an address that is waiting replaces it (FR-015).
	now := date.Now(r).UTC().Truncate(time.Second)
	agent := php.Limit(r.Header.Get("User-Agent"), 250)
	rows, err := db.Select[pendingRow](r, `insert into public.sign_ups (uuid, name, email, organization_name, password, state, ip_address, user_agent, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, ?, 'waiting', ?, ?, ?, ?)
		on conflict (email) where state = 'waiting' do update set name = excluded.name, organization_name = excluded.organization_name,
			password = excluded.password, ip_address = excluded.ip_address, user_agent = excluded.user_agent, updated_at = excluded.updated_at
		returning `+pendingColumns, name, email, organization, hashed, r.IP(), agent, now, now)
	if err != nil {
		return web.Fail(err)
	}
	if _, err := sendLink(r, rows[0]); err != nil {
		return web.Fail(err)
	}
	if stateful.Is(r.Context()) {
		r.Session().Put(pendingKey, rows[0].UUID)
	}

	return web.JSON(waiting).WithStatus(http.StatusAccepted)
}

// filled is Laravel's `filled`: not null and not blank.
func filled(value php.Value) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(value) != ""
	case php.List:
		return len(value) > 0
	case *php.Object:
		return len(value.Keys) > 0
	}

	return true
}

// checkCeiling is the daily ceiling (FR-042): sign-ups started today (UTC), waiting or
// completed. Past it, the attempt is kept for the list and refused until tomorrow.
func checkCeiling(r *web.Request, current Settings, name, email, organization string) *web.Response {
	started, err := startedToday(r)
	if err != nil {
		return web.Fail(err)
	}
	if started < current.DailyLimit {
		return nil
	}
	if err := refuse(r, name, email, organization, "paused"); err != nil {
		return web.Fail(err)
	}
	now := date.Now(r).UTC()
	tomorrow := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC)
	retryAfter := int(tomorrow.Sub(now) / time.Second)

	return api.Early(web.JSON(map[string]any{
		"code":        "sign_up_paused",
		"message":     "We have reached today's limit for new sign-ups. Please try again tomorrow.",
		"retry_after": retryAfter,
	}).WithStatus(http.StatusServiceUnavailable).WithHeader("Retry-After", strconv.Itoa(retryAfter)))
}

// refuse keeps a refused attempt for abuse review, with no password (FR-028).
func refuse(r *web.Request, name, email, organization, reason string) error {
	now := date.Now(r).UTC().Truncate(time.Second)
	_, err := db.Exec(r, `insert into public.sign_ups (uuid, name, email, organization_name, state, refusal_reason, ip_address, user_agent, created_at, updated_at)
		values (gen_random_uuid(), ?, ?, ?, 'refused', ?, ?, ?, ?, ?)`,
		php.Limit(name, 120), php.Limit(email, 255), php.Limit(organization, 80), reason, r.IP(), php.Limit(r.Header.Get("User-Agent"), 250), now, now)

	return err
}

// pendingRow is a sign-up as the waiting page and its link read it.
type pendingRow struct {
	ID               int64
	UUID             string
	Name             string
	Email            string
	OrganizationName string
	Password         *string
	State            string
	RefusalReason    *string
	TokenExpiresAt   *time.Time
	Sends            int
	LastSentAt       *time.Time
	CompletedAt      *time.Time
	SignedInAt       *time.Time
	UserID           *int64
	OrganizationID   *int64
}

const pendingColumns = `id, uuid::text as uuid, name, email, organization_name, password, state, refusal_reason, token_expires_at, sends,
	last_sent_at, completed_at, signed_in_at, user_id, organization_id`

// sendLink mails a new single-use link; the earlier one stops working. It gives when
// it was sent.
func sendLink(r *web.Request, signUp pendingRow) (time.Time, error) {
	token, err := authentication.RandomString(40)
	if err != nil {
		return time.Time{}, err
	}
	sum := sha256.Sum256([]byte(token))
	sent := date.Now(r).UTC()
	stored := sent.Truncate(time.Second)
	if _, err := db.Exec(r, `update public.sign_ups set token_hash = ?, token_expires_at = ?, sends = sends + 1, last_sent_at = ?, updated_at = ? where id = ?`,
		hex.EncodeToString(sum[:]), stored.Add(linkLifetime), stored, stored, signUp.ID); err != nil {
		return sent, err
	}

	return sent, notification.OnQueue("alerts").Queue(r, confirmationMail(r, signUp.Name, token), notification.Routes{"mail": mail.Address{Email: signUp.Email, Name: signUp.Name}})
}

// resendAfter is how many seconds until the waiting sign-up may be sent again, from
// when it was sent last.
func resendAfter(now time.Time, lastSent *time.Time) int {
	if lastSent == nil {
		return 0
	}

	return max(0, resendSeconds-int(now.Sub(*lastSent)/time.Second))
}

// pending is the sign-up this browser submitted, if any.
func pending(r *web.Request) (*pendingRow, error) {
	if !stateful.Is(r.Context()) {
		return nil, nil
	}
	uuid, _ := r.Session().Value[string](pendingKey)
	if !api.IsUUID(uuid) {
		return nil, nil
	}
	rows, err := db.Select[pendingRow](r, `select `+pendingColumns+` from public.sign_ups where uuid = ?::uuid`, uuid)
	if err != nil || len(rows) == 0 {
		return nil, err
	}

	return &rows[0], nil
}

// Resend sends the browser's waiting sign-up a new link (`v1.sign-up.resend`); the
// earlier one stops working (FR-009).
func Resend(r *web.Request) *web.Response {
	signUp, err := pending(r)
	if err != nil {
		return web.Fail(err)
	}
	if signUp == nil || signUp.State != Waiting {
		return notFound()
	}
	if wait := resendAfter(date.Now(r).UTC(), signUp.LastSentAt); wait > 0 {
		return web.JSON(map[string]any{"message": fmt.Sprintf("You can ask for another email in %d seconds.", wait), "retry_after": wait}).
			WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", strconv.Itoa(wait))
	}
	sent, err := sendLink(r, *signUp)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(Answer{State: signUp.State, Email: signUp.Email, ResendAfter: resendAfter(date.Now(r).UTC(), &sent)}).WithStatus(http.StatusAccepted)
}

// notFound is `abort(404)`.
func notFound() *web.Response { return api.Message(http.StatusNotFound, "") }

// Status is what the waiting page polls (`v1.sign-up.status`, FR-011). It signs this
// browser in once its sign-up has completed anywhere.
func Status(r *web.Request) *web.Response {
	signUp, err := pending(r)
	if err != nil {
		return web.Fail(err)
	}
	if signUp == nil {
		return notFound()
	}
	switch signUp.State {
	case Waiting:
		return web.JSON(Answer{State: Waiting, Email: signUp.Email, ResendAfter: resendAfter(date.Now(r).UTC(), signUp.LastSentAt)})
	case Completed:
		person, err := signInWaitingBrowser(r, *signUp)
		if err != nil {
			return web.Fail(err)
		}
		answer, err := completedAnswer(r, *signUp, person != nil)
		if err != nil {
			return web.Fail(err)
		}

		return signedInAs(r, person, answer)
	}
	reason := ""
	if signUp.RefusalReason != nil {
		reason = *signUp.RefusalReason
	}

	return web.JSON(struct {
		State  string `json:"state"`
		Reason string `json:"reason"`
		Email  string `json:"email"`
	}{Refused, reason, signUp.Email})
}

// Completion is what a completed sign-up answers.
type Completion struct {
	State            string `json:"state"`
	SignedIn         bool   `json:"signed_in"`
	OrganizationUUID string `json:"organization_uuid"`
	Email            string `json:"email"`
}

func completedAnswer(ctx context.Context, signUp pendingRow, signedIn bool) (Completion, error) {
	answer := Completion{State: Completed, SignedIn: signedIn, Email: signUp.Email}
	if signUp.OrganizationID != nil {
		uuids, err := db.Select[string](ctx, `select uuid::text from public.organizations where id = ? and deleted_at is null`, *signUp.OrganizationID)
		if err != nil {
			return answer, err
		}
		if len(uuids) > 0 {
			answer.OrganizationUUID = uuids[0]
		}
	}

	return answer, nil
}

// signedInAs answers, signing the browser in first when a person is given.
func signedInAs(r *web.Request, person *authentication.User, answer any) *web.Response {
	if person == nil {
		return web.JSON(answer)
	}

	return authentication.CompleteSignIn(r, person, func() *web.Response { return web.JSON(answer) })
}

// signInWaitingBrowser takes the one sign-in a completed sign-up gives the browser
// that submitted it, within the window, for a person with no second step to ask for
// (research R3, FR-018). It gives the person to sign in, or nil for anyone else.
func signInWaitingBrowser(r *web.Request, signUp pendingRow) (*authentication.User, error) {
	if !stateful.Is(r.Context()) {
		return nil, nil
	}
	ours, _ := r.Session().Value[string](pendingKey)
	now := date.Now(r).UTC()
	if ours != signUp.UUID || signUp.State != Completed || signUp.SignedInAt != nil || signUp.CompletedAt == nil ||
		signUp.CompletedAt.Before(now.Add(-signInWindow)) || signUp.UserID == nil {
		return nil, nil
	}
	person, err := (authentication.Users{}).Find(r, strconv.FormatInt(*signUp.UserID, 10))
	if err != nil || person == nil {
		return nil, err
	}
	if free, err := authentication.PasswordAlone(r, person); err != nil || !free {
		return nil, err
	}
	// Once, even when the poll and the link arrive together.
	claimed, err := db.Exec(r, `update public.sign_ups set signed_in_at = ? where id = ? and signed_in_at is null`, now.Truncate(time.Second), signUp.ID)
	if err != nil {
		return nil, err
	}
	if affected, _ := claimed.RowsAffected(); affected != 1 {
		return nil, nil
	}
	r.Session().Forget(pendingKey)

	return person, nil
}

// confirmedToken is the link's token, as the route checks it.
func confirmedToken(fields *php.Object) (string, *api.Invalid) {
	invalid := &api.Invalid{}
	value, _ := fields.Get("token")
	text, isText := value.(string)
	switch {
	case value == nil:
		invalid.Add("token", "The token field is required.")
	case !isText:
		invalid.Add("token", "The token field must be a string.")
	case php.Width(text) > 128 || len([]rune(text)) > 128:
		invalid.Add("token", "The token field must not be greater than 128 characters.")
	}

	return text, invalid
}

// Confirm opens a link (`v1.sign-up.confirm`, FR-010). It completes a waiting sign-up,
// then signs in this browser only when it is the one that submitted (research R3).
func Confirm(r *web.Request) *web.Response {
	token, invalid := confirmedToken(input.JSON(r))
	if invalid.Any() {
		return invalid.Response()
	}
	sum := sha256.Sum256([]byte(token))
	completedNow := false
	var signUp pendingRow
	var welcome *welcomeMail
	var assignedBy *int64
	if someone := authentication.Current(r); someone != nil {
		assignedBy = &someone.ID
	}
	err := db.Transaction(r, func(ctx context.Context) error {
		rows, err := db.Select[pendingRow](ctx, `select `+pendingColumns+` from public.sign_ups where token_hash = ? for update`, hex.EncodeToString(sum[:]))
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return input.Refuse(api.Message(http.StatusNotFound, "This link is no longer valid."))
		}
		signUp = rows[0]
		switch {
		case signUp.State == Refused:
			return input.Refuse(accountExists(signUp.Email))
		case signUp.State == Completed:
			return nil
		case signUp.TokenExpiresAt == nil || !signUp.TokenExpiresAt.After(date.Now(ctx).UTC()):
			return input.Refuse(gone("expired", "This link has expired.", signUp.Email))
		}
		// An account appeared for the address since: a sign-up never attaches an
		// organization to an account it did not create (research R4).
		taken, err := db.SelectOne[bool](ctx, `select exists (select 1 from public.users where email = ?)`, signUp.Email)
		if err != nil {
			return err
		}
		if taken {
			if _, err := db.Exec(ctx, `update public.sign_ups set state = 'refused', refusal_reason = 'account_exists', password = null, updated_at = ? where id = ?`,
				date.Now(ctx).UTC().Truncate(time.Second), signUp.ID); err != nil {
				return err
			}
			// Kept: the refusal is answered once the transaction has committed it.
			signUp.State = Refused

			return nil
		}
		if welcome, err = complete(ctx, &signUp, assignedBy); err != nil {
			return err
		}
		completedNow = true

		return nil
	})
	if signUp.State == Refused {
		return accountExists(signUp.Email)
	}
	if refused := input.AnswerOf(err); refused != nil {
		return refused
	}
	if err != nil {
		return web.Fail(err)
	}
	if welcome != nil {
		if err := notification.OnQueue("alerts").Queue(r, *welcome, notification.Routes{"mail": mail.Address{Email: signUp.Email}}); err != nil {
			r.Report(err)
		}
	}

	person, err := signInWaitingBrowser(r, signUp)
	if err != nil {
		return web.Fail(err)
	}
	if !completedNow && person == nil {
		return gone("used", "This link was already used. Sign in instead.", signUp.Email)
	}
	answer, err := completedAnswer(r, signUp, person != nil)
	if err != nil {
		return web.Fail(err)
	}

	return signedInAs(r, person, answer)
}

func accountExists(email string) *web.Response {
	return web.JSON(struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Email   string `json:"email"`
	}{"account_exists", "An account with this email already exists. Sign in instead.", email}).
		WithStatus(http.StatusConflict)
}

func gone(code, message, email string) *web.Response {
	// A struct, so the keys keep the PHP application's order.
	return web.JSON(struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Email   string `json:"email"`
	}{code, message, email}).WithStatus(http.StatusGone)
}
