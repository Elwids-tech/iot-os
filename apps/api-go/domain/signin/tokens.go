package signin

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"go.laravel.com/date"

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
