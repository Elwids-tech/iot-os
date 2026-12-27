package signin

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/passport"
	"app/support/settings"
)

// UserInfo answers `GET` and `POST /oauth/userinfo`: who the token's person is, as far as
// its scopes allow and for as long as the application may still know.
func UserInfo(r *web.Request) *web.Response {
	ctx := r.Context()
	if api.Bearer(r.Header.Get("Authorization")) == "" {
		return refusedIdentity(`Bearer realm="OAuth"`)
	}
	said, err := identityFor(ctx, bearerClaims(r))
	if err != nil {
		return web.Fail(err)
	}
	if said == nil {
		return refusedIdentity(`Bearer error="invalid_token", error_description="The access token is expired, revoked or not a sign-in's."`)
	}

	return web.JSON(said).WithHeader("Cache-Control", "no-store, private")
}

func refusedIdentity(challenge string) *web.Response {
	return api.Unauthenticated().WithHeader("WWW-Authenticate", challenge).WithHeader("Cache-Control", "no-store, private")
}

// bearerClaims are those of the request's token when this platform signed it and it is in
// its time, else nil.
func bearerClaims(r *web.Request) map[string]any {
	key := passport.PublicKey(settings.From(r.Context()).PassportPublicKey)
	if key == nil {
		return nil
	}
	claims, _ := passport.Verify(api.Bearer(r.Header.Get("Authorization")), key, date.Now(r))

	return claims
}

func identityFor(ctx context.Context, token map[string]any) (*claims, error) {
	id, _ := token["jti"].(string)
	client := passport.Audience(token["aud"])
	if id == "" || !api.IsUUID(client) {
		return nil, nil
	}
	issued, err := db.Select[struct {
		UserID *int64
		Scopes *string
	}](ctx, `select user_id, scopes from public.oauth_access_tokens where id = ? and client_id = ? and revoked = false`, id, client)
	if err != nil || len(issued) == 0 || issued[0].UserID == nil || issued[0].Scopes == nil {
		return nil, err
	}
	user := *issued[0].UserID
	if subject, _ := token["sub"].(string); subject != strconv.FormatInt(user, 10) {
		return nil, nil
	}
	var scopes []string
	if json.Unmarshal([]byte(*issued[0].Scopes), &scopes) != nil || !slices.Contains(scopes, OpenID) {
		return nil, nil
	}
	app, err := ByClient(ctx, client)
	if err != nil {
		return nil, err
	}
	var good bool
	if app != nil {
		good, err = Good(ctx, app, user, scopes)
	} else {
		good, err = Connected(ctx, client, user)
	}
	if err != nil || !good {
		return nil, err
	}

	return about(ctx, user, scopes)
}

// UserInfoLimit counts an application apart from the others at its address: its server
// asks for every person it signs in. A request without a good token counts as nobody's.
var UserInfoLimit = api.Throttle{Name: "identity", Rules: []api.Rule{api.PerMinute(300, "client", func(r *web.Request) string {
	return passport.Audience(bearerClaims(r)["aud"]) + "|" + r.IP()
})}}
