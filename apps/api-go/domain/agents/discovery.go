package agents

import (
	"strings"

	"go.laravel.com/web"

	"app/support/php"
)

// The discovery documents laravel/mcp serves (Mcp::oauthRoutes): where the protected
// resource's tokens come from (RFC 9728) and what the authorization server offers
// (RFC 8414). Addresses are the request's own, as Laravel's url() writes them.

// ProtectedResource answers `GET /.well-known/oauth-protected-resource`.
func ProtectedResource(r *web.Request) *web.Response {
	return protectedResource(r, "")
}

// NestedProtectedResource answers `GET /.well-known/oauth-protected-resource/{path}`,
// for the resource at that path.
func NestedProtectedResource(r *web.Request) *web.Response {
	return protectedResource(r, r.PathValue("path"))
}

func protectedResource(r *web.Request, path string) *web.Response {
	return phpJSON(200, ordered("resource", address(r, "/"+path), "authorization_servers", php.List{address(r, "/")}, "scopes_supported", php.List{mcpScope}))
}

// AuthorizationServer answers `GET /.well-known/oauth-authorization-server` and its
// nested form, which says the same whatever the path.
func AuthorizationServer(r *web.Request) *web.Response {
	return phpJSON(200, ordered(
		"issuer", address(r, "/"),
		"authorization_endpoint", address(r, "/oauth/authorize"),
		"token_endpoint", address(r, "/oauth/token"),
		"registration_endpoint", address(r, "/oauth/register"),
		"response_types_supported", php.List{"code"},
		"code_challenge_methods_supported", php.List{"S256"},
		"scopes_supported", php.List{mcpScope},
		"grant_types_supported", php.List{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported", php.List{"none", "client_secret_basic", "client_secret_post"},
	))
}

// address is Laravel's url($path): the request's scheme and host, and the path without
// a trailing slash.
func address(r *web.Request, path string) string {
	return strings.TrimRight(r.Root()+"/"+strings.Trim(path, "/"), "/")
}
