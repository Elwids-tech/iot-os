package signin

import (
	"net/http"

	"go.laravel.com/web"

	"app/support/api"
	"app/support/passport"
	"app/support/platformsettings"
	"app/support/settings"
)

const notOffered = "Signing in to other applications is not available on this platform."

// NotOffered answers a route of signing in to other applications while it is switched off.
func NotOffered() *web.Response { return api.Message(http.StatusNotFound, notOffered) }

// Offered lets a request through while the deployment offers signing in to other
// applications.
type Offered struct{}

func (Offered) Handle(r *web.Request, next web.Next) *web.Response {
	if !platformsettings.Effective(r.Context()).SignInApps {
		return NotOffered()
	}

	return next(r)
}

// Discovery answers `GET /.well-known/openid-configuration`: all an application needs to
// know besides its own client id and secret.
func Discovery(r *web.Request) *web.Response {
	issuer := Issuer(r.Context())

	return web.JSON(map[string]any{
		"issuer":                                issuer,
		"authorization_endpoint":                issuer + "/oauth/authorize",
		"token_endpoint":                        issuer + "/oauth/token",
		"userinfo_endpoint":                     issuer + "/oauth/userinfo",
		"jwks_uri":                              issuer + "/oauth/jwks",
		"end_session_endpoint":                  issuer + "/oauth/logout",
		"scopes_supported":                      []string{OpenID, Profile, Email, "offline_access"},
		"claims_supported":                      []string{"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce", "sid", "name", "email", "email_verified"},
		"response_types_supported":              []string{"code"},
		"response_modes_supported":              []string{"query"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"client_secret_basic", "client_secret_post", "none"},
		"prompt_values_supported":               []string{"none", "login", "consent", "select_account"},
		"claims_parameter_supported":            false,
		"request_parameter_supported":           false,
		"request_uri_parameter_supported":       false,
		"backchannel_logout_supported":          true,
		"backchannel_logout_session_supported":  true,
	})
}

// Keys answers `GET /oauth/jwks`: the public half of the key that signs, by its
// thumbprint. A replaced key gets another one, so applications fetch the set again.
func Keys(r *web.Request) *web.Response {
	key := passport.PrivateKey(settings.From(r.Context()).PassportPrivateKey)
	if key == nil {
		return api.ServerError()
	}

	return web.JSON(map[string]any{"keys": []passport.JWK{passport.PublicJWK(&key.PublicKey)}})
}
