package signin

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"

	"app/support/outbound"
	"app/support/passport"
	"app/support/platformsettings"
	"app/support/settings"
)

// Sign-out notices (OpenID Connect Back-Channel Logout): an application that gave an
// address is told which person's sign-in ended (ending). A notice is a row, tried at
// most five times; the platform signs what it says.

const (
	// noticeExpiry is how long after a sign-out telling an application still helps.
	noticeExpiry = 24 * time.Hour
	// noticeRetention is how long a notice is kept.
	noticeRetention = 30 * 24 * time.Hour
	noticeTimeout   = 5 * time.Second
	// noticeTurn is how long one application is told in one pass, so that a slow one, or
	// one with many notices, holds up no other.
	noticeTurn     = 5 * time.Second
	noticeAtOnce   = 8
	logoutLifetime = 2 * time.Minute
)

// noticeProblem says why an application may not be told at the address, or is empty: it is
// https and on the very host and port of one of its return addresses.
func noticeProblem(address string, returns []string) string {
	parts, err := url.Parse(address)
	if err != nil || parts.Scheme != "https" || parts.Hostname() == "" || parts.User != nil || strings.Contains(address, "#") || strings.ContainsAny(address, " \\\t\r\n") {
		return "The sign-out notice address must be an https address."
	}
	for _, each := range returns {
		if other, err := url.Parse(each); err == nil && other.Scheme == "https" && origin(other) == origin(parts) {
			return ""
		}
	}

	return "The sign-out notice address must be on the same host as a return address."
}

func origin(address *url.URL) string {
	return strings.ToLower(address.Hostname()) + ":" + portOf(address)
}

func portOf(address *url.URL) string {
	if port := address.Port(); port != "" {
		return port
	}

	return "443"
}

// notice is one to send, with where.
type notice struct {
	ID           int64
	UUID         string
	UserID       int64
	SID          *string `db:"sid"`
	Attempts     int
	Client       string
	Address      *string
	RedirectURIs string `db:"redirect_uris"`
}

// Notify sends the notices that are due, each application's in turn and several
// applications at once. What fails is reported and tried again.
func Notify(ctx context.Context, report func(error)) error {
	if !platformsettings.Effective(ctx).SignInApps {
		return nil
	}
	at := now(ctx)
	// Given up on: too old to matter, or interrupted at the last try.
	if _, err := db.Exec(ctx, `update public.sign_in_notices set status = 'failed' where status = 'pending' and next_attempt_at <= ? and (attempts >= 5 or created_at < ?)`,
		at, at.Add(-noticeExpiry)); err != nil {
		return err
	}
	applications, err := db.Select[int64](ctx, `select sign_in_application_id from public.sign_in_notices where status = 'pending' and next_attempt_at <= ?
		group by sign_in_application_id order by min(next_attempt_at)`, at)
	if err != nil || len(applications) == 0 {
		return err
	}
	key := passport.PrivateKey(settings.From(ctx).PassportPrivateKey)
	if key == nil {
		return errors.New("signin: no key to sign notices with")
	}
	var group sync.WaitGroup
	slots := make(chan struct{}, noticeAtOnce)
	for _, application := range applications {
		slots <- struct{}{}
		group.Go(func() {
			defer func() { <-slots }()
			if err := notifyApplication(ctx, application, key); err != nil && ctx.Err() == nil {
				report(err)
			}
		})
	}
	group.Wait()

	return nil
}

