package signin

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"

	"app/support/api"
	"app/support/passport"
	"app/support/settings"
)

// identityLifetime is how long an ID token is good for.
const identityLifetime = time.Hour

// Issuer is the platform's one fixed address (APP_URL): an application checks that every
// ID token names it, so it never comes from a request.
func Issuer(ctx context.Context) string {
	return strings.TrimRight(settings.From(ctx).AppURL, "/")
}

// IdentityToken signs who the person is, for one application. It has no `jti`, so the
// platform never takes one for an access token. A partner application's names no sign-in
// (`sid`): the person's connection with it is what ends.
func IdentityToken(ctx context.Context, key *rsa.PrivateKey, client string, user int64, session Session, nonce string, scopes []string) (string, error) {
	said, err := about(ctx, user, scopes)
	if err != nil {
		return "", err
	}
	if said == nil {
		return "", errors.New("signin: nobody has this account")
	}
	at := date.Now(ctx)
	var signedIn *int64
	if session.AuthTime != nil {
		seconds := session.AuthTime.Unix()
		signedIn = &seconds
	}
	payload, err := json.Marshal(struct {
		Issuer   string `json:"iss"`
		Audience string `json:"aud"`
		Expires  int64  `json:"exp"`
		Issued   int64  `json:"iat"`
		AuthTime *int64 `json:"auth_time,omitempty"`
		Nonce    string `json:"nonce,omitempty"`
		SID      string `json:"sid,omitempty"`
		*claims
	}{Issuer(ctx), client, at.Add(identityLifetime).Unix(), at.Unix(), signedIn, nonce, session.SID, said})
	if err != nil {
		return "", err
	}

	return passport.SignClaims("JWT", payload, key)
}

// Hint is whose sign-in an application says is ending, and to which application.
type Hint struct{ Client, User string }

// ReadHint reads an ID token of this platform, which may be past its time, or gives nil:
// an access token or a logout token, signed by the same key, is not one.
func ReadHint(ctx context.Context, token string) *Hint {
	key := passport.PublicKey(settings.From(ctx).PassportPublicKey)
	if token == "" || key == nil {
		return nil
	}
	header, said, ok := passport.Signed(token, key)
	if !ok || header["typ"] != "JWT" || said["iss"] != Issuer(ctx) || said["events"] != nil {
		return nil
	}
	user, _ := said["sub"].(string)
	client := passport.Audience(said["aud"])
	if user == "" || !api.IsUUID(client) {
		return nil
	}

	return &Hint{Client: client, User: user}
}

// AfterSignOut are the addresses an application registered to have people sent back to
// once they signed out here.
func AfterSignOut(ctx context.Context, client string) ([]string, error) {
	found, err := db.Select[string](ctx, `select post_logout_redirect_uris::text from public.sign_in_applications where oauth_client_id = ?`, client)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	var listed []string
	err = json.Unmarshal([]byte(found[0]), &listed)

	return listed, err
}
