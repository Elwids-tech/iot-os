package integrations

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/domain/authentication"
	"app/domain/signin"
	"app/support/api"
	"app/support/passport"
	"app/support/settings"
)

// A person's token is what a partner application sends to act for the person who
// connected it (ADR-033): a Passport access token, a JWT the platform signed with its
// private key. Person is the PHP route's `auth:partner`: Passport's TokenGuard over
// league/oauth2-server's BearerTokenValidator.

// person is who a request's token is for, and the client it was issued to.
type person struct {
	user   *authentication.User
	client string
}

type personKey struct{}

func personOf(ctx context.Context) *person {
	found, _ := ctx.Value(personKey{}).(*person)

	return found
}

// Person lets in a request whose bearer is a person's token that is signed by this
// platform, in its time, not revoked, of a client that is not revoked, for a person who
// is there. A sign-in application's token is for nobody. Anything else is `Unauthenticated.`, before anything is counted.
type Person struct{}

func (Person) Handle(r *web.Request, next web.Next) *web.Response {
	ctx := r.Context()
	// TokenGuard looks only when Laravel's bearerToken finds one.
	if api.Bearer(r.Header.Get("Authorization")) == "" {
		return api.Message(http.StatusUnauthorized, "Unauthenticated.")
	}
	found, err := personFor(ctx, r.Header.Values("Authorization")[0])
	if err != nil {
		return web.Fail(err)
	}
	if found == nil {
		return api.Message(http.StatusUnauthorized, "Unauthenticated.")
	}
	return next(r.WithContext(context.WithValue(ctx, personKey{}, found)))
}

// PersonKey is what the route's own limit counts a request by once the person is
// known: Laravel's throttle keys a signed-in user's requests by them, not their address.
func PersonKey(r *web.Request) string {
	if found := personOf(r.Context()); found != nil {
		return "user:" + strconv.FormatInt(found.user.ID, 10)
	}

	return r.IP()
}

// bearer is how BearerTokenValidator reads the header: whatever follows `Bearer `.
var bearer = regexp.MustCompile(`(?i)^\s*Bearer\s`)

// personFor is the person a token is for, or nil when the token is no good.
func personFor(ctx context.Context, header string) (*person, error) {
	key := passport.PublicKey(settings.From(ctx).PassportPublicKey)
	if key == nil {
		return nil, nil
	}
	claims, ok := verified(strings.TrimSpace(bearer.ReplaceAllString(header, "")), key, date.Now(ctx))
	if !ok {
		return nil, nil
	}
	id, _ := claims["jti"].(string)
	live, err := db.Select[int](ctx, `select 1 from public.oauth_access_tokens where id = ? and revoked = false limit 1`, id)
	if err != nil || len(live) == 0 {
		return nil, err
	}
	client := audience(claims["aud"])
	if !wellFormedUUID(client) {
		return nil, nil
	}
	clients, err := db.Select[struct {
		Provider   *string
		GrantTypes string
	}](ctx, `select provider, grant_types from public.oauth_clients where id = ? and revoked = false limit 1`, client)
	if err != nil || len(clients) == 0 {
		return nil, err
	}
	if provider := clients[0].Provider; provider != nil && *provider != "users" {
		return nil, nil
	}
	// A sign-in application only learns who the person is (ADR-079): its token acts for
	// nobody here. It stays good for asking who they are, so nothing is revoked.
	kind, err := signin.KindOf(ctx, client)
	if err != nil || kind == signin.Application {
		return nil, err
	}
	subject, _ := claims["sub"].(string)
	if subject == "" {
		return nil, nil
	}
	var grants []string
	_ = json.Unmarshal([]byte(clients[0].GrantTypes), &grants)
	if subject == client && slices.Contains(grants, "client_credentials") {
		return nil, nil
	}
	user, err := authentication.Users{}.Find(ctx, subject)
	if err != nil || user == nil {
		return nil, err
	}

	return &person{user: user, client: client}, nil
}

// verified parses and checks a JWT as lcobucci/jwt does for league/oauth2-server: three
// parts, an RS256 signature by the key, issued and usable by now and not yet expired.
func verified(token string, key *rsa.PublicKey, now time.Time) (map[string]any, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, false
	}
	var header map[string]any
	if !decodePart(parts[0], &header) || header["enc"] != nil || header["alg"] != "RS256" {
		return nil, false
	}
	var claims map[string]any
	if !decodePart(parts[1], &claims) {
		return nil, false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, false
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) != nil {
		return nil, false
	}
	at := func(name string) (time.Time, bool, bool) {
		value, present := claims[name]
		if !present {
			return time.Time{}, false, true
		}
		seconds, isNumber := value.(float64)
		if !isNumber {
			text, isText := value.(string)
			parsed, err := strconv.ParseFloat(text, 64)
			if !isText || err != nil {
				return time.Time{}, true, false
			}
			seconds = parsed
		}
		whole, fraction := math.Modf(seconds)

		return time.Unix(int64(whole), int64(math.Round(fraction*1e6))*1e3), true, true
	}
	for _, name := range []string{"iat", "nbf"} {
		moment, present, ok := at(name)
		if !ok || (present && now.Before(moment)) {
			return nil, false
		}
	}
	expires, present, ok := at("exp")
	if !ok || (present && !now.Before(expires)) {
		return nil, false
	}

	return claims, true
}

func decodePart(part string, into *map[string]any) bool {
	raw, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return false
	}

	return json.Unmarshal(raw, into) == nil && *into != nil
}

// audience is the token's first audience, the client it was issued to.
func audience(value any) string {
	switch aud := value.(type) {
	case string:
		return aud
	case []any:
		if len(aud) > 0 {
			first, _ := aud[0].(string)

			return first
		}
	}

	return ""
}

var uuidShape = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func wellFormedUUID(text string) bool { return uuidShape.MatchString(text) }

// PersonFor is who a request's Authorization header holds a person's token for, and
// the client it was issued to, as Passport's TokenGuard finds them; nil when there is
// no such token. The MCP endpoint's `auth:mcp` guard is the same guard.
func PersonFor(ctx context.Context, header string) (*authentication.User, string, error) {
	if api.Bearer(header) == "" {
		return nil, "", nil
	}
	found, err := personFor(ctx, header)
	if err != nil || found == nil {
		return nil, "", err
	}

	return found.user, found.client, nil
}