// notifyApplication tells one application, until nothing is due, it does not answer, or
// its turn is over.
func notifyApplication(ctx context.Context, application int64, key *rsa.PrivateKey) error {
	for began := time.Now(); time.Since(began) < noticeTurn && ctx.Err() == nil; {
		// The try is counted, and the next one planned, before anything is sent: one that is
		// interrupted is tried again, and two workers never send the same one.
		at := now(ctx)
		found, err := db.Select[notice](ctx, `with due as (update public.sign_in_notices set attempts = attempts + 1,
				next_attempt_at = ?::timestamptz + make_interval(secs => (array[10, 30, 120, 600, 600])[attempts + 1])
			where id = (select id from public.sign_in_notices where sign_in_application_id = ? and status = 'pending' and attempts < 5 and next_attempt_at <= ?
				order by next_attempt_at, id limit 1 for update skip locked) returning *)
			select n.id, n.uuid::text as uuid, n.user_id, n.sid::text as sid, n.attempts, a.oauth_client_id::text as client, a.backchannel_logout_uri as address, c.redirect_uris
			from due n join public.sign_in_applications a on a.id = n.sign_in_application_id join public.oauth_clients c on c.id = a.oauth_client_id`, at, application, at)
		if err != nil || len(found) == 0 {
			return err
		}
		each := found[0]
		status, permitted, err := each.send(ctx, key)
		if err != nil {
			return err
		}
		state := "pending"
		switch {
		case status != nil && *status >= 200 && *status < 300:
			state = "delivered"
		case !permitted || each.Attempts >= 5:
			state = "failed"
		}
		if _, err := db.Exec(ctx, `update public.sign_in_notices set status = ?, last_status = ? where id = ?`, state, status, each.ID); err != nil {
			return err
		}
		if permitted && status == nil {
			return nil
		}
	}

	return nil
}

// send tells the application once. No answer is a nil status; permitted is false for an
// address that is not, or no longer, one it may be told at.
func (n notice) send(ctx context.Context, key *rsa.PrivateKey) (status *int, permitted bool, err error) {
	var returns []string
	_ = json.Unmarshal([]byte(n.RedirectURIs), &returns)
	if n.Address == nil || noticeProblem(*n.Address, returns) != "" {
		return nil, false, nil
	}
	parts, err := url.Parse(*n.Address)
	if err != nil {
		return nil, false, nil
	}
	ctx, stop := context.WithTimeout(ctx, noticeTimeout)
	defer stop()
	ip, err := outbound.Public(ctx, parts.Hostname())
	switch {
	case errors.Is(err, outbound.ErrNotPublic):
		return nil, false, nil
	case err != nil:
		return nil, true, nil
	}
	token, err := n.token(ctx, key)
	if err != nil {
		return nil, true, err
	}
	// Streamed, and closed unread: what the application answers besides its status is
	// nobody's to hold in memory.
	response, err := httpclient.Transport(outbound.Transport(ip, portOf(parts))).
		CheckRedirect(func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }).
		Form(url.Values{"logout_token": {token}}).
		Stream(ctx, http.MethodPost, *n.Address)
	if err != nil {
		return nil, true, nil
	}
	_ = response.Body.Close()

	return &response.StatusCode, true, nil
}

// token is the logout token: signed as an ID token is, and unmistakable for one.
func (n notice) token(ctx context.Context, key *rsa.PrivateKey) (string, error) {
	at := date.Now(ctx)
	payload, err := json.Marshal(struct {
		Issuer   string              `json:"iss"`
		Subject  string              `json:"sub"`
		Audience string              `json:"aud"`
		Issued   int64               `json:"iat"`
		Expires  int64               `json:"exp"`
		ID       string              `json:"jti"`
		SID      *string             `json:"sid,omitempty"`
		Events   map[string]struct{} `json:"events"`
	}{Issuer(ctx), strconv.FormatInt(n.UserID, 10), n.Client, at.Unix(), at.Add(logoutLifetime).Unix(), n.UUID, n.SID,
		map[string]struct{}{"http://schemas.openid.net/event/backchannel-logout": {}}})
	if err != nil {
		return "", err
	}

	return passport.SignClaims("logout+jwt", payload, key)
}

// PruneNotices removes the notices of over 30 days ago.
func PruneNotices(ctx context.Context) error {
	_, err := db.Exec(ctx, `delete from public.sign_in_notices where created_at < ?`, now(ctx).Add(-noticeRetention))

	return err
}
