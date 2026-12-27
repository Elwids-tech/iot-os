package routes

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/domain/agents"
	"app/domain/authentication"
	"app/domain/signin"
	"app/support/stateful"
)

// Agents registers the OAuth server's routes outside /api (routes/ai.php in the PHP
// application): discovery and registration for agents, the token endpoint for agents
// and partner applications. None has a session.
func Agents(route *routing.Router, cfg *config.Config) {
	agentsOnly := route.Middleware(agents.Deployment{})
	agentsOnly.Get("/.well-known/oauth-protected-resource", agents.ProtectedResource)
	agentsOnly.Get("/.well-known/oauth-authorization-server", agents.AuthorizationServer)
	agentsOnly.Get("/.well-known/oauth-protected-resource/{path...}", agents.NestedProtectedResource)
	agentsOnly.Get("/.well-known/oauth-authorization-server/{path...}", agents.AuthorizationServer)
	route.Middleware(agents.Deployment{}, agents.RegisterLimit).Post("/oauth/register", agents.Register)

	// Shared with partner and sign-in applications while any switch is on.
	route.Middleware(agents.Deployment{Any: true, SignIn: true}, agents.TokenLimit{}, agents.Resource{}).Post("/oauth/token", agents.Token)
	// A person approves a client in their browser: the session starts once the
	// deployment is known to offer it (RequireAgentAccess:any, then `web`).
	route.Middleware(agents.Deployment{Any: true, SignIn: true}, stateful.Session{}, agents.Resource{}, authentication.Personal{}, agents.SetUpFirst{}).
		Get("/oauth/authorize", agents.Authorize).Name("passport.authorizations.authorize")

	// What an application needs to sign people in with their account here (spec 052).
	signIn := route.Middleware(signin.Offered{})
	signIn.Get("/.well-known/openid-configuration", signin.Discovery)
	signIn.Get("/oauth/jwks", signin.Keys)
	route.Middleware(signin.Offered{}, signin.UserInfoLimit).Match([]string{http.MethodGet, http.MethodPost}, "/oauth/userinfo", signin.UserInfo)
	route.Middleware(signin.Offered{}).Post("/oauth/authorize", agents.AuthorizePosted)
	route.Middleware(signin.Offered{}, stateful.Session{}).Get("/oauth/logout", agents.SignOut)
	route.Middleware(signin.Offered{}).Post("/oauth/logout", agents.SignOutPosted)

	// The MCP endpoint (Mcp::oauthRoutes + Mcp::web): JSON-RPC over POST, behind the
	// agent's token and its connection; nothing is sent unasked.
	route.Middleware(agents.Deployment{}, agents.McpHeaders{}, agents.McpChallenge{}, agents.McpAgent{}, agents.McpServer{}).Post("/mcp", agents.McpServed)
	route.Middleware(agents.Deployment{}).Get("/mcp", agents.McpNotAllowed)
	route.Middleware(agents.Deployment{}).Delete("/mcp", agents.McpNotAllowed)
}

// Bare registers the routes with no session and no API middleware.
func Bare(route *routing.Router, cfg *config.Config) {
	Health(route, cfg)
	Agents(route, cfg)
	// The local disk's signed URLs, which have no session in the PHP application either.
	route.Get("/storage/{path...}", serveFile)
	route.Put("/storage/{path...}", receiveFile)
}
